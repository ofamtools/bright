package reading

import (
	"iter"
	"slices"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

type linkSnapshot struct {
	paneSnapshot
	documents bool
	recs      []domain.Record
	asked     map[string]bool
}

func (s linkSnapshot) Flag(id string, fallback bool) bool {
	if id == domain.DashboardLinksDocumentsSetting {
		return s.documents
	}
	return fallback
}

func (s linkSnapshot) Records(kind string) iter.Seq[domain.Record] {
	s.asked[kind] = true
	return func(yield func(domain.Record) bool) {
		for _, rec := range s.recs {
			if rec.Kind == kind && !yield(rec) {
				return
			}
		}
	}
}

func TestLinksLeaveOutCapturedFiles(t *testing.T) {
	doc := func(id, path string) domain.Record {
		return domain.Record{Kind: "document", ID: id, Props: map[string]any{"title": id, "path": path}}
	}
	recs := []domain.Record{
		{Kind: "link", ID: "link"}, {Kind: "pr", ID: "pr"}, {Kind: "page", ID: "page"},
		doc("plan.md", "/work/docs/plan.md"),
		doc("main.go", "/work/main.go"), doc("core.json", "/work/core.json"), doc("clip.PNG", "/work/clip.PNG"), doc("run.sh", ""),
		doc("mabu", "/home/me/bin/mabu"), doc("step.md", "/work/runs/7/step.md"), doc("note.md", "/data/attachments/note.md"), doc("out.md", "/tmp/out.md"),
		{Kind: "document", ID: "noted", Props: map[string]any{"title": "noted", "path": "/work/noted.py", "body": "with a text"}},
	}
	for documents, want := range map[bool][]string{
		false: {"link", "pr", "page"},
		true:  {"link", "pr", "page", "plan.md"},
	} {
		s := linkSnapshot{documents: documents, recs: recs, asked: map[string]bool{}}
		x := reader{snap: s}
		var got []string
		for _, e := range x.links().entries {
			got = append(got, e.rec.ID)
		}
		if !slices.Equal(got, want) {
			t.Errorf("documents %v: %v, want %v", documents, got, want)
		}
		if s.asked["document"] != documents {
			t.Errorf("documents %v: asked for %v", documents, s.asked)
		}
	}
}
