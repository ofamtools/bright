package dispatch

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"bright/internal/catalog"
	"bright/internal/store"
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
