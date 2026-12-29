package daemon

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
)

// While the old daemon waits for a slow request, panes go on printing and the owner goes on
// typing. All of it has to arrive, once and in order.
func TestUpgradeLosesNoOutputAndNoKeys(t *testing.T) {
	const lines = 1900                               // the history keeps 2000
	dir, err := os.MkdirTemp("/tmp", "bright-out-*") // a socket path has to be short
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	db, sock, typed := filepath.Join(dir, "b.db"), filepath.Join(dir, "b.sock"), filepath.Join(dir, "typed")
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	start := func(handoff string) *Server {
		st, err := store.Open(db)
		if err != nil {
			t.Error(err)
			return nil
		}
		srv := NewServer(st, sock)
		srv.SetHandoffPath(handoff)
		ended := make(chan struct{})
		go func() { defer close(ended); _ = srv.Start(ctx) }()
		t.Cleanup(func() { srv.Stop(); <-ended; _ = st.Close() })
		return srv
	}
	dial := func(generation int) *Client {
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			c, err := Dial(sock)
			if err != nil {
				continue
			}
			if st, err := c.Status(); err == nil && st.Generation >= generation {
				return c
			}
			_ = c.Detach()
		}
		t.Errorf("no daemon of generation %d", generation)
		return nil
	}

	first := start("")
	first.SetExecFunc(func(_ string, _, env []string) error {
		for _, kv := range env {
			if path, ok := strings.CutPrefix(kv, EnvDaemonHandoff+"="); ok {
				start(path)
			}
		}
		if c := dial(2); c != nil {
			_ = c.Detach()
		}
		return nil
	})
	owner := dial(1)
	if owner == nil {
		return
	}
	defer owner.Detach()
	spawn := func(id, command string) {
		if _, err := owner.Spawn(mux.SpawnOptions{ID: id, Harness: "shell", Command: command, Cols: 80, Rows: 24}); err != nil {
			t.Fatal(err)
		}
	}
	spawn("prints", fmt.Sprintf(`perl -e '$|=1; for (1..%d) { print "N$_\n"; select undef, undef, undef, 0.001 } sleep 60'`, lines))
	spawn("reads", "cat > "+typed)
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if text, _ := owner.SnapshotText("prints"); strings.Contains(text, "N") {
			break
		}
		if time.Now().After(end) {
			t.Fatal("nothing was printed")
		}
	}

	if !first.work.begin() {
		t.Fatal("no work can begin")
	}
	go func() { time.Sleep(time.Second); first.work.end() }()
	other, err := Dial(sock)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.UpgradeDaemon("/bin/ls"); err != nil {
		t.Fatal(err)
	}
	_ = other.Detach()

	var want strings.Builder
	keys := 0
	for upgraded := false; !upgraded || keys%50 != 0; keys++ {
		line := fmt.Sprintf("k%d\n", keys)
		want.WriteString(line)
		if err := owner.Write("reads", []byte(line)); err != nil {
			t.Fatalf("key %d: %v", keys, err)
		}
		if !upgraded {
			st, err := owner.Status()
			if err != nil {
				t.Fatal(err)
			}
			upgraded = st.Generation == 2
		}
		time.Sleep(5 * time.Millisecond)
	}

	last := fmt.Sprintf("N%d", lines)
	var got []string
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		hist, err := owner.SnapshotHistory("prints")
		if err != nil {
			t.Fatal(err)
		}
		if got = strings.Fields(strings.Join(hist.Lines, "\n")); len(got) > 0 && got[len(got)-1] == last {
			break
		}
	}
	for i, line := range got {
		if line != fmt.Sprintf("N%d", i+1) {
			t.Fatalf("line %d is %q, after %q", i+1, line, got[max(0, i-3):i])
		}
	}
	if len(got) != lines {
		t.Errorf("%d of %d lines", len(got), lines)
	}
	var read []byte
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end) && len(read) < want.Len(); time.Sleep(20 * time.Millisecond) {
		read, _ = os.ReadFile(typed)
	}
	if string(read) != want.String() {
		t.Errorf("typed %d keys, read:\n%s", keys, read)
	}
	t.Logf("%d lines, %d keys", len(got), keys)
}

// The client that asked for the upgrade may be gone.
func TestUpgradeNeedsNoOtherClient(t *testing.T) {
	srv, cli, _ := startTestDaemon(t)
	reached := make(chan struct{})
	srv.SetExecFunc(func(string, []string, []string) error {
		close(reached)
		return nil
	})
	if !srv.work.begin() {
		t.Fatal("no work can begin")
	}
	if _, err := cli.UpgradeDaemon("/bin/ls"); err != nil {
		t.Fatal(err)
	}
	_ = cli.Detach()
	last, err := net.Dial("unix", srv.sockPath) // the listener waits for the next one after it
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	_ = last.Close()
	srv.work.end()
	select {
	case <-reached:
	case <-time.After(10 * time.Second):
		t.Fatal("the upgrade waits for somebody to connect")
	}
}
