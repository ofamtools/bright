package daemon

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// After a quit and before an upgrade the store is closed, so everything that writes to it has
// to end first.
func TestStopWaitsForWhatWrites(t *testing.T) {
	const slow = 150 * time.Millisecond
	for name, stop := range map[string]func(*Server){
		"quit": (*Server).Stop,
		"upgrade": func(s *Server) {
			s.SetExecFunc(func(string, []string, []string) error { return nil })
			s.execUpgrade("/bin/true", "", nil)
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			st, err := store.Open(filepath.Join(dir, "b.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = st.Close() })
			if _, err := st.Create(t.Context(), "schedule", "due", map[string]any{"title": "Due", "enabled": true, "everySeconds": 60, "action": "turn.create"}); err != nil {
				t.Fatal(err)
			}
			srv := NewServer(st, filepath.Join(dir, "b.sock"))
			begun, wrote := make(chan string, 3), make(chan error, 3)
			write := func(what string) {
				begun <- what
				time.Sleep(slow)
				_, err := st.Create(context.Background(), "note", what, map[string]any{"title": what})
				wrote <- err
			}

			srv.scheduler.SetInvoker(func(context.Context, string, map[string]any) (any, error) {
				write("schedule")
				return nil, nil
			})
			srv.scheduler.Start()

			ctx, cancel := context.WithCancel(context.Background())
			tidied := make(chan struct{})
			srv.tidy = &historyTidy{cancel: cancel, ended: tidied}
			go func() {
				defer close(tidied)
				write("tidy")
				<-ctx.Done()
			}()

			if !srv.work.begin() {
				t.Fatal("no work can begin")
			}
			go func() {
				defer srv.work.end()
				for len(begun) < 2 { // the schedule takes a second to come
					time.Sleep(time.Millisecond)
				}
				write("request")
			}()

			for end := time.Now().Add(10 * time.Second); len(begun) < 3; time.Sleep(time.Millisecond) {
				if time.Now().After(end) {
					t.Fatalf("only %d of 3 began", len(begun))
				}
			}
			stop(srv)
			_ = st.Close()
			if len(wrote) != 3 {
				t.Errorf("%d of 3 had ended when the stop returned", len(wrote))
			}
			for range 3 {
				if err := <-wrote; err != nil {
					t.Errorf("a write came after the store was closed: %v", err)
				}
			}
			if srv.work.begin() {
				t.Error("work can begin after the stop")
			}
		})
	}
}

// The process ends when Start returns, so nothing of the stop may be left then.
func TestStartReturnsAfterTheStop(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "bright-stop-*") // a socket path has to be short
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	st, err := store.Open(filepath.Join(dir, "b.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	sock := filepath.Join(dir, "b.sock")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	srv, ended := NewServer(st, sock), make(chan error, 1)
	go func() { ended <- srv.Start(ctx) }()
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if c, err := Dial(sock); err == nil {
			_ = c.Detach()
			break
		}
		if time.Now().After(end) {
			t.Fatal("the daemon never answered")
		}
	}
	cancel()
	if err := <-ended; err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(PIDPath(sock)); !os.IsNotExist(err) {
		t.Errorf("the pid file is still there: %v", err)
	}
	if _, err := st.List(context.Background(), domain.Query{Kind: "pane"}); err != nil {
		t.Errorf("the store has to stay open for the caller: %v", err)
	}
}
