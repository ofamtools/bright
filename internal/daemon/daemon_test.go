package daemon

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
)

func TestDaemonSurvivesClientDetachAndReattach(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Use short /tmp path so Unix socket stays well under macOS's 104-byte sun_path limit.
	dir, err := os.MkdirTemp("/tmp", "bright-d-*")
	if err != nil {
		t.Fatalf("mkdirtemp: %v", err)
	}
	defer os.RemoveAll(dir)
	dbPath := filepath.Join(dir, "bright.db")
	sockPath := filepath.Join(dir, "b.sock")

	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed: %v", err)
	}

	srv := NewServer(st, sockPath)
	doneCh := make(chan error, 1)
	go func() { doneCh <- srv.Start(ctx) }()
	defer srv.Stop()

	// Wait for daemon socket to come up.
	var c1 *Client
	for i := 0; i < 40; i++ {
		if c, derr := Dial(sockPath); derr == nil {
			c1 = c
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if c1 == nil {
		t.Fatalf("failed to dial daemon at %s", sockPath)
	}

	// Client 1 spawns a real PTY shell pane.
	pane, err := c1.Spawn(mux.SpawnOptions{
		ID:      "pane-persist-1",
		Title:   "Daemon Shell",
		Harness: "shell",
		Command: "sh",
		Cols:    80,
		Rows:    20,
	})
	if err != nil {
		t.Fatalf("spawn via daemon: %v", err)
	}
	time.Sleep(150 * time.Millisecond)
	if err := c1.SendLine(pane.ID, "echo DAEMON_SURVIVES_RESTART", true); err != nil {
		t.Fatalf("send line: %v", err)
	}

	// Wait until output appears.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if txt, err := c1.SnapshotText(pane.ID); err == nil && strings.Contains(txt, "DAEMON_SURVIVES_RESTART") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	// Client 1 detaches (simulating `ctrl+q` quitting Mabuchii TUI!) — pane MUST remain alive!
	if err := c1.Detach(); err != nil {
		t.Fatalf("detach c1: %v", err)
	}

	// Client 2 reattaches (simulating restarting Mabuchii TUI with a new binary!).
	c2, err := Dial(sockPath)
	if err != nil {
		t.Fatalf("reattach c2: %v", err)
	}
	defer c2.Detach()

	panes := c2.List()
	if len(panes) != 1 || panes[0].ID != "pane-persist-1" || !panes[0].Alive {
		t.Fatalf("expected live pane preserved across detach/reattach, got %+v", panes)
	}

	// Verify VT100 binary cell snapshot round-trip and live I/O after reattach!
	snap, err := c2.SnapshotCells(pane.ID, nil)
	if err != nil || snap.Cols != 80 || snap.Rows != 20 || len(snap.Cells) != 1600 {
		t.Fatalf("unexpected binary SnapshotCells: cols=%d rows=%d cells=%d err=%v", snap.Cols, snap.Rows, len(snap.Cells), err)
	}

	// Verify Client.Resize immediately updates local cache and invalidates stale-size snapshots!
	if err := c2.Resize(pane.ID, 120, 40); err != nil {
		t.Fatalf("Resize: %v", err)
	}
	if pInfo, ok := c2.Get(pane.ID); !ok || pInfo.Cols != 120 || pInfo.Rows != 40 {
		t.Fatalf("expected immediate cached size 120x40 after Resize, got %+v ok=%v", pInfo, ok)
	}
	resizedSnap, err := c2.SnapshotCells(pane.ID, nil)
	if err != nil || resizedSnap.Cols != 120 || resizedSnap.Rows != 40 || len(resizedSnap.Cells) != 120*40 {
		t.Fatalf("SnapshotCells returned stale size after Resize: cols=%d rows=%d cells=%d err=%v", resizedSnap.Cols, resizedSnap.Rows, len(resizedSnap.Cells), err)
	}
	if err := c2.SendLine(pane.ID, "echo REATTACHED_OK", true); err != nil {
		t.Fatalf("send line after reattach: %v", err)
	}
	deadline = time.Now().Add(3 * time.Second)
	saw := false
	for time.Now().Before(deadline) {
		if txt, err := c2.SnapshotText(pane.ID); err == nil && strings.Contains(txt, "REATTACHED_OK") {
			saw = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !saw {
		txt, _ := c2.SnapshotText(pane.ID)
		t.Fatalf("expected live PTY to respond after reattach, got %q", txt)
	}

	// Verify daemon.status reports accurate live state.
	stInfo, err := c2.Status()
	if err != nil || stInfo.PaneCount != 1 || stInfo.PID <= 0 {
		t.Fatalf("unexpected daemon status: %+v err=%v", stInfo, err)
	}

	// Verify daemon.stop shuts down cleanly.
	if err := c2.StopDaemon(); err != nil {
		t.Fatalf("StopDaemon: %v", err)
	}
	select {
	case err := <-doneCh:
		if err != nil {
			t.Fatalf("daemon start returned error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("daemon did not exit after StopDaemon")
	}
}
