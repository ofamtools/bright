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

func TestUnreadBadgeFrontOfListHeterogeneousAndNotDefault(t *testing.T) {
	t0 := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	pane := domain.Record{Kind: "pane", ID: "pane-1", Props: map[string]any{"title": "worker", "unread": true}}
	turnDone := domain.Record{Kind: "turn", ID: "t-1", UpdatedAt: t0.Add(4 * time.Minute), Props: map[string]any{
		"paneId": "pane-1", "harness": "claude", "status": "done", "unread": true, "prompt": "Fix race", "response": "Fixed the worker race.\nMore details.",
	}}
	turnRunning := domain.Record{Kind: "turn", ID: "t-run", UpdatedAt: t0.Add(5 * time.Minute), Props: map[string]any{
		"paneId": "pane-1", "harness": "claude", "status": "running", "unread": true, "prompt": "Still going",
	}}
	turnShell := domain.Record{Kind: "turn", ID: "t-sh", UpdatedAt: t0.Add(5 * time.Minute), Props: map[string]any{
		"paneId": "pane-1", "harness": "shell", "status": "done", "unread": true, "prompt": "ls", "response": "ok",
	}}
	turnRead := domain.Record{Kind: "turn", ID: "t-read", UpdatedAt: t0.Add(time.Minute), Props: map[string]any{
		"paneId": "pane-1", "harness": "claude", "status": "done", "unread": false, "prompt": "Old", "response": "Done",
	}}
	decNew := domain.Record{Kind: "decision", ID: "dec-1", UpdatedAt: t0.Add(3 * time.Minute), Props: map[string]any{
		"paneId": "pane-1", "status": "open", "direction": "from_agent", "title": "Ship now?", "groupTitle": "Release",
	}}
	pg := domain.Record{Kind: "page", ID: "pg-1", UpdatedAt: t0.Add(2 * time.Minute), Props: map[string]any{
		"paneId": "pane-1", "title": "Rollout Plan", "slug": "rollout", "unread": true,
	}}
	cmt := domain.Record{Kind: "comment", ID: "cmt-1", UpdatedAt: t0.Add(time.Minute), Props: map[string]any{
		"authorPaneId": "pane-1", "author": "alice", "body": "Check nil case\nsecond line", "unread": true,
	}}
	docRead := domain.Record{Kind: "document", ID: "doc-1", UpdatedAt: t0, Props: map[string]any{
		"paneId": "pane-1", "title": "Spec", "unread": false,
	}}

	in := PaneInput{
		Pane:         pane,
		Turns:        []domain.Record{turnDone, turnRunning, turnShell, turnRead},
		Questions:    []domain.Record{decNew},
		Documents:    []domain.Record{docRead},
		ExtraByPane:  map[string]map[string][]domain.Record{"page": {"pane-1": {pg}}, "comment": {"pane-1": {cmt}}},
		AllDotBadges: true, BadgeSection: true, UnreadBadge: true, TopicCount: 2,
	}
	badges := BuildBadges(stubSnap{}, in)
	if len(badges) < 2 || badges[0].Kind() != UnreadBadgeKind || badges[0].Label() != "4 unread" {
		t.Fatalf("expected leading '4 unread' badge, got %+v", badges)
	}
	if BadgeSectionHeading(badges[0]) != "UNREAD" {
		t.Fatalf("BadgeSectionHeading(unread) = %q, want UNREAD", BadgeSectionHeading(badges[0]))
	}
	// Never selected by default unless explicitly requested.
	if got := badges[DefaultBadgeAt(badges, "topics")].Kind(); got != TopicsBadgeKind {
		t.Errorf("default topics selected %q, want topics", got)
	}
	if got := badges[DefaultBadgeAt(badges, "")].Kind(); got != "questions" {
		t.Errorf("blank default selected %q, want questions (skip unread)", got)
	}
	if got := badges[DefaultBadgeAt(badges, "first")].Kind(); got != "questions" {
		t.Errorf("first default selected %q, want questions (skip unread)", got)
	}
	if got := badges[DefaultBadgeAt(badges, "unread")].Kind(); got != UnreadBadgeKind {
		t.Errorf("explicit unread default selected %q, want unread", got)
	}
	if got := DefaultBadgeAt([]Badge{badges[0]}, "topics"); got != -1 {
		t.Errorf("sole unread badge default index = %d, want -1", got)
	}
	if got := DefaultBadgeAt([]Badge{badges[0]}, "unread"); got != 0 {
		t.Errorf("sole unread badge explicit unread index = %d, want 0", got)
	}

	// Heterogeneous 1-line rows sorted newest first with kind labels.
	rows := RowsForBadge(badges[0], "pane-1")
	if len(rows) != 4 {
		t.Fatalf("RowsForBadge(unread) = %d rows, want 4: %+v", len(rows), rows)
	}
	wantIDs := []string{"turn:t-1", "decision:dec-1", "page:pg-1", "comment:cmt-1"}
	if gotIDs := DocIDs(rows); !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("unread row order = %v, want %v", gotIDs, wantIDs)
	}
	if rows[0].Title() != "Fixed the worker race. More details." || rows[0].Meta() != "turn · claude" || rows[0].Glyph() != "●" {
		t.Errorf("turn row = %+v", rows[0])
	}
	if rows[1].Title() != "Ship now?" || rows[1].Meta() != "decision · Release" || rows[1].Glyph() != "?" {
		t.Errorf("decision row = %+v", rows[1])
	}
	if rows[2].Title() != "Rollout Plan" || rows[2].Meta() != "page · /rollout" || rows[2].Glyph() != "◫" {
		t.Errorf("page row = %+v", rows[2])
	}
	if rows[3].Title() != "Check nil case second line" || rows[3].Meta() != "comment · alice" || rows[3].Glyph() != "❞" {
		t.Errorf("comment row = %+v", rows[3])
	}

	// Opt-out hides the unread badge completely.
	in.UnreadBadge = false
	off := BuildBadges(stubSnap{}, in)
	if len(off) > 0 && off[0].Kind() == UnreadBadgeKind {
		t.Fatalf("UnreadBadge=false still emitted unread badge: %+v", off)
	}
}

