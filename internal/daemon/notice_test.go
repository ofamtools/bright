package daemon

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/store"
)

func TestNoticeReachesTheOpenWindows(t *testing.T) {
	t.Setenv("MABUCHII_NO_WEB", "1")
	dir, err := os.MkdirTemp("", "notice") // the path of a socket has to be short
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	st, err := store.Open(filepath.Join(dir, "bright.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	sock := filepath.Join(dir, "mabuchii.sock")
	srv := NewServer(st, sock)
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	go func() { ended <- srv.Start(ctx) }()
	defer func() {
		cancel()
		srv.Stop()
		<-ended
	}()
	var window *Client
	for deadline := time.Now().Add(5 * time.Second); window == nil; time.Sleep(20 * time.Millisecond) {
		if window, err = Dial(sock); err != nil && time.Now().After(deadline) {
			t.Fatal(err)
		}
	}
	defer window.Detach()
	heard := make(chan string, 8)
	window.SetNoticeCallback(func(text string) { heard <- text })
	agent, err := Dial(sock)
	if err != nil {
		t.Fatal(err)
	}
	defer agent.Detach()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if err := agent.SendNotice("Alpha: Shown in Finder"); err != nil {
			t.Fatal(err)
		}
		select {
		case got := <-heard:
			if got != "Alpha: Shown in Finder" {
				t.Fatalf("heard %q", got)
			}
			return
		case <-time.After(100 * time.Millisecond): // the window may still be joining
		}
	}
	t.Fatal("the window heard nothing")
}
