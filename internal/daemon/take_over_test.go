package daemon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
)

// The panes end with the daemon. So one of them that is wrong, and a socket that is gone, must not
// end it.
func TestOnePaneThatIsWrongCostsNoOther(t *testing.T) {
	dir := shortDir(t)
	st := openStore(t, filepath.Join(dir, "b.db"))
	sock := filepath.Join(dir, "b.sock")
	serve := func(handoff string) *Server {
		srv := NewServer(st, sock)
		srv.SetHandoffPath(handoff)
		go func() { _ = srv.Start(t.Context()) }()
		t.Cleanup(srv.Stop)
		return srv
	}
	dial := func(generation int) *Client {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			if c, err := Dial(sock); err == nil {
				if now, err := c.Status(); err == nil && now.Generation >= generation {
					t.Cleanup(func() { _ = c.Detach() })
					return c
				}
				_ = c.Detach()
			}
		}
		t.Fatal("no daemon answers")
		return nil
	}
	old := serve("")
	c := dial(1)
	for _, id := range []string{"torn", "lost", "well"} {
		if _, err := c.Spawn(mux.SpawnOptions{ID: id, Title: id, Harness: "shell", Command: "cat", Cols: 80, Rows: 24}); err != nil {
			t.Fatal(err)
		}
	}
	old.mux.HoldOutput(time.Second)
	path, files, _, err := old.ExportHandoff()
	if err != nil {
		t.Fatal(err)
	}
	var h map[string]any
	raw, _ := os.ReadFile(path)
	if err := json.Unmarshal(raw, &h); err != nil {
		t.Fatal(err)
	}
	panes := h["panes"].([]any)
	panes[0].(map[string]any)["termState"] = "not what it was"
	panes[1].(map[string]any)["fd"] = 1 << 20
	h["unixFD"] = 1 << 20
	raw, _ = json.Marshal(h)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	old.mu.Lock()
	old.handedOver = files
	_ = old.listener.Close() // as the exec does it
	_ = files[0].Close()     // the socket, which is gone
	old.mu.Unlock()

	serve(path)
	c = dial(2)
	for _, id := range []string{"torn", "well"} {
		if err := c.SendLine(id, "hello "+id, true); err != nil {
			t.Fatal(err)
		}
		for end := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
			if text, _ := c.SnapshotText(id); strings.Count(text, "hello "+id) >= 2 { // typed, and what cat says
				break
			}
			if time.Now().After(end) {
				t.Fatalf("the pane %s does not go on", id)
			}
		}
	}
	turns, err := st.List(t.Context(), domain.Query{Kind: "turn"})
	if err != nil || len(turns) != 1 {
		t.Fatalf("the feed has %v, %v", turns, err)
	}
	said := turns[0].StringProp("response")
	for _, want := range []string{`"torn"`, `"lost"`, "socket"} {
		if !strings.Contains(said, want) {
			t.Errorf("it does not say %s: %s", want, said)
		}
	}
	if strings.Contains(said, `"well"`) {
		t.Errorf("it names a pane that came along: %s", said)
	}
}
