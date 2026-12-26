package daemon

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"bright/internal/store"
)

func TestTheStartLooksForCommitsToFinish(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "bright-open-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	st, err := store.Open(filepath.Join(dir, "b.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	noted := filepath.Join(dir, "runs", "run-1", "open-commit.json")
	if err := os.MkdirAll(filepath.Dir(noted), 0o755); err != nil {
		t.Fatal(err)
	}
	// The commit itself was finished, so only the note of the run is left.
	if err := os.WriteFile(noted, []byte(`{"top":"`+dir+`","gitDir":"`+dir+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	srv := NewServer(st, filepath.Join(dir, "b.sock"))
	t.Cleanup(srv.Stop)
	go func() { _ = srv.Start(t.Context()) }()
	for range 500 {
		if _, err := os.Stat(noted); errors.Is(err, os.ErrNotExist) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Error("the note is still there")
}