func TestUnreadBadgeScopesSharedTaskRecordsToPane(t *testing.T) {
	item := func(kind, id, owner, author string) domain.Record {
		return domain.Record{Kind: kind, ID: id, Props: map[string]any{
			"taskId": "task-1", "paneId": owner, "authorPaneId": author, "status": "done", "unread": true,
		}}
	}
	own := item("turn", "mine", "a", "")
	other := item("turn", "theirs", "b", "")
	shared := item("decision", "shared", "", "")
	snap := stubSnap{arts: []domain.Record{other, own, item("comment", "reply", "", "b"), item("turn", "orphan", "", "")}}
	in := PaneInput{
		Pane: domain.Record{Kind: "pane", ID: "a"}, TaskID: "task-1", UnreadBadge: true,
		Turns:     []domain.Record{own, other},
		Questions: []domain.Record{shared, item("question", "ask", "b", "")},
		ExtraByTask: map[string]map[string][]domain.Record{"page": {"task-1": {
			item("page", "foreign", "b", ""), item("page", "unowned", "", ""), item("page", "local", "a", ""),
		}}},
	}
	badges := BuildBadges(snap, in)
	if len(badges) == 0 || badges[0].Kind() != UnreadBadgeKind {
		t.Fatalf("missing unread badge: %v", badges)
	}
	var got []string
	for _, rec := range badges[0].Records() {
		got = append(got, rec.ID)
	}
	if !slices.Equal(got, []string{"mine", "shared", "local"}) {
		t.Fatalf("unread records on pane A: %v", got)
	}
}
