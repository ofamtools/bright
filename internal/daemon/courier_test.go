package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
)

func TestRawSendLineCallWaitsForTheOkay(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "bright-courier") // a socket path must be short
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	st, err := store.Open(filepath.Join(dir, "b.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(t.Context(), st); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "b.sock")
	srv := NewServer(st, sock)
	go func() { _ = srv.Start(t.Context()) }()
	t.Cleanup(func() { srv.Stop() })
	var c *Client
	for range 80 {
		if c, err = Dial(sock); err == nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Detach() })
	pane, err := c.Spawn(mux.SpawnOptions{ID: "p", Title: "P", Harness: "shell", Command: "cat"})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.call("mux.send_line", map[string]any{"id": pane.ID, "text": "around the queue", "submit": true}, nil); err != nil {
		t.Fatal(err)
	}
	open, err := st.OpenMessages(t.Context())
	if err != nil || len(open) != 1 || open[0].StringProp("state") != domain.MessageWaiting {
		t.Fatalf("messages = %+v, %v", open, err)
	}
	time.Sleep(400 * time.Millisecond) // more than one round of the courier
	if text, _ := c.SnapshotText(pane.ID); strings.Contains(text, "around") {
		t.Fatalf("it was typed without the okay:\n%s", text)
	}
}
