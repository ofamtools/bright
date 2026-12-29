package dispatch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

func TestWriteChecksTheTextThatWasRead(t *testing.T) {
	d := filesDispatcher(t)
	ctx, path := context.Background(), filepath.Join(t.TempDir(), "a.txt")
	write := func(text, expect string) error {
		args := map[string]any{"path": path, "text": text}
		if expect != "" {
			args["expect"] = expect
		}
		_, err := d.Execute(ctx, "file.write", args)
		return err
	}
	if err := write("one", "none"); err != nil || fileText(t, path) != "one" {
		t.Fatalf("a new file: %v", err)
	}
	if err := write("two", "none"); !errors.Is(err, domain.ErrFileChanged) || fileText(t, path) != "one" {
		t.Fatalf("the file is there already, and err is %v", err)
	}
	if err := write("two", domain.TextStamp([]byte("one"))); err != nil || fileText(t, path) != "two" {
		t.Fatalf("the text that was read: %v", err)
	}
	if err := write(" x \n\n", ""); err != nil || fileText(t, path) != " x \n\n" {
		t.Fatalf("spaces and line ends belong to the text: %q, %v", fileText(t, path), err)
	}
	if err := write("", ""); err != nil || fileText(t, path) != "" {
		t.Fatalf("an empty text is one too: %v", err)
	}
	if err := write("x", "none"); !errors.Is(err, domain.ErrFileChanged) {
		t.Fatalf("an empty file is there too, and err is %v", err)
	}
}

func TestWriteKeepsLinkAndMode(t *testing.T) {
	d := filesDispatcher(t)
	dir := t.TempDir()
	path, link := filepath.Join(dir, "a.sh"), filepath.Join(dir, "link")
	if err := errors.Join(os.WriteFile(path, []byte("one"), 0o750), os.Symlink(path, link)); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Execute(context.Background(), "file.write", map[string]any{"path": link, "text": "two"}); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(path)
	linked, _ := os.Lstat(link)
	if fileText(t, path) != "two" || info.Mode().Perm() != 0o750 || linked.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("%q with %v, link %v", fileText(t, path), info.Mode(), linked.Mode())
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".*")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestJSONValuesAreFoundAndChanged(t *testing.T) {
	d := filesDispatcher(t)
	ctx, path := context.Background(), filepath.Join(t.TempDir(), "a.json")
	if err := os.WriteFile(path, []byte(`{ "orders": [ {"id": 1}, {"id": 2} ] }`), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := d.Execute(ctx, "file.query", map[string]any{"path": path, "at": "orders[].id"})
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Done.([]fileValue); len(got) != 2 || got[1].Path != "orders[1].id" || got[1].Value != "2" {
		t.Fatalf("found %+v", got)
	}
	if _, err := d.Execute(ctx, "file.set_value", map[string]any{"path": path, "at": "orders[].id", "value": "3"}); err == nil {
		t.Fatal("two values can not be changed at once")
	}
	if _, err := d.Execute(ctx, "file.set_value", map[string]any{"path": path, "at": "orders[-1].id", "value": "three"}); err != nil {
		t.Fatal(err)
	}
	if got := fileText(t, path); got != `{ "orders": [ {"id": 1}, {"id": "three"} ] }` {
		t.Fatalf("the file is %s", got)
	}
}

func TestIncompleteFileActionsChangeNothing(t *testing.T) {
	d := filesDispatcher(t)
	ctx, path := context.Background(), filepath.Join(t.TempDir(), "a.json")
	const was = `{"a":{"b":1}}`
	if err := os.WriteFile(path, []byte(was), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		action string
		args   map[string]any
	}{
		{"file.write", map[string]any{}},
		{"file.write", map[string]any{"text": nil}},
		{"file.set_value", map[string]any{"value": "2"}},
		{"file.set_value", map[string]any{"at": "  ", "value": "2"}},
		{"file.set_value", map[string]any{"at": ".", "value": "2"}},
		{"file.set_value", map[string]any{"at": "a.", "value": "2"}},
		{"file.set_value", map[string]any{"at": "a.b"}},
		{"file.set_value", map[string]any{"at": "a.b", "value": nil}},
	} {
		tc.args["path"] = path
		if _, err := d.dispatchFile(ctx, tc.action, tc.args); err == nil || fileText(t, path) != was {
			t.Errorf("%s %v: %v, and the file is %s", tc.action, tc.args, err, fileText(t, path))
		}
	}
	for _, tc := range []struct{ at, value, want string }{{"a.b", "", `{"a":{"b":""}}`}, {"$", "[1]", `[1]`}} {
		if _, err := d.dispatchFile(ctx, "file.set_value", map[string]any{"path": path, "at": tc.at, "value": tc.value}); err != nil || fileText(t, path) != tc.want {
			t.Errorf("%s: %v, and the file is %s", tc.at, err, fileText(t, path))
		}
	}
}

func TestFileActionsDoNotWaitForAPipe(t *testing.T) {
	d := filesDispatcher(t)
	path := filepath.Join(t.TempDir(), "pipe.json")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Skip(err)
	}
	for _, action := range []string{"file.query", "file.write", "file.set_value"} {
		done := make(chan error, 1)
		go func() {
			_, err := d.Execute(context.Background(), action, map[string]any{"path": path, "at": "$", "text": "x", "value": "1"})
			done <- err
		}()
		select {
		case err := <-done:
			if err == nil {
				t.Errorf("%s: %v", action, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s hangs", action)
		}
	}
}
