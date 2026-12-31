package dispatch

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
)

func TestTurnInitiatedByDispatchAndMessages(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(t.Context(), st); err != nil {
		t.Fatal(err)
	}
	cat := catalog.NewDefault()
	desk := &fakeDesk{
		panes: []mux.PaneInfo{
			{ID: "p-owner", Title: "Interactive", Harness: "claude", Alive: true},
			{ID: "p-pipe", Title: "Pipeline worker", Harness: "claude", Alive: true},
			{ID: "p-caller", Title: "Caller agent", Harness: "claude", Alive: true},
		},
	}
	d := New(st, cat, desk, nil)
	ctx := t.Context()

	_, _ = st.Create(ctx, "pane", "p-owner", map[string]any{"title": "Interactive", "harness": "claude", "runStatus": "idle"})
	_, _ = st.Create(ctx, "pane", "p-pipe", map[string]any{"title": "Pipeline worker", "harness": "claude", "runStatus": "idle", "runId": "run-42"})
	_, _ = st.Create(ctx, "pane", "p-caller", map[string]any{"title": "Caller agent", "harness": "claude", "runStatus": "idle"})
	_, _ = st.Patch(ctx, domain.Ref{Kind: "setting", ID: domain.MessageQueueSetting}, map[string]any{"value": domain.QueueOff})

	// 1. Owner via TUI SetOwner(true)
	isOwner := true
	d.SetOwner(func() bool { return isOwner })
	res, err := d.Execute(ctx, "pane.send", map[string]any{"id": "p-owner", "text": "Build feature X"})
	if err != nil {
		t.Fatalf("owner pane.send: %v", err)
	}
	if tr := res.Done.(domain.Record); tr.StringProp("initiatedBy") != domain.TurnInitiatedByOwner {
		t.Errorf("owner pane.send initiatedBy = %q, want %q", tr.StringProp("initiatedBy"), domain.TurnInitiatedByOwner)
	}

	// 2. Owner via Web page origin
	isOwner = false
	webRes, err := d.Execute(domain.WithOrigin(ctx, domain.OriginWebPage), "pane.send", map[string]any{"id": "p-owner", "text": "Web prompt"})
	if err != nil {
		t.Fatalf("web pane.send: %v", err)
	}
	if tr := webRes.Done.(domain.Record); tr.StringProp("initiatedBy") != domain.TurnInitiatedByOwner {
		t.Errorf("web pane.send initiatedBy = %q, want %q", tr.StringProp("initiatedBy"), domain.TurnInitiatedByOwner)
	}

	// 3. Pipeline via WithOrigin("Pipeline") and via pane runId
	pipeRes, err := d.Execute(domain.WithOrigin(ctx, "Pipeline"), "pane.send", map[string]any{"id": "p-owner", "text": "Run pipeline step"})
	if err != nil {
		t.Fatalf("pipeline origin pane.send: %v", err)
	}
	if tr := pipeRes.Done.(domain.Record); tr.StringProp("initiatedBy") != domain.TurnInitiatedByPipeline {
		t.Errorf("pipeline origin initiatedBy = %q, want %q", tr.StringProp("initiatedBy"), domain.TurnInitiatedByPipeline)
	}
	pipePaneRes, err := d.Execute(ctx, "pane.send", map[string]any{"id": "p-pipe", "text": "Run in pipeline pane"})
	if err != nil {
		t.Fatalf("pipeline pane pane.send: %v", err)
	}
	if tr := pipePaneRes.Done.(domain.Record); tr.StringProp("initiatedBy") != domain.TurnInitiatedByPipeline {
		t.Errorf("pipeline pane initiatedBy = %q, want %q", tr.StringProp("initiatedBy"), domain.TurnInitiatedByPipeline)
	}

	// 4. Agent via store.ByAgent context
	agentRes, err := d.Execute(store.ByAgent(ctx), "pane.send", map[string]any{"id": "p-owner", "text": "Agent handoff"})
	if err != nil {
		t.Fatalf("agent pane.send: %v", err)
	}
	if tr := agentRes.Done.(domain.Record); tr.StringProp("initiatedBy") != domain.TurnInitiatedByAgent {
		t.Errorf("agent pane.send initiatedBy = %q, want %q", tr.StringProp("initiatedBy"), domain.TurnInitiatedByAgent)
	}

	// 5. System via headless / schedule origin
	sysRes, err := d.Execute(domain.WithOrigin(ctx, "Schedule: nightly"), "pane.send", map[string]any{"id": "p-owner", "text": "Scheduled check"})
	if err != nil {
		t.Fatalf("system pane.send: %v", err)
	}
	if tr := sysRes.Done.(domain.Record); tr.StringProp("initiatedBy") != domain.TurnInitiatedBySystem {
		t.Errorf("schedule pane.send initiatedBy = %q, want %q", tr.StringProp("initiatedBy"), domain.TurnInitiatedBySystem)
	}

	// 6. Queued message delivery (messageSent) derives initiatedBy from message metadata
	msgCases := []struct {
		name string
		msg  map[string]any
		want string
	}{
		{"owner message", map[string]any{"paneId": "p-owner", "text": "Owner queued", "from": ownerName, "feed": true}, domain.TurnInitiatedByOwner},
		{"pipeline message", map[string]any{"paneId": "p-owner", "text": "Pipeline queued", "from": "Pipeline", "feed": true}, domain.TurnInitiatedByPipeline},
		{"agent message", map[string]any{"paneId": "p-owner", "text": "Peer queued", "from": "Caller agent", "fromPaneId": "p-caller", "feed": true}, domain.TurnInitiatedByAgent},
		{"system message", map[string]any{"paneId": "p-owner", "text": "System queued", "from": "Mabuchii", "feed": true}, domain.TurnInitiatedBySystem},
	}
	for _, tc := range msgCases {
		msgRec, err := st.Create(ctx, "message", "", tc.msg)
		if err != nil {
			t.Fatalf("%s create: %v", tc.name, err)
		}
		if err := d.messageSent(context.Background(), msgRec); err != nil {
			t.Fatalf("%s messageSent: %v", tc.name, err)
		}
		updatedMsg, _ := st.Get(ctx, msgRec.Ref())
		turnID := updatedMsg.StringProp("turnId")
		tr, err := st.Get(ctx, domain.Ref{Kind: "turn", ID: turnID})
		if err != nil {
			t.Fatalf("%s turn lookup (%q): %v", tc.name, turnID, err)
		}
		if got := tr.StringProp("initiatedBy"); got != tc.want {
			t.Errorf("%s: turn initiatedBy = %q, want %q", tc.name, got, tc.want)
		}
	}
}
