package store

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/domain"
)

// TestDefaultKnowsAllThatIsSeeded: what is missing in Default can not be told from a wrong name.
func TestDefaultKnowsAllThatIsSeeded(t *testing.T) {
	ctx := context.Background()
	all, err := Builtins(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for kind, items := range map[string][]domain.Builtin{"noun": all.Nouns, "setting": all.Settings, "binding": all.Keys} {
		for _, it := range items {
			if _, ok := Default(domain.Ref{Kind: kind, ID: it.ID}); !ok {
				t.Errorf("%s %s is seeded, and Default does not know it", kind, it.ID)
			}
		}
	}
}

// The data are of a version only when all of it was added, whatever the changelog says.
func TestTheVersionIsNotedAfterACompleteMove(t *testing.T) {
	ctx := context.Background()
	was := buildinfo.Version
	t.Cleanup(func() { buildinfo.Version = was })
	path := filepath.Join(t.TempDir(), "b.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	moved := func(version string) (string, error) {
		buildinfo.Version = version
		err := st.MoveOn(ctx)
		by, serr := st.SavedBy(ctx)
		return by, errors.Join(err, serr)
	}
	if by, err := moved("v9.0.1"); by != "v9.0.1" || err != nil { // it has no lines in the changelog
		t.Fatalf("the data are of %q, %v", by, err)
	}

	// One write is left to do, and another program keeps it from being done.
	label := domain.Ref{Kind: "binding", ID: "spec.pane.switch_workspace"}
	if _, err := st.SetProperty(ctx, label, "label", "workspace"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec("PRAGMA busy_timeout=20"); err != nil {
		t.Fatal(err)
	}
	other, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err := other.db.Exec("BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	if by, err := moved("v9.0.2"); by != "v9.0.1" || err == nil {
		t.Errorf("behind a lock the data are of %q, %v", by, err)
	}
	if _, err := other.db.Exec("ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	if by, err := moved("v9.0.2"); by != "v9.0.2" || err != nil {
		t.Errorf("after the lock the data are of %q, %v", by, err)
	}
	if by, err := moved("v9.0.1"); by != "v9.0.2" || err != nil {
		t.Errorf("an older version made them %q, %v", by, err)
	}
}

func TestReadableFindsBrokenData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "b.db")
	if err := Readable(path, time.Second); err != nil {
		t.Errorf("no data yet: %v", err)
	}
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(st.Close(), Readable(path, time.Second)); err != nil {
		t.Errorf("good data: %v", err)
	}
	if err := os.WriteFile(path, bytes.Repeat([]byte("broken"), 2000), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Readable(path, time.Second); err == nil {
		t.Error("broken data count as readable")
	}
}
