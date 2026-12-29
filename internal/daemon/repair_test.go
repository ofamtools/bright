package daemon

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
)

// shortDir keeps socket paths under the macOS limit.
func shortDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "bright-st-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func openStore(t *testing.T, path string) *store.Store {
	t.Helper()
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func putStatus(t *testing.T, st *store.Store, kind, id, prop, status, paneID string) {
	t.Helper()
	props := map[string]any{prop: status, "unread": false}
	if paneID != "" {
		props["paneId"] = paneID
	}
	if _, err := st.Upsert(context.Background(), kind, id, props); err != nil {
		t.Fatal(err)
	}
}

func getRecord(t *testing.T, st *store.Store, kind, id string) domain.Record {
	t.Helper()
	rec, err := st.Get(context.Background(), domain.Ref{Kind: kind, ID: id})
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

func TestStartRepairsStuckStatusesOnce(t *testing.T) {
	ctx := context.Background()
	dir := shortDir(t)
	st := openStore(t, filepath.Join(dir, "bright.db"))

	putStatus(t, st, "pane", "dead", "runStatus", "running", "")
	putStatus(t, st, "pane", "quiet", "runStatus", "idle", "")
	for _, id := range []string{"dead-1", "dead-2"} {
		putStatus(t, st, "turn", id, "status", "working", "dead")
	}
	// Older versions left earlier turns open.
	putStatus(t, st, "turn", "dead-1", "status", "working", "dead")
	putStatus(t, st, "turn", "gone-1", "status", "needs_input", "never-saved")
	putStatus(t, st, "turn", "failed-1", "status", "failed", "quiet")
	putStatus(t, st, "turn", "loose", "status", "queued", "")
	before := getRecord(t, st, "turn", "dead-1")

	serve := func(sock string) {
		t.Helper()
		srv := NewServer(st, sock)
		done := make(chan error, 1)
		go func() { done <- srv.Start(ctx) }()
		var c *Client
		for i := 0; i < 100 && c == nil; i++ {
			time.Sleep(20 * time.Millisecond)
			c, _ = Dial(sock)
		}
		if c == nil {
			t.Fatal("daemon did not start")
		}
		_, err := c.Status() // answered only after the repair
		_ = c.Detach()
		srv.Stop()
		if err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	serve(filepath.Join(dir, "a.sock"))

	for ref, want := range map[domain.Ref]string{
		{Kind: "pane", ID: "dead"}:     "exited",
		{Kind: "pane", ID: "quiet"}:    "idle",
		{Kind: "turn", ID: "dead-1"}:   "answered",
		{Kind: "turn", ID: "dead-2"}:   "done",
		{Kind: "turn", ID: "gone-1"}:   "done",
		{Kind: "turn", ID: "failed-1"}: "failed",
		{Kind: "turn", ID: "loose"}:    "queued",
	} {
		prop := map[string]string{"pane": "runStatus", "turn": "status"}[ref.Kind]
		if got := getRecord(t, st, ref.Kind, ref.ID).StringProp(prop); got != want {
			t.Errorf("%s = %q, want %q", ref, got, want)
		}
	}
	after := getRecord(t, st, "turn", "dead-1")
	if !after.UpdatedAt.Equal(before.UpdatedAt) || after.BoolProp("unread") {
		t.Errorf("the repair counted as activity: %+v", after)
	}

	epoch := st.Epoch()
	serve(filepath.Join(dir, "b.sock"))
	if st.Epoch() != epoch {
		t.Error("a second start wrote records again")
	}
}

// A pane redraws when the new daemon adopts it. That must not reopen its turn.
func TestUpgradeKeepsFinishedTurnsFinished(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the real binary")
	}
	dir := shortDir(t)
	bin, sock, db := filepath.Join(dir, "bright"), filepath.Join(dir, "b.sock"), filepath.Join(dir, "bright.db")
	buildBrightBinary(t, bin, "v0.0.1", "aaa1111")
	c, err := EnsureRunningWithExe(db, sock, bin)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if c, err := Dial(sock); err == nil {
			_ = c.StopDaemon()
			_ = c.Detach()
		}
	})
	defer c.Detach()
	st := openStore(t, db)

	want := map[string]string{"finished": "done", "asking": "needs_input"}
	quiet := map[string]string{"finished": "idle", "asking": "needs_input"}
	for id, text := range map[string]string{"finished": "ready", "asking": "Deploy? [y/n]"} {
		if _, err := c.Spawn(mux.SpawnOptions{
			ID: id, Command: `trap 'echo REPAINT' WINCH; echo '` + text + `'; while :; do sleep 0.05; done`, Cols: 80, Rows: 20,
		}); err != nil {
			t.Fatal(err)
		}
		waitPaneContains(t, c, id, text, 4*time.Second)
	}
	time.Sleep(3500 * time.Millisecond) // both panes go quiet and are reported
	for id := range want {
		if got := getRecord(t, st, "pane", id).StringProp("runStatus"); got != quiet[id] {
			t.Fatalf("pane %s = %q before the upgrade, want %q", id, got, quiet[id])
		}
		putStatus(t, st, "turn", "turn-"+id, "status", want[id], id)
	}

	if _, err := ExecUpgrade(db, sock, bin); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(4 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		for id := range want {
			if got := getRecord(t, st, "turn", "turn-"+id).StringProp("status"); got != want[id] {
				t.Fatalf("turn of pane %s became %q after the upgrade, want %q", id, got, want[id])
			}
		}
	}
	for id := range want {
		if text, _ := c.SnapshotText(id); !strings.Contains(text, "REPAINT") {
			t.Errorf("pane %s never redrew, so this test proved nothing:\n%s", id, text)
		}
	}
}
