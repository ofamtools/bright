package dispatch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/store"
)

func filesDispatcher(t *testing.T) *Dispatcher {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return New(st, catalog.NewDefault(), nil, nil)
}

func fileText(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestReplaceKeepsTheOldFileAlsoWhenItIsDoneTwice(t *testing.T) {
	d, ctx := filesDispatcher(t), context.Background()
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	path, with, link := filepath.Join(dir, "prog"), filepath.Join(dir, "next"), filepath.Join(dir, "link")
	for name, text := range map[string]string{path: "one", with: "two"} {
		if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(with, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	running, err := os.Open(path) // like a program that still runs
	if err != nil {
		t.Fatal(err)
	}
	defer running.Close()

	for try := range 2 {
		res, err := d.Execute(ctx, "file.replace", map[string]any{"path": link, "with": with})
		if err != nil {
			t.Fatal(err)
		}
		if got := res.Data.(fileReplaced); got != (fileReplaced{Path: path, Kept: path + ".old"}) {
			t.Fatalf("try %d gives %+v", try, got)
		}
		if fileText(t, path) != "two" || fileText(t, path+".old") != "one" {
			t.Fatalf("try %d: the file is %q, the kept one %q", try, fileText(t, path), fileText(t, path+".old"))
		}
	}
	old := make([]byte, 3)
	if _, err := running.Read(old); err != nil || string(old) != "one" {
		t.Errorf("who had the old file open reads %q, %v", old, err)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o755 {
		t.Errorf("the new file has the mode %v", info.Mode())
	}
	if info, _ := os.Lstat(link); info.Mode()&os.ModeSymlink == 0 {
		t.Error("the link was replaced, not what it points to")
	}

	for _, args := range []map[string]any{
		{"path": path, "with": filepath.Join(dir, "none")},
		{"path": path, "with": with, "keep": with},
		{"path": path, "with": dir},
		{"path": "prog", "with": with},
	} {
		_ = os.WriteFile(with, []byte("three"), 0o755)
		if _, err := d.Execute(ctx, "file.replace", args); err == nil || fileText(t, path) != "two" || fileText(t, path+".old") != "one" {
			t.Errorf("%v: error %v, and the file is %q", args, err, fileText(t, path))
		}
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".*")); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestTextsOfManyAtOnceAllArrive(t *testing.T) {
	d, ctx := filesDispatcher(t), context.Background()
	path := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	var all sync.WaitGroup
	for i := range 12 {
		all.Go(func() {
			if _, err := d.Execute(ctx, "file.add_texts", map[string]any{"path": path, "texts": []any{fmt.Sprint("a", i), fmt.Sprint("b", i, "\n")}}); err != nil {
				t.Error(err)
			}
		})
	}
	all.Wait()
	got := fileText(t, path)
	for i := range 12 {
		if !strings.Contains(got, fmt.Sprintf("\na%d\nb%d\n", i, i)) {
			t.Errorf("the texts of %d are not together in\n%s", i, got)
		}
	}
	if _, err := d.Execute(ctx, "file.add_texts", map[string]any{"path": path, "texts": `["first","second"]`, "at": "start"}); err != nil {
		t.Fatal(err)
	}
	if got := fileText(t, path); !strings.HasPrefix(got, "first\nsecond\nold\n") {
		t.Errorf("at the start is %q", got[:20])
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("the mode is now %v", info.Mode())
	}
}

// A replace that was killed goes on when it is asked again, wherever that was.
func TestReplaceGoesOnAfterAKill(t *testing.T) {
	d, ctx := filesDispatcher(t), context.Background()
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	in := func(name string) string { return filepath.Join(dir, name) }
	for name, text := range map[string]string{"prog": "one", ".prog.new-9": "two", ".prog.new-123": "half", ".prog.new-mine": "of somebody else"} {
		if err := os.WriteFile(in(name), []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(in(".prog.old.new-77"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(in("prog"), in("prog.old")); err != nil { // between its two moves
		t.Fatal(err)
	}
	res, err := d.Execute(ctx, "file.replace", map[string]any{"path": in("prog"), "with": in(".prog.new-9")})
	if err != nil {
		t.Fatal(err)
	}
	if res.Data.(fileReplaced).Kept != in("prog.old") || fileText(t, in("prog")) != "two" || fileText(t, in("prog.old")) != "one" {
		t.Errorf("%+v: the file is %q, the kept one %q", res.Data, fileText(t, in("prog")), fileText(t, in("prog.old")))
	}
	if left, _ := filepath.Glob(in(".*")); len(left) != 2 || left[0] != in(".prog.new-9") || left[1] != in(".prog.new-mine") {
		t.Errorf("left behind: %v", left)
	}

	// The same file under its own name is no kept one, however that is written.
	names := []string{in("prog"), filepath.Join(dir, "way", "prog")}
	if err := os.Symlink(dir, in("way")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(in("PROG")); err == nil {
		names = append(names, in("PROG"))
	}
	for _, keep := range names {
		if _, err := d.Execute(ctx, "file.replace", map[string]any{"path": in("prog"), "with": in("prog.old"), "keep": keep}); err == nil || fileText(t, in("prog")) != "two" {
			t.Errorf("kept at %s: %v, and the file is %q", keep, err, fileText(t, in("prog")))
		}
	}
}

func TestReplaceRefusesWhatCanNotRun(t *testing.T) {
	d, ctx := filesDispatcher(t), context.Background()
	dir := t.TempDir()
	prog, next := filepath.Join(dir, "prog"), filepath.Join(dir, "next")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	whole, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	for name, bad := range map[string]struct {
		content []byte
		mode    os.FileMode
	}{"no right": {whole, 0o644}, "cut off": {whole[:len(whole)/2], 0o755}, "empty": {nil, 0o755}} {
		if err := errors.Join(os.WriteFile(prog, []byte("#!/bin/sh\n"), 0o755), os.WriteFile(next, bad.content, 0o755), os.Chmod(next, bad.mode)); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Execute(ctx, "file.replace", map[string]any{"path": prog, "with": next}); err == nil || fileText(t, prog) != "#!/bin/sh\n" {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := errors.Join(os.WriteFile(next, whole, 0o755), os.Chmod(next, 0o755)); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Execute(ctx, "file.replace", map[string]any{"path": prog, "with": next}); err != nil {
		t.Errorf("a whole program: %v", err)
	}
}

func TestTextsAreAddedOnce(t *testing.T) {
	d, ctx := filesDispatcher(t), context.Background()
	path := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(path, []byte("one more\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		texts        any
		added, there int
		want         string
	}{
		{[]any{"one", "two\nlines", ""}, 3, 0, "one more\none\ntwo\nlines\n\n"},
		{[]any{"one", "two\nlines", ""}, 0, 3, "one more\none\ntwo\nlines\n\n"},
		{`["one","three"]`, 1, 1, "one more\none\ntwo\nlines\n\nthree\n"},
	} {
		res, err := d.Execute(ctx, "file.add_texts", map[string]any{"path": path, "texts": step.texts})
		if err != nil {
			t.Fatal(err)
		}
		if got := res.Data.(textsAdded); got.Added != step.added || got.AlreadyThere != step.there || fileText(t, path) != step.want {
			t.Errorf("%v: %+v, %q", step.texts, got, fileText(t, path))
		}
	}
	if _, err := d.Execute(ctx, "file.add_texts", map[string]any{"path": path, "texts": `["x"`}); err == nil || strings.Contains(fileText(t, path), "x") {
		t.Errorf("a broken list: %v", err)
	}
}
