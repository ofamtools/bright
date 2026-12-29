package signals

import (
	"context"
	"encoding/json"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestShellPaneScreenScanSkipsQuestionsDocsAndLinks(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	ext := NewExtractor(st)

	// Enable screen questions explicitly to prove shell panes still never create them.
	_, _ = st.Patch(ctx, domain.Ref{Kind: "setting", ID: domain.ScreenQuestionsSetting}, map[string]any{"value": true})
	_, _ = st.Create(ctx, "pane", "pane-sh", map[string]any{"title": "Interactive Shell", "harness": "shell"})

	screen := "README.md\ninternal/mux/mux.go\nhttps://example.com/docs\n" +
		"Should I run the migration now? [y/n]\n" +
		"Listening on http://localhost:3456\n"
	rep := ext.ScanDetailed(ctx, "pane-sh", "", screen)
	if rep.Created != 1 {
		t.Fatalf("created %d records from shell screen, want only 1 service: %+v", rep.Created, rep.Items)
	}
	if rep.Items[0].Kind != "service" {
		t.Fatalf("captured kind = %q, want service", rep.Items[0].Kind)
	}
	for _, kind := range []string{"question", "decision", "document", "link", "snippet"} {
		recs, _ := st.List(ctx, domain.Query{Kind: kind, Filters: map[string]string{"paneId": "pane-sh"}})
		if len(recs) != 0 {
			t.Fatalf("shell pane scan created %d unexpected %s records: %+v", len(recs), kind, recs)
		}
	}
}

func TestSubagentToolHookDoesNotMutateParentPaneOrCreateRecords(t *testing.T) {
	p := newHookPane(t)
	before, err := p.st.Get(context.Background(), domain.Ref{Kind: "pane", ID: "p"})
	if err != nil {
		t.Fatal(err)
	}

	raw, _ := json.Marshal(map[string]any{
		"harness":         "claude",
		"paneId":          "p",
		"hook_event_name": "SubagentStop",
		"agent_id":        "sub-42",
		"questions":       []any{map[string]any{"title": "Subagent question?"}},
		"touchedFiles":    []any{"internal/signals/hooks.go"},
	})
	ev, err := ParseHookPayload(raw)
	if err != nil {
		t.Fatal(err)
	}
	res := p.ex.IngestHook(context.Background(), ev)
	if res.Created != 0 || res.Updated != 0 || res.State != "" {
		t.Fatalf("subagent hook produced unexpected result: %+v", res)
	}
	after, err := p.st.Get(context.Background(), domain.Ref{Kind: "pane", ID: "p"})
	if err != nil {
		t.Fatal(err)
	}
	if after.StringProp("captureSource") != before.StringProp("captureSource") ||
		after.StringProp("lastHookAt") != before.StringProp("lastHookAt") {
		t.Fatalf("subagent hook mutated parent pane: before=%v after=%v", before.Props, after.Props)
	}
	for _, kind := range []string{"question", "decision", "document"} {
		recs, _ := p.st.List(context.Background(), domain.Query{Kind: kind, Filters: map[string]string{"paneId": "p"}})
		if len(recs) != 0 {
			t.Fatalf("subagent hook created %d unexpected %s records on parent pane", len(recs), kind)
		}
	}
}

func TestStopHookKeepsPaneRunStatusInValidEnum(t *testing.T) {
	p := newHookPane(t)
	p.prompt("p1", "check hooks")
	p.stop("p1", "All checked.")

	pane, err := p.st.Get(context.Background(), domain.Ref{Kind: "pane", ID: "p"})
	if err != nil {
		t.Fatal(err)
	}
	if got := pane.StringProp("runStatus"); got != "idle" {
		t.Fatalf("pane runStatus after Stop = %q, want idle", got)
	}
}
