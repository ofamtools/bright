package dispatch

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

// The same content is saved once. The known record then belongs to the projects and the pane of
// the new capture too. A caller that names an ID gets a record with that ID.
func TestCreatingKnownContentReusesTheRecordAndLinksIt(t *testing.T) {
	ctx := context.Background()
	disp, st := newProjectTestDispatcher(t)
	first, _ := st.Create(ctx, "project", "proj-first", map[string]any{"title": "First"})
	second, _ := st.Create(ctx, "project", "proj-second", map[string]any{"title": "Second"})
	lane, _ := st.Create(ctx, "lane", "lane-1", map[string]any{"title": "Lane"})
	pane, _ := st.Create(ctx, "pane", "pane-1", map[string]any{"title": "Pane", "laneId": lane.ID})
	_, _ = st.Relate(ctx, pane.Ref(), EdgeInProject, second.Ref(), nil)

	body := strings.Repeat("the store is the only owner of the records ", 3)
	create := func(id string, more map[string]any) domain.Record {
		t.Helper()
		args := map[string]any{"kind": "document", "id": id, "props": map[string]any{"title": "Doc", "body": body}}
		for k, v := range more {
			args["props"].(map[string]any)[k] = v
		}
		res, err := disp.Execute(ctx, "record.create", args)
		if err != nil {
			t.Fatal(err)
		}
		rec, _ := res.Done.(domain.Record)
		return rec
	}
	known := create("doc-1", map[string]any{"projectId": first.ID})
	if got := create("doc-2", nil); got.ID != "doc-2" {
		t.Fatalf("a named ID gives %q, want doc-2", got.ID)
	}
	if err := st.Delete(ctx, domain.Ref{Kind: "document", ID: "doc-2"}); err != nil {
		t.Fatal(err)
	}

	if got := create("", map[string]any{"paneId": pane.ID}); got.ID != known.ID {
		t.Fatalf("known content gives %q, want %q", got.ID, known.ID)
	}
	rels, _ := st.Related(ctx, known.Ref(), "")
	if !hasRel(rels, known.Ref(), EdgeInProject, first.Ref()) || !hasRel(rels, known.Ref(), EdgeInProject, second.Ref()) {
		t.Errorf("it is in both projects: %+v", rels)
	}
	if !hasRel(rels, lane.Ref(), EdgeHasArtifact, known.Ref()) {
		t.Errorf("the lane of the pane has it: %+v", rels)
	}
}
