package daemon

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
)

func TestPaneSchemaExposesTermStatusAsFirstClassProperty(t *testing.T) {
	ctx := context.Background()
	_, _, st := startTestDaemon(t)

	nounRec, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: "pane"})
	if err != nil {
		t.Fatalf("get noun:pane: %v", err)
	}
	spec, ok := nounRec.NounSchema().PropertySpec("termStatus")
	if !ok {
		t.Fatal("noun:pane missing first-class termStatus property")
	}
	if spec.Type != domain.PropEnum || spec.Label == "" || spec.Description == "" {
		t.Fatalf("termStatus spec incomplete: %+v", spec)
	}
	if !slices.Equal(spec.Options, []string{"active", "quiet", "exited"}) {
		t.Fatalf("termStatus options = %v, want [active quiet exited]", spec.Options)
	}
	if spec.History != domain.HistoryLatest {
		t.Fatalf("termStatus history = %q, want %q", spec.History, domain.HistoryLatest)
	}
}

func TestIdleRepaintsUpdateTermStatusWithoutBumpingUpdatedAt(t *testing.T) {
	ctx := context.Background()
	srv, _, st := startTestDaemon(t)

	past := time.Now().UTC().Add(-2 * time.Minute).Truncate(time.Second)
	_, err := st.Create(ctx, "pane", "pane-idle-repaint", map[string]any{
		"title":      "Codex",
		"harness":    "codex",
		"model":      "default",
		"runStatus":  "idle",
		"termStatus": "quiet",
		"command":    "codex",
		"cwd":        "/tmp",
	})
	if err != nil {
		t.Fatalf("create pane: %v", err)
	}
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "pane", ID: "pane-idle-repaint"}, "updatedAt", past); err != nil {
		t.Fatalf("set updatedAt: %v", err)
	}

	// Idle pane repaints its clock (termStatus flips quiet -> active, then active -> quiet).
	for _, ts := range []string{"active", "active", "quiet"} {
		srv.onPaneStateChange(mux.PaneInfo{
			ID:         "pane-idle-repaint",
			Title:      "Codex",
			Harness:    "codex",
			Model:      "default",
			Command:    "codex",
			Cwd:        "/tmp",
			Status:     "idle",
			TermStatus: ts,
			Alive:      true,
		}, "› \n12:00:05 · 80% left\n")
		got, err := st.Get(ctx, domain.Ref{Kind: "pane", ID: "pane-idle-repaint"})
		if err != nil {
			t.Fatalf("get pane: %v", err)
		}
		if got.StringProp("runStatus") != "idle" {
			t.Fatalf("runStatus = %q, want idle", got.StringProp("runStatus"))
		}
		if got.StringProp("termStatus") != ts {
			t.Fatalf("termStatus = %q, want %q", got.StringProp("termStatus"), ts)
		}
		if !got.UpdatedAt.Equal(past) {
			t.Fatalf("idle repaint bumped updatedAt from %v to %v", past, got.UpdatedAt)
		}
	}

	// Real transition to running DOES bump updatedAt.
	srv.onPaneStateChange(mux.PaneInfo{
		ID:         "pane-idle-repaint",
		Title:      "Codex",
		Harness:    "codex",
		Model:      "default",
		Command:    "codex",
		Cwd:        "/tmp",
		Status:     "running",
		TermStatus: "active",
		Alive:      true,
	}, "Working on task...\n")
	running, err := st.Get(ctx, domain.Ref{Kind: "pane", ID: "pane-idle-repaint"})
	if err != nil {
		t.Fatalf("get running pane: %v", err)
	}
	if running.StringProp("runStatus") != "running" {
		t.Fatalf("runStatus = %q, want running", running.StringProp("runStatus"))
	}
	if !running.UpdatedAt.After(past) {
		t.Fatalf("transition to running did not advance updatedAt: %v <= %v", running.UpdatedAt, past)
	}
}

func TestDaemonHookRPCUpdatesLiveMuxAgentStatus(t *testing.T) {
	srv, cli, _ := startTestDaemon(t)

	info, err := cli.Spawn(mux.SpawnOptions{
		ID:      "pane-hook-live",
		Title:   "Live Agent",
		Harness: "claude",
		Command: "while :; do echo 'clock tick'; sleep 0.2; done",
		Cols:    80,
		Rows:    20,
	})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}

	// Codex/native turn-complete hook marks the live mux pane idle despite ongoing clock ticks.
	if _, err := cli.ReportHookRaw(json.RawMessage(`{"paneId":"` + info.ID + `","type":"agent-turn-complete","summary":"Finished"}`)); err != nil {
		t.Fatalf("ReportHookRaw turn-complete: %v", err)
	}
	got, ok := srv.mux.Get(info.ID)
	if !ok || got.Status != "idle" {
		t.Fatalf("after turn-complete hook: ok=%v status=%q, want idle", ok, got.Status)
	}

	// Subsequent periodic PTY output must NOT flip runStatus back to running.
	time.Sleep(350 * time.Millisecond)
	got, _ = srv.mux.Get(info.ID)
	if got.Status != "idle" {
		t.Fatalf("after ongoing PTY ticks: status=%q, want idle", got.Status)
	}
	if got.TermStatus != "active" {
		t.Fatalf("after ongoing PTY ticks: termStatus=%q, want active", got.TermStatus)
	}

	// PermissionRequest hook flips live mux pane to needs_input.
	if _, err := cli.ReportHookRaw(json.RawMessage(`{"paneId":"` + info.ID + `","event":"permission_request"}`)); err != nil {
		t.Fatalf("ReportHookRaw permission_request: %v", err)
	}
	got, _ = srv.mux.Get(info.ID)
	if got.Status != "needs_input" {
		t.Fatalf("after permission_request hook: status=%q, want needs_input", got.Status)
	}
}
