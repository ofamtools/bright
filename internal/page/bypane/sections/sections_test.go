package sections

import (
	"slices"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

type stubSnap struct {
	page.Snapshot
	arts []domain.Record
	dots []domain.DotSpec
	recs map[domain.Ref]domain.Record
}

func (s stubSnap) Artifacts(string, string) []domain.Record { return s.arts }
func (s stubSnap) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return s.dots, render.DotRenderOptions{}
}
func (s stubSnap) Record(ref domain.Ref) (domain.Record, bool) {
	r, ok := s.recs[ref]
	return r, ok
}
func (s stubSnap) PaneTitle(string) string { return "" }

func TestBuildBadgesAllDotsAndOptOut(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	pane := domain.Record{Kind: "pane", ID: "pane-1", Props: map[string]any{"title": "worker"}}
	doc := domain.Record{Kind: "document", ID: "doc-1", UpdatedAt: now, Props: map[string]any{"title": "Design", "path": "/tmp/design.md"}}
	lnk := domain.Record{Kind: "link", ID: "lnk-1", UpdatedAt: now, Props: map[string]any{"title": "Docs", "url": "https://www.go.dev/doc"}}
	snp := domain.Record{Kind: "snippet", ID: "snp-1", UpdatedAt: now, Props: map[string]any{"title": "Helper"}}
	pg := domain.Record{Kind: "page", ID: "pg-1", UpdatedAt: now, Props: map[string]any{"title": "Overview", "slug": "overview"}}
	att := domain.Record{Kind: "attachment", ID: "att-1", UpdatedAt: now, Props: map[string]any{"title": "Screen.png"}}
	cmd := domain.Record{Kind: "command", ID: "cmd-1", UpdatedAt: now, Props: map[string]any{"title": "Test"}}
	answered := domain.Record{Kind: "question", ID: "q-done", Props: map[string]any{"status": "answered", "direction": "from_agent"}}

	snap := stubSnap{
		arts: []domain.Record{doc, lnk, answered},
		dots: []domain.DotSpec{
			{Ref: att.Ref(), Kind: "attachment", Label: "Screen.png"},
			{Ref: domain.Ref{Kind: "task", ID: "task-1"}, Kind: "task", Label: "Skip structural"},
		},
		recs: map[domain.Ref]domain.Record{att.Ref(): att, cmd.Ref(): cmd},
	}
	in := PaneInput{
		Pane: pane, TaskID: "task-1", Waiting: 2,
		Documents:   []domain.Record{doc},
		ExtraByPane: map[string]map[string][]domain.Record{"snippet": {"pane-1": {snp}}, "page": {"pane-1": {pg}}},
		Relations:   []domain.Relation{{From: pane.Ref(), Edge: "uses", To: cmd.Ref()}},
	}

	// Opt-out mode emits only the classic 6 badge slots.
	classic := BuildBadges(snap, in)
	var classicLabels []string
	for _, b := range classic {
		classicLabels = append(classicLabels, b.Label())
	}
	if want := []string{"2 messages waiting", "1 document"}; !slices.Equal(classicLabels, want) {
		t.Fatalf("classic badges = %v, want %v", classicLabels, want)
	}

	// All-dots mode emits deduplicated badges for every non-structural kind.
	in.AllDotBadges = true
	all := BuildBadges(snap, in)
	var allLabels []string
	for _, b := range all {
		allLabels = append(allLabels, b.Label())
	}
	wantAll := []string{"2 messages waiting", "1 document", "1 link", "1 page", "1 snippet", "1 attachment", "1 command"}
	if !slices.Equal(allLabels, wantAll) {
		t.Fatalf("all-dots badges = %v, want %v", allLabels, wantAll)
	}
}

