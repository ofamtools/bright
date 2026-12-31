package daemon

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func TestTheStartLooksForCommitsToFinish(t *testing.T) {
	t.Setenv("MABUCHII_NO_EXEC", "") // with 1 it does not run git, and so leaves the note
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
	if err := os.WriteFile(noted, []byte(`{"top":"`+dir+`","gitDir":"`+dir+`","run":"run-1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	srv := NewServer(st, filepath.Join(dir, "b.sock"))
	t.Cleanup(srv.Stop)
	go func() { _ = srv.Start(t.Context()) }()
	for range 500 {
		if _, err := os.Stat(noted); errors.Is(err, os.ErrNotExist) {
			// The run is gone, so the feed says it.
			turn, err := st.Get(t.Context(), domain.Ref{Kind: "turn", ID: "commit-of-run-1"})
			if err != nil || !strings.Contains(turn.StringProp("response"), "Nothing is left to finish") {
				t.Errorf("the feed has %v, %v", turn.Props, err)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Error("the note is still there")
}
