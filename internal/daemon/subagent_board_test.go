package daemon

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
)

// A child pane is pushed while it works or waits for its background work, and no longer once its
// turn is idle.
func TestDaemonPushesChildPaneSubagentUntilIdle(t *testing.T) {
	t.Setenv("MABUCHII_NO_WEB", "1")
	t.Setenv("HOME", t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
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
	for deadline := time.Now().Add(3 * time.Second); cli == nil && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		cli, _ = Dial(sock)
	}
	if cli == nil {
		t.Fatal("no daemon")
	}
	defer cli.Detach()

	for _, id := range []string{"pane-lead", "pane-child"} {
		if _, err := cli.Spawn(mux.SpawnOptions{ID: id, Title: id, Harness: "claude", Command: "cat", Cols: 80, Rows: 24}); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = cli.Close(id) }()
	}
	if _, err := st.Upsert(ctx, "pane", "pane-child", map[string]any{"parentId": "pane-lead"}); err != nil {
		t.Fatal(err)
	}
	waitFor := func(want domain.SubagentState) {
		t.Helper()
		var got []domain.Subagent
		for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(15 * time.Millisecond) {
			got = cli.Subagents()
			if want == "" && len(got) == 0 || len(got) == 1 && got[0].State == want && got[0].PaneID == "pane-lead" {
				return
			}
		}
		t.Fatalf("pushed list = %+v, want state %q", got, want)
	}
	hook := func(m map[string]any) {
		t.Helper()
		m["harness"], m["paneId"] = "claude", "pane-child"
		raw, _ := json.Marshal(m)
		if _, err := cli.ReportHookRaw(raw); err != nil {
			t.Fatal(err)
		}
	}

	hook(map[string]any{"hook_event_name": "UserPromptSubmit", "prompt": "wait for the build"})
	waitFor(domain.SubagentRunning)
	if !cli.JoinsSubagents() {
		t.Fatal("the daemon did not say that its list is the whole one")
	}
	hook(map[string]any{"hook_event_name": "Stop", "last_assistant_message": "Waiting.", "background_tasks": []any{map[string]any{"id": "b"}}})
	waitFor(domain.SubagentBackground)
	hook(map[string]any{"hook_event_name": "Stop", "last_assistant_message": "Done.", "background_tasks": []any{}})
	waitFor("")
}

// The records that the join keeps follow the changes that it is told of.
func TestSubagentRecordsReadWhatChanged(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	r := newSubagentRecords(st.Get, st.List)
	now := time.Now()
	read := func() (lanes int, turn string) {
		t.Helper()
		r.reader(ctx, now)
		links, err := r.query(ctx, domain.Query{Kind: "lane"})
		if err != nil {
			t.Fatal(err)
		}
		turns, err := r.query(ctx, domain.Query{Kind: "turn", Filters: map[string]string{"paneId": "c"}, Limit: 5})
		if err != nil {
			t.Fatal(err)
		}
		if len(turns) > 0 {
			turn = turns[0].ID
		}
		return len(links), turn
	}
	write := func(kind, id string, props map[string]any) {
		t.Helper()
		if _, err := st.Upsert(ctx, kind, id, props); err != nil {
			t.Fatal(err)
		}
		r.changed(domain.Ref{Kind: kind, ID: id})
	}
	write("turn", "turn-1", map[string]any{"paneId": "c"})
	if lanes, turn := read(); lanes != 0 || turn != "turn-1" {
		t.Fatalf("at first: %d lanes, turn %q", lanes, turn)
	}
	write("lane", "lane-1", map[string]any{"orchestratorPaneId": "p", "paneId": "c"})
	write("turn", "turn-2", map[string]any{"paneId": "c"})
	if lanes, turn := read(); lanes != 1 || turn != "turn-2" {
		t.Fatalf("after a new lane and turn: %d lanes, turn %q", lanes, turn)
	}
	write("lane", "lane-1", map[string]any{"paneId": ""})
	write("turn", "turn-2", map[string]any{"archived": true})
	if lanes, turn := read(); lanes != 0 || turn != "turn-1" {
		t.Fatalf("after both went: %d lanes, turn %q", lanes, turn)
	}
}
