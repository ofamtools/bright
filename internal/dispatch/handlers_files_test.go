package dispatch_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
)

func TestFileAndDirTrackOpenRevealAndCopyActions(t *testing.T) {
	st, _, d := newGateway(t, nil)
	ctx := context.Background()

	root := t.TempDir()
	subDir := filepath.Join(root, "docs")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	filePath := filepath.Join(subDir, "guide.md")
	if err := os.WriteFile(filePath, []byte("# Guide\nhello world\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Track parent dir with marked=true.
	dirRes, err := d.Execute(ctx, "dir.track", map[string]any{
		"path":   subDir,
		"marked": true,
	})
	if err != nil {
		t.Fatalf("dir.track: %v", err)
	}
	dirRec := dirRes.Data.(domain.Record)
	if dirRec.Kind != "dir" || dirRec.ID != domain.DirRecordID(subDir) {
		t.Fatalf("dir.track ref = %s, want dir:%s", dirRec.Ref(), domain.DirRecordID(subDir))
	}
	if dirRec.StringProp("path") != filepath.Clean(subDir) ||
		dirRec.StringProp("dirname") != filepath.Clean(root) ||
		dirRec.StringProp("basename") != "docs" ||
		!dirRec.BoolProp("marked") {
		t.Fatalf("dir.track props = %+v", dirRec.Props)
	}

	// Track file with marked=true: should also link to tracked parent dir.
	fileRes, err := d.Execute(ctx, "file.track", map[string]any{
		"path":        filePath,
		"marked":      true,
		"description": "Primary guide",
	})
	if err != nil {
		t.Fatalf("file.track: %v", err)
	}
	fileRec := fileRes.Data.(domain.Record)
	if fileRec.Kind != "file" || fileRec.ID != domain.FileRecordID(filePath) {
		t.Fatalf("file.track ref = %s, want file:%s", fileRec.Ref(), domain.FileRecordID(filePath))
	}
	if fileRec.StringProp("path") != filepath.Clean(filePath) ||
		fileRec.StringProp("dirname") != filepath.Clean(subDir) ||
		fileRec.StringProp("basename") != "guide.md" ||
		fileRec.StringProp("ext") != ".md" ||
		!fileRec.BoolProp("marked") ||
		fileRec.StringProp("dirId") != dirRec.ID {
		t.Fatalf("file.track props = %+v", fileRec.Props)
	}

	// Unmarking preserves the tracked record & description while flipping marked=false.
	unmarkRes, err := d.Execute(ctx, "file.track", map[string]any{
		"path":   filePath,
		"marked": false,
	})
	if err != nil {
		t.Fatalf("file.track unmark: %v", err)
	}
	unmarked := unmarkRes.Data.(domain.Record)
	if unmarked.BoolProp("marked") || unmarked.StringProp("description") != "Primary guide" {
		t.Fatalf("unmark lost description or kept mark: %+v", unmarked.Props)
	}

	// Tracking again turns an explicit tracked=false back on.
	if _, err := st.Patch(ctx, dirRec.Ref(), map[string]any{"tracked": false}); err != nil {
		t.Fatal(err)
	}
	if res, err := d.Execute(ctx, "dir.track", map[string]any{"path": subDir}); err != nil || !res.Data.(domain.Record).BoolProp("tracked") {
		t.Fatalf("dir.track left tracked off: %+v err=%v", res.Data, err)
	}

	// Copy actions work on both untracked paths and tracked record IDs.
	untrackedPath := filepath.Join(root, "readme.txt")
	if err := os.WriteFile(untrackedPath, []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		action string
		args   map[string]any
		want   string
	}{
		{"file.copy_path", map[string]any{"path": untrackedPath}, filepath.Clean(untrackedPath)},
		{"file.copy_dirname", map[string]any{"path": untrackedPath}, filepath.Clean(root)},
		{"file.copy_basename", map[string]any{"path": untrackedPath}, "readme.txt"},
		{"file.copy_path", map[string]any{"id": fileRec.ID}, filepath.Clean(filePath)},
		{"dir.copy_path", map[string]any{"id": dirRec.ID}, filepath.Clean(subDir)},
		{"dir.copy_dirname", map[string]any{"id": dirRec.ID}, filepath.Clean(root)},
		{"dir.copy_basename", map[string]any{"id": dirRec.ID}, "docs"},
	} {
		res, err := d.Execute(ctx, tc.action, tc.args)
		if err != nil {
			t.Fatalf("%s(%v): %v", tc.action, tc.args, err)
		}
		if got, _ := res.Data.(string); got != tc.want {
			t.Errorf("%s data = %q, want %q", tc.action, got, tc.want)
		}
	}

	// file.open_mabuchii opens an untracked file in Mabuchii in-memory (without persisting to SQLite)
	// and asks TUI to show it.
	openBright, err := d.Execute(ctx, "file.open_mabuchii", map[string]any{"path": untrackedPath})
	if err != nil {
		t.Fatalf("file.open_mabuchii: %v", err)
	}
	if openBright.UIEffect != "record.show" {
		t.Fatalf("file.open_mabuchii UIEffect = %q, want record.show", openBright.UIEffect)
	}
	openedRec := openBright.Data.(domain.Record)
	if openedRec.Kind != "file" || openedRec.StringProp("path") != filepath.Clean(untrackedPath) {
		t.Fatalf("file.open_mabuchii returned unexpected record: %+v", openedRec)
	}
	if openedRec.BoolProp("tracked") {
		t.Fatalf("file.open_mabuchii on untracked file must stay in-memory (tracked=false)")
	}
	if _, err := st.Get(ctx, openedRec.Ref()); err == nil {
		t.Fatalf("file.open_mabuchii must NOT persist untracked file to SQLite before a real user action")
	}

	// dir.open_files asks TUI to open the directory in Files page.
	openFiles, err := d.Execute(ctx, "dir.open_files", map[string]any{"id": dirRec.ID})
	if err != nil {
		t.Fatalf("dir.open_files: %v", err)
	}
	if openFiles.UIEffect != "files.open_dir" || openFiles.Meta["path"] != filepath.Clean(subDir) {
		t.Fatalf("dir.open_files = %+v", openFiles)
	}

	// RecordCopyText returns full path for both file and dir records.
	if got := dispatch.RecordCopyText(fileRec); got != filepath.Clean(filePath) {
		t.Errorf("RecordCopyText(file) = %q, want %q", got, filepath.Clean(filePath))
	}
	if got := dispatch.RecordCopyText(dirRec); got != filepath.Clean(subDir) {
		t.Errorf("RecordCopyText(dir) = %q, want %q", got, filepath.Clean(subDir))
	}
}

func TestFileOpenOSAndRevealRespectNoExecAndInvokeOSCommands(t *testing.T) {
	_, _, d := newGateway(t, nil)
	ctx := context.Background()

	bin := t.TempDir()
	logFile := filepath.Join(bin, "invocations.log")
	script := "#!/bin/sh\necho \"$0 $@\" >> '" + logFile + "'\n"
	for _, name := range []string{"open", "xdg-open"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)

	root := t.TempDir()
	fp := filepath.Join(root, "notes.md")
	if err := os.WriteFile(fp, []byte("# notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// MABUCHII_NO_EXEC=1 (set by newGateway): must never execute OS commands.
	for _, act := range []string{"file.open_os", "file.reveal", "dir.open_os", "dir.reveal"} {
		target := fp
		if strings.HasPrefix(act, "dir.") {
			target = root
		}
		if _, err := d.Execute(ctx, act, map[string]any{"path": target}); err != nil {
			t.Fatalf("%s under NO_EXEC: %v", act, err)
		}
	}
	time.Sleep(200 * time.Millisecond)
	if got, err := os.ReadFile(logFile); err == nil && len(got) > 0 {
		t.Fatalf("executed OS command under MABUCHII_NO_EXEC=1: %s", got)
	}

	// With MABUCHII_NO_EXEC=0, file.open_os runs `open <path>` and file.reveal runs `open -R <path>` on macOS.
	t.Setenv("MABUCHII_NO_EXEC", "0")
	if _, err := d.Execute(ctx, "file.open_os", map[string]any{"path": fp}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Execute(ctx, "file.reveal", map[string]any{"path": fp}); err != nil {
		t.Fatal(err)
	}

	wantReveal := "-R " + filepath.Clean(fp)
	if runtime.GOOS != "darwin" {
		wantReveal = filepath.Clean(root)
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		raw, _ := os.ReadFile(logFile)
		text := string(raw)
		if strings.Contains(text, filepath.Clean(fp)) && strings.Contains(text, wantReveal) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected open_os and reveal (%q) invocations, got:\n%s", wantReveal, text)
		}
	}
}
