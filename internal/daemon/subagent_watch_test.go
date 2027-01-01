package daemon

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func TestDaemonSubagentHookPushClearsWhenStopped(t *testing.T) {
	t.Setenv("MABUCHII_NO_WEB", "1")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Use short /tmp path so Unix socket stays well under macOS's 104-byte sun_path limit.
	dir, err := os.MkdirTemp("/tmp", "bsub-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	st, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "pane", "pane-d", map[string]any{"title": "Parent", "harness": "claude", "runStatus": "running"}); err != nil {
		t.Fatal(err)
	}

	// A finished subagent stays in the list for a time; this test is about its start and end.
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.SubagentDoneSecondsSetting}, "value", 0); err != nil {
		t.Fatal(err)
	}

	sock := filepath.Join(dir, "b.sock")
	srv := NewServer(st, sock)
	done := make(chan error, 1)
	go func() { done <- srv.Start(ctx) }()
	t.Cleanup(func() {
		srv.Stop()
		<-done
	})

	var cli *Client
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		cli, err = Dial(sock)
		if err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("dial daemon: %v", err)
	}
	defer cli.Detach()

	waitForCount := func(want int) {
		t.Helper()
		end := time.Now().Add(2 * time.Second)
		for time.Now().Before(end) {
			if len(cli.Subagents()) == want {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("Client.Subagents() count = %d (%+v), want %d", len(cli.Subagents()), cli.Subagents(), want)
	}

	startRaw, _ := json.Marshal(map[string]any{
		"harness":         "claude",
		"paneId":          "pane-d",
		"hook_event_name": "SubagentStart",
		"agent_id":        "sub-d1",
		"agent_type":      "Researcher",
	})
	if _, err := cli.ReportHookRaw(startRaw); err != nil {
		t.Fatalf("ReportHookRaw start: %v", err)
	}
	waitForCount(1)
	if got := cli.Subagents()[0]; got.ID != "sub-d1" || got.Name != "Researcher" {
		t.Fatalf("pushed subagent = %+v", got)
	}

	stopRaw, _ := json.Marshal(map[string]any{
		"harness":         "claude",
		"paneId":          "pane-d",
		"hook_event_name": "SubagentStop",
		"agent_id":        "sub-d1",
	})
	if _, err := cli.ReportHookRaw(stopRaw); err != nil {
		t.Fatalf("ReportHookRaw stop: %v", err)
	}
	waitForCount(0)
}
