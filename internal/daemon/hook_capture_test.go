package daemon

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/signals"
	"ofam.dev/mabuchii/internal/store"
)

func startTestDaemon(t *testing.T) (*Server, *Client, *store.Store) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	dir, err := os.MkdirTemp("/tmp", "bright-hook-*")
	if err != nil {
		t.Fatalf("mkdirtemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	st, err := store.Open(filepath.Join(dir, "bright.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed: %v", err)
	}

	sockPath := filepath.Join(dir, "b.sock")
	srv := NewServer(st, sockPath)
	t.Cleanup(srv.Stop)
	go func() { _ = srv.Start(ctx) }()

	var cli *Client
	for i := 0; i < 40; i++ {
		if c, derr := Dial(sockPath); derr == nil {
			cli = c
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if cli == nil {
		t.Fatalf("failed to dial daemon at %s", sockPath)
	}
	t.Cleanup(func() { _ = cli.Detach() })
	return srv, cli, st
}

func TestDaemonHookTakesPrecedenceOverNoisyVTSnapshot(t *testing.T) {
	ctx := context.Background()
	srv, cli, st := startTestDaemon(t)
	_, _ = st.Upsert(ctx, "setting", domain.CodeFileCaptureSetting, map[string]any{"value": true})

	_, _ = st.Create(ctx, "task", "task-hc", map[string]any{"title": "Hook Capture Task"})
	_, _ = st.Create(ctx, "pane", "pane-hc", map[string]any{"title": "Hook Pane", "taskId": "task-hc", "harness": "claude"})
	_, _ = st.Create(ctx, "turn", "turn-hc", map[string]any{"paneId": "pane-hc", "taskId": "task-hc", "status": "working"})

	// 1. Agent delivers a structured hook via daemon RPC (`agent.hook`).
	res, err := cli.ReportHook(signals.HookEvent{
		PaneID:       "pane-hc",
		Event:        "Stop",
		State:        "done",
		Summary:      "Refactored extractor coalescing and verified race tests pass.",
		TouchedFiles: []string{"internal/signals/extractor.go", "internal/daemon/server.go"},
		Links:        []signals.HookLink{{Title: "Design Doc", URL: "https://docs.example.com/coalesce?v=1"}},
		PRs:          []signals.HookPR{{URL: "https://github.com/acme/bright/pull/512"}},
	})
	if err != nil {
		t.Fatalf("ReportHook: %v", err)
	}
	if res.TurnID != "turn-hc" || res.TaskID != "task-hc" || res.Created < 4 {
		t.Fatalf("unexpected hook result: %+v", res)
	}

	// The daemon tidies up what it holds of panes that it does not run (it does so all the time).
	// This pane is not in its list, as one that was just opened or closed.
	srv.scanLiveSubagentsOnce(ctx)

	// 2. Subsequent noisy VT state-change callback fires with prompt chrome & ANSI garbage.
	noisyVT := "\x1b[90m──────────────────────────────\x1b[0m\n" +
		"❯ \n" +
		"  ? for shortcuts · shift+tab to cycle · 80% context left\n" +
		"alice@macbook:~/bright %\n"
	srv.onPaneStateChange(mux.PaneInfo{
		ID:      "pane-hc",
		Title:   "Hook Pane",
		Harness: "claude",
		Status:  "running",
		Alive:   true,
	}, noisyVT)

	// Hook-captured response & done status MUST stay intact!
	tr, err := st.Get(ctx, domain.Ref{Kind: "turn", ID: "turn-hc"})
	if err != nil {
		t.Fatalf("get turn: %v", err)
	}
	if tr.StringProp("captureSource") != "hook" {
		t.Fatalf("captureSource = %q, want hook", tr.StringProp("captureSource"))
	}
	if tr.StringProp("status") != "done" {
		t.Fatalf("status bounced to %q, want done", tr.StringProp("status"))
	}
	if tr.StringProp("response") != "Refactored extractor coalescing and verified race tests pass." {
		t.Fatalf("hook response overwritten by VT noise: %q", tr.StringProp("response"))
	}

	// 3. Raw Claude Code PostToolUse payload over RPC also works cleanly.
	raw := json.RawMessage(`{
		"pane_id": "pane-hc",
		"hook_event_name": "PostToolUse",
		"tool_name": "Write",
		"tool_input": {"file_path": "internal/signals/parse.go"}
	}`)
	rawRes, err := cli.ReportHookRaw(raw)
	if err != nil {
		t.Fatalf("ReportHookRaw: %v", err)
	}
	if rawRes.Created < 1 {
		t.Fatalf("expected Write hook to capture parse.go, got %+v", rawRes)
	}
}

func TestDaemonFallbackVTCaptureStripsANSIAndPromptChrome(t *testing.T) {
	ctx := context.Background()
	srv, _, st := startTestDaemon(t)

	_, _ = st.Create(ctx, "task", "task-vt", map[string]any{"title": "VT Fallback Task"})
	_, _ = st.Create(ctx, "pane", "pane-vt", map[string]any{"title": "VT Pane", "taskId": "task-vt"})
	_, _ = st.Create(ctx, "turn", "turn-vt", map[string]any{"paneId": "pane-vt", "taskId": "task-vt", "status": "working"})

	// Realistic noisy terminal output containing ANSI, meaningful output, and bottom chrome.
	vtOut := "\x1b[1;36mBuilt binary successfully.\x1b[0m\n" +
		"Updated internal/daemon/server.go:715\n" +
		"────────────────────────────────\n" +
		"❯ \n" +
		"  ? for shortcuts · esc to interrupt\n"
	srv.onPaneStateChange(mux.PaneInfo{
		ID:      "pane-vt",
		Title:   "VT Pane",
		Harness: "claude",
		Status:  "idle",
		Alive:   true,
	}, vtOut)

	tr, err := st.Get(ctx, domain.Ref{Kind: "turn", ID: "turn-vt"})
	if err != nil {
		t.Fatalf("get turn: %v", err)
	}
	resp := tr.StringProp("response")
	if strings.Contains(resp, "\x1b[") || strings.Contains(resp, "for shortcuts") || strings.Contains(resp, "────") || strings.Contains(resp, "❯") {
		t.Fatalf("fallback VT capture leaked ANSI or prompt chrome: %q", resp)
	}
	if !strings.Contains(resp, "Built binary successfully.") || !strings.Contains(resp, "internal/daemon/server.go:715") {
		t.Fatalf("fallback VT capture dropped meaningful lines: %q", resp)
	}

	// Verify taskId was inherited from stored pane record onto extracted code_file when capture is enabled.
	_, _ = st.Upsert(ctx, "setting", domain.CodeFileCaptureSetting, map[string]any{"value": true})
	srv.onPaneStateChange(mux.PaneInfo{
		ID:      "pane-vt",
		Title:   "VT Pane",
		Harness: "claude",
		Status:  "idle",
		Alive:   true,
	}, vtOut)
	codeFiles, _ := st.List(ctx, domain.Query{Kind: domain.CodeFileKind})
	found := false
	for _, d := range codeFiles {
		if d.StringProp("path") == "internal/daemon/server.go" && d.StringProp("taskId") == "task-vt" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected code_file internal/daemon/server.go wired to task-vt, got %+v", codeFiles)
	}

	// Chrome-only screen update later must NOT clobber the meaningful captured response!
	srv.onPaneStateChange(mux.PaneInfo{
		ID:      "pane-vt",
		Title:   "VT Pane",
		Harness: "claude",
		Status:  "idle",
		Alive:   true,
	}, "────────\n❯ \n? for shortcuts\n")
	trAfter, _ := st.Get(ctx, domain.Ref{Kind: "turn", ID: "turn-vt"})
	if trAfter.StringProp("response") != resp {
		t.Fatalf("chrome-only VT snapshot overwrote good response: got %q, want %q", trAfter.StringProp("response"), resp)
	}
}

func TestDaemonHookAndStateChangeConcurrentRaceSafety(t *testing.T) {
	ctx := context.Background()
	srv, cli, st := startTestDaemon(t)

	_, _ = st.Create(ctx, "pane", "pane-rc", map[string]any{"title": "Race Pane"})
	_, _ = st.Create(ctx, "turn", "turn-rc", map[string]any{"paneId": "pane-rc", "status": "working"})

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 10; i++ {
			_, _ = cli.ReportHook(signals.HookEvent{
				PaneID:  "pane-rc",
				State:   "running",
				Summary: "Hook update",
			})
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 10; i++ {
			srv.onPaneStateChange(mux.PaneInfo{ID: "pane-rc", Status: "running", Alive: true}, "Running tests...\n❯ \n")
		}
	}()
	wg.Wait()
}

// The screen must not take the place of a prompt or answer that the tool's own hooks gave,
// also not between the two.
func TestScreenLeavesToolHookTurnsAlone(t *testing.T) {
	ctx := context.Background()
	srv, _, st := startTestDaemon(t)
	_, _ = st.Create(ctx, "pane", "pane-th", map[string]any{"title": "Agent", "harness": "claude"})
	_, _ = st.Create(ctx, "turn", "turn-th", map[string]any{"paneId": "pane-th", "prompt": "ido it", "status": "working"})
	send := func(payload string) {
		t.Helper()
		ev, err := signals.ParseHookPayload(json.RawMessage(payload))
		if err != nil {
			t.Fatal(err)
		}
		srv.signals.IngestHook(ctx, ev)
	}
	check := func(response, status string) {
		t.Helper()
		srv.onPaneStateChange(mux.PaneInfo{ID: "pane-th", Harness: "claude", Status: "running"}, "spinner\nscreen text")
		tr, err := st.Get(ctx, domain.Ref{Kind: "turn", ID: "turn-th"})
		if err != nil || tr.StringProp("prompt") != "do it" || tr.StringProp("response") != response || tr.StringProp("status") != status {
			t.Fatalf("turn = %v (%v)", tr.Props, err)
		}
	}
	send(`{"harness":"claude","paneId":"pane-th","hook_event_name":"UserPromptSubmit","prompt_id":"a","prompt":"do it"}`)
	check("", "working")
	send(`{"harness":"claude","paneId":"pane-th","hook_event_name":"Stop","prompt_id":"a","last_assistant_message":"Done."}`)
	check("Done.", "done")
}