func TestCollectDocsGlyphHostPathAndSort(t *testing.T) {
	t0 := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	pane := domain.Record{Kind: "pane", ID: "pane-1"}
	doc := domain.Record{Kind: "document", ID: "doc-1", UpdatedAt: t0, Props: map[string]any{"title": "Spec", "path": "/Users/alice/proj/bright/spec.md"}}
	lnk := domain.Record{Kind: "link", ID: "lnk-1", UpdatedAt: t0.Add(2 * time.Minute), Props: map[string]any{"title": "PR", "url": "https://www.github.com/org/repo/pull/1"}}
	pg := domain.Record{Kind: "page", ID: "pg-1", UpdatedAt: t0.Add(time.Minute), Props: map[string]any{"title": "Dashboard", "slug": "dash"}}
	archived := domain.Record{Kind: "document", ID: "doc-old", UpdatedAt: t0.Add(5 * time.Minute), Props: map[string]any{"title": "Old", "archived": true}}
	snp := domain.Record{Kind: "snippet", ID: "snp-1", UpdatedAt: t0.Add(3 * time.Minute), Props: map[string]any{"title": "Not a doc row"}}

	snap := stubSnap{arts: []domain.Record{doc, lnk, archived, snp}}
	rows := CollectDocs(snap, PaneInput{
		Pane:        pane,
		Documents:   []domain.Record{doc},
		ExtraByPane: map[string]map[string][]domain.Record{"page": {"pane-1": {pg}}},
	})
	if len(rows) != 3 {
		t.Fatalf("CollectDocs returned %d rows, want 3: %+v", len(rows), rows)
	}
	if rows[0].ID() != "link:lnk-1" || rows[0].Glyph() != "↗" || rows[0].Meta() != "github.com" {
		t.Errorf("row[0] = %+v", rows[0])
	}
	if rows[1].ID() != "page:pg-1" || rows[1].Glyph() != "◫" || rows[1].Meta() != "/dash" {
		t.Errorf("row[1] = %+v", rows[1])
	}
	if rows[2].ID() != "document:doc-1" || rows[2].Glyph() != "▤" || rows[2].Meta() == "" {
		t.Errorf("row[2] = %+v", rows[2])
	}
}

func TestCollectDocsNamesTitlelessRecordsBySlugOrPath(t *testing.T) {
	t0 := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	pg := domain.Record{Kind: "page", ID: "pg-1", UpdatedAt: t0.Add(time.Minute), Props: map[string]any{"slug": "dash"}}
	doc := domain.Record{Kind: "document", ID: "doc-1", UpdatedAt: t0, Props: map[string]any{"path": "/srv/spec.md"}}
	rows := CollectDocs(stubSnap{arts: []domain.Record{pg, doc}}, PaneInput{Pane: domain.Record{Kind: "pane", ID: "pane-1"}})
	if len(rows) != 2 || rows[0].Title() != "dash" || rows[1].Title() != domain.ShortCwd("/srv/spec.md") {
		t.Fatalf("titleless rows = %+v, want the slug and the path as titles", rows)
	}
}

func TestOpenBadgeAndPluralKind(t *testing.T) {
	now := time.Now()
	lnk := domain.Record{Kind: "link", ID: "lnk-1", UpdatedAt: now, Props: map[string]any{"title": "Docs", "url": "https://go.dev/doc"}}
	eff := OpenBadge(Badge{kind: "link", label: "1 link", recs: []domain.Record{lnk}}, "worker", "pane-1", now)
	if len(eff) != 1 {
		t.Fatalf("single-record OpenBadge = %#v", eff)
	}
	if op, ok := eff[0].(page.Open); !ok || op.Ref != lnk.Ref() {
		t.Fatalf("single-record OpenBadge = %#v", eff)
	}
	if got := PluralKind(3, "attachment"); got != "3 attachments" {
		t.Errorf("PluralKind = %q, want 3 attachments", got)
	}
	if got := PluralKind(36, "queue_entry"); got != "36 queue entries" {
		t.Errorf("PluralKind = %q, want 36 queue entries", got)
	}
	if got := PluralKind(1, "code_file"); got != "1 code file" {
		t.Errorf("PluralKind = %q, want 1 code file", got)
	}
	if got := BadgeSectionHeading(Badge{kind: "queue_entry"}); got != "QUEUE ENTRIES" {
		t.Errorf("BadgeSectionHeading = %q, want QUEUE ENTRIES", got)
	}
	rows := RowsForBadge(Badge{kind: "link", label: "1 link", recs: []domain.Record{lnk}}, "pane-1")
	if len(rows) != 1 || rows[0].Glyph() != "↗" || rows[0].Meta() != "go.dev" {
		t.Fatalf("RowsForBadge(link) = %+v", rows)
	}
}

// The setting takes the names that its description gives, although some kinds are singular.
func TestDefaultBadgeAtTakesKindsAndTheirNames(t *testing.T) {
	var badges []Badge
	for _, kind := range []string{"questions", "topics", "files", "documents", "prs", "link", "page", "attachment", "file", "queue_entry"} {
		badges = append(badges, Badge{kind: kind})
	}
	for name, want := range map[string]string{
		"topics": "topics", "documents": "documents", "Document": "documents", "links": "link", "link": "link", "pages": "page",
		"attachments": "attachment", "questions": "questions", "decisions": "questions", "PRs": "prs", "queue entries": "queue_entry",
		"files": "files", "file": "file", "changed files": "files", "first": "questions", "": "questions", "videos": "questions",
	} {
		if got := badges[DefaultBadgeAt(badges, name)].Kind(); got != want {
			t.Errorf("%q selects %q, want %q", name, got, want)
		}
	}
}
