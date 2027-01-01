package store

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestCaptureKeepsOneNamedLinkAtBothEnds(t *testing.T) {
	t.Parallel()
	st, file := ledgerStore(t)
	ctx := t.Context()
	other := openStore(t, file)
	window := other.NewWindow()
	for _, kind := range []string{"document", "code_file"} {
		artifact := domain.Ref{Kind: kind, ID: "sample-" + kind}
		pane := domain.Ref{Kind: "pane", ID: "source-" + kind}
		save(t, st, artifact, map[string]any{"paneId": pane.ID, "taskId": "build", "runId": "check"})
		if _, err := other.CheckOutside(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := window.Refresh(ctx); err != nil {
			t.Fatal(err)
		}
		for _, link := range []linkKey{
			{pane, "captured", artifact},
			{domain.Ref{Kind: "task", ID: "build"}, "has_artifact", artifact},
			{domain.Ref{Kind: "run", ID: "check"}, "produced", artifact},
			{artifact, "in_project", domain.Ref{Kind: "project", ID: "bright"}},
		} {
			if _, err := st.Relate(Capturing(ctx), link.from, link.edge, link.to, nil); err != nil {
				t.Fatal(err)
			}
		}
		if fresh, err := other.CheckOutside(ctx); err != nil || !fresh {
			t.Fatalf("outside capture: %v, %v", fresh, err)
		}
		if _, err := window.Refresh(ctx); err != nil {
			t.Fatal(err)
		}
		if links := window.Links(pane); len(links) != 1 || links[0].Edge != "captured" || links[0].To != artifact {
			t.Fatalf("pane links: %+v", links)
		}
		if links := window.Links(artifact); len(links) != 4 {
			t.Fatalf("artifact links: %+v", links)
		}
		// Extractors may set the project after wiring all links.
		save(t, st, artifact, map[string]any{"projectId": "bright"})
		links, err := st.Related(ctx, artifact, "")
		if err != nil || len(links) != 4 {
			t.Fatalf("after edit: %+v, %v", links, err)
		}
		for _, edge := range []string{"captured", "has_artifact", "in_project", "produced"} {
			if links, err := st.Related(ctx, artifact, edge); err != nil || len(links) != 1 {
				t.Fatalf("%s: %+v, %v", edge, links, err)
			}
		}
		if err := st.Unrelate(ctx, pane, "captured", artifact); err != nil {
			t.Fatal(err)
		}
		if links, err := st.Related(ctx, pane, ""); err != nil || len(links) != 1 || links[0].Edge != "paneId" {
			t.Fatalf("after unlink: %+v, %v", links, err)
		}
	}
}

func TestCaptureHistoryAndDedupeSettings(t *testing.T) {
	t.Parallel()
	st, _ := ledgerStore(t)
	ctx := t.Context()
	doc := domain.Ref{Kind: "document", ID: "history"}
	pane := domain.Ref{Kind: "pane", ID: "first"}
	save(t, st, domain.Ref{Kind: "setting", ID: DedupeCaptureEdgesSetting}, map[string]any{"value": false})
	save(t, st, doc, map[string]any{"paneId": pane.ID})
	const count = "SELECT COUNT(*) FROM events WHERE kind='relation.created'"
	before := number(t, st, count)
	if _, err := st.Relate(Capturing(ctx), pane, "captured", doc, nil); err != nil {
		t.Fatal(err)
	}
	if links, err := st.Related(ctx, pane, ""); err != nil || len(links) != 2 {
		t.Fatalf("opt out: %+v, %v", links, err)
	}
	if number(t, st, count) != before || number(t, st, "SELECT COUNT(*) FROM record_signals WHERE ref_kind='pane' AND ref_id='first'") != 1 {
		t.Fatal("automatic capture should signal without history")
	}
	if _, err := st.Relate(ctx, domain.Ref{Kind: "pane", ID: "manual"}, "captured", doc, nil); err != nil {
		t.Fatal(err)
	}
	if number(t, st, count) != before+1 {
		t.Fatal("manual capture missing from history")
	}
	save(t, st, domain.Ref{Kind: "step", ID: "ship"}, map[string]any{"pipelineId": "ship-it"})
	if seen, err := st.EverLinked(ctx, domain.Ref{Kind: "pipeline", ID: "ship-it"}, "has_step"); err != nil || !seen {
		t.Fatalf("step history: %v %v", seen, err)
	}
	save(t, st, domain.Ref{Kind: "setting", ID: KeepAllHistorySetting}, map[string]any{"value": true})
	before = number(t, st, count)
	if _, err := st.Relate(Capturing(ctx), domain.Ref{Kind: "pane", ID: "history"}, "captured", doc, nil); err != nil {
		t.Fatal(err)
	}
	if number(t, st, count) != before+1 {
		t.Fatal("keep_all dropped capture history")
	}
}
