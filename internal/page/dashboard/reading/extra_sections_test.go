package reading

import (
	"iter"
	"slices"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
	"ofam.dev/mabuchii/internal/render"
)

type extraSectionsSnap struct {
	page.Snapshot
	records   []domain.Record
	relations []domain.Relation
	settings  map[string]string
	flags     map[string]bool
	panes     map[string]string
}

func (s extraSectionsSnap) Now() time.Time                          { return time.Unix(1000, 0) }
func (s extraSectionsSnap) Search() string                          { return "" }
func (s extraSectionsSnap) FilterMode(string) domain.FilterModeSpec { return domain.FilterModeSpec{} }
func (s extraSectionsSnap) Records(kind string) iter.Seq[domain.Record] {
	return func(yield func(domain.Record) bool) {
		for _, rec := range s.records {
			if rec.Kind == kind && !yield(rec) {
				return
			}
		}
	}
}
func (s extraSectionsSnap) LivePanes() iter.Seq[domain.Record] {
	return func(func(domain.Record) bool) {}
}
func (s extraSectionsSnap) PaneAlive(string) bool                      { return true }
func (s extraSectionsSnap) PaneTitle(id string) string                 { return s.panes[id] }
func (s extraSectionsSnap) TaskTree() []domain.Record                  { return nil }
func (s extraSectionsSnap) TaskTitle(string) string                    { return "" }
func (s extraSectionsSnap) Starred(domain.Record) bool                 { return false }
func (s extraSectionsSnap) ProjectMark(domain.Record) page.ProjectMark { return page.ProjectMark{} }
func (s extraSectionsSnap) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return nil, render.DotRenderOptions{}
}
func (s extraSectionsSnap) Current(domain.Ref) (domain.Record, bool) { return domain.Record{}, false }
func (s extraSectionsSnap) Version() int64                           { return 0 }
func (s extraSectionsSnap) Epoch() int64                             { return 0 }
func (s extraSectionsSnap) Style(kind string) (string, string) {
	switch kind {
	case "page":
		return "▤", "violet"
	case "topic":
		return "◈", "emerald"
	default:
		return "o", "muted"
	}
}
func (s extraSectionsSnap) Flag(name string, fallback bool) bool {
	if v, ok := s.flags[name]; ok {
		return v
	}
	return fallback
}
func (s extraSectionsSnap) Record(ref domain.Ref) (domain.Record, bool) {
	if ref.Kind == "setting" {
		if v, ok := s.settings[ref.ID]; ok {
			return domain.Record{Kind: "setting", ID: ref.ID, Props: map[string]any{"value": v}}, true
		}
	}
	for _, rec := range s.records {
		if rec.Ref() == ref {
			return rec, true
		}
	}
	return domain.Record{}, false
}
func (s extraSectionsSnap) Relations(edge string) []domain.Relation {
	if edge == "" {
		return s.relations
	}
	var out []domain.Relation
	for _, rel := range s.relations {
		if rel.Edge == edge {
			out = append(out, rel)
		}
	}
	return out
}

func TestTurnsSectionBuildsShortPromptAgentNameAndStatusBadge(t *testing.T) {
	snap := extraSectionsSnap{
		records: []domain.Record{
			{Kind: "pane", ID: "p1", Props: map[string]any{"title": "Builder"}},
			{
				Kind: "turn", ID: "t-old", CreatedAt: time.Unix(100, 0),
				Props: map[string]any{
					"paneId": "p1", "harness": "claude", "status": "answered", "unread": true,
					"prompt": "==CONTINUED==\nFix checklist spacing\nsecond line detail", "response": "Fixed spacing cleanly.",
					"turnPhase": domain.TurnPhaseEnd,
				},
			},
			{
				Kind: "turn", ID: "t-new", CreatedAt: time.Unix(200, 0),
				Props: map[string]any{
					"paneId": "p1", "harness": "codex", "status": "working",
					"prompt": "Implement dashboard sections",
				},
			},
			{
				Kind: "turn", ID: "t-archived", CreatedAt: time.Unix(300, 0),
				Props: map[string]any{"paneId": "p1", "status": "done", "archived": true, "prompt": "Old archived"},
			},
			{
				Kind: "turn", ID: "t-shell", CreatedAt: time.Unix(350, 0),
				Props: map[string]any{"paneId": "p1", "status": "done", "harness": "shell", "prompt": "ls -la"},
			},
		},
	}

	b := Read(snap, board.Query{
		VisibleSections: board.Turns,
		Sizes:           board.Sizes{List: 10},
	})
	if len(b.Sections) != 1 || b.Sections[0].ID != board.Turns {
		t.Fatalf("sections = %+v, want single Turns section", b.Sections)
	}
	sec := b.Sections[0]
	if sec.Title != "Turns" || sec.Tone != "cyan" || sec.NewKind != "turn" {
		t.Fatalf("Turns header = %q/%q/%q", sec.Title, sec.Tone, sec.NewKind)
	}
	if len(sec.Rows) != 2 {
		t.Fatalf("got %d rows, want 2 (archived & shell excluded)", len(sec.Rows))
	}
	// Newest first.
	if sec.Rows[0].Record.ID != "t-new" || sec.Rows[1].Record.ID != "t-old" {
		t.Fatalf("order = [%s, %s], want [t-new, t-old]", sec.Rows[0].Record.ID, sec.Rows[1].Record.ID)
	}
	// Stripped single-line prompt title, agent name pill, status badge, unread indicator, turnPhase pill.
	oldRow := sec.Rows[1]
	if oldRow.Title != "Fix checklist spacing" {
		t.Errorf("stripped title = %q, want %q", oldRow.Title, "Fix checklist spacing")
	}
	if oldRow.StatusBadge.Text != "answered" || oldRow.StatusBadge.Tone == "focus" || oldRow.StatusBadge.Tone == "" {
		t.Errorf("oldRow StatusBadge = %+v", oldRow.StatusBadge)
	}
	if !oldRow.Unread {
		t.Errorf("oldRow expected unread=true")
	}
	var pillTexts []string
	for _, p := range oldRow.Pills {
		pillTexts = append(pillTexts, p.Text)
	}
	if !slices.Equal(pillTexts, []string{"Builder", "claude", "end"}) {
		t.Errorf("oldRow pills = %v, want [Builder claude end]", pillTexts)
	}
	if newRow := sec.Rows[0]; newRow.StatusBadge.Text != "working" || newRow.StatusBadge.Tone != "running" {
		t.Errorf("newRow StatusBadge = %+v, want working/running", newRow.StatusBadge)
	}

	// Verify filter chip counts: All=2, Unread=1, Working=1, Answered=1.
	counts := map[string]int{}
	for _, f := range sec.Filters {
		counts[f.ID] = f.Count
	}
	if counts[board.All] != 2 || counts[board.Unread] != 1 || counts[board.Working] != 1 || counts[board.Answered] != 1 {
		t.Errorf("Turns filter counts = %v", counts)
	}
}

func TestNewFromAgentsSectionMatchesAgentPagesAndOriginChips(t *testing.T) {
	now := time.Unix(1000, 0)
	snap := extraSectionsSnap{
		records: []domain.Record{
			{
				Kind: "page", ID: "pg-req", UpdatedAt: now.Add(-10 * time.Minute),
				Props: map[string]any{
					"title": "Architecture Plan", "origin": "requested", "unread": true,
					"news": domain.PageNew, "newsAt": now.Add(-5 * time.Minute).Format(time.RFC3339Nano),
					"summary": "Proposed structure", "body": "# Details",
				},
			},
			{
				Kind: "page", ID: "pg-auto", UpdatedAt: now.Add(-2 * time.Minute),
				Props: map[string]any{
					"title": "Release Report", "origin": "auto", "unread": false,
					"newsAt": now.Add(-2 * time.Minute).Format(time.RFC3339Nano),
					"body":   "Auto release summary",
				},
			},
			{
				Kind: "page", ID: "pg-owner", UpdatedAt: now,
				Props: map[string]any{"title": "Manual Scratchpad"},
			},
			{
				Kind: "page", ID: "pg-archived", UpdatedAt: now,
				Props: map[string]any{"title": "Old", "archived": true, "origin": "auto", "newsAt": now.Format(time.RFC3339Nano)},
			},
		},
	}

	b := Read(snap, board.Query{VisibleSections: board.NewFromAgents, Sizes: board.Sizes{List: 10}})
	if len(b.Sections) != 1 || b.Sections[0].ID != board.NewFromAgents {
		t.Fatalf("sections = %+v", b.Sections)
	}
	sec := b.Sections[0]
	if sec.Title != "New from agents" || sec.Tone != "violet" || sec.NewKind != "page" {
		t.Fatalf("header = %q/%q/%q", sec.Title, sec.Tone, sec.NewKind)
	}
	if len(sec.Rows) != 2 {
		t.Fatalf("got %d rows, want 2 (owner & archived excluded)", len(sec.Rows))
	}
	// Unread first, then read.
	if sec.Rows[0].Record.ID != "pg-req" || sec.Rows[1].Record.ID != "pg-auto" {
		t.Fatalf("order = [%s, %s], want [pg-req, pg-auto]", sec.Rows[0].Record.ID, sec.Rows[1].Record.ID)
	}
	counts := map[string]int{}
	for _, f := range sec.Filters {
		counts[f.ID] = f.Count
	}
	if counts[board.All] != 2 || counts[board.Unread] != 1 || counts[board.Requested] != 1 || counts[board.Auto] != 1 {
		t.Errorf("New from agents filter counts = %v", counts)
	}
	if len(sec.Rows[0].Pills) < 2 || sec.Rows[0].Pills[0].Text != "requested" || sec.Rows[0].Pills[1].Text != "new" {
		t.Errorf("pg-req pills = %+v", sec.Rows[0].Pills)
	}
	if len(sec.Rows[1].Pills) != 1 || sec.Rows[1].Pills[0].Text != "auto" {
		t.Errorf("pg-auto pills = %+v", sec.Rows[1].Pills)
	}
}

func TestTopicsSectionCountsLinkedItemsAndSorts(t *testing.T) {
	now := time.Unix(1000, 0)
	snap := extraSectionsSnap{
		records: []domain.Record{
			{
				Kind: "topic", ID: "top-active", UpdatedAt: now.Add(-30 * time.Minute),
				Props: map[string]any{"title": "Dashboard", "description": "Dashboard cards and layout"},
			},
			{
				Kind: "topic", ID: "top-pinned", UpdatedAt: now.Add(-2 * time.Hour),
				Props: map[string]any{"title": "Releases", "pinned": true, "summary": "Release pipeline"},
			},
			{
				Kind: "topic", ID: "top-archived", UpdatedAt: now,
				Props: map[string]any{"title": "Old", "archived": true},
			},
			{
				Kind: "turn", ID: "t1", CreatedAt: now.Add(-1 * time.Minute),
				Props: map[string]any{"status": "done", "unread": true, "prompt": "Check dash"},
			},
			{
				Kind: "turn", ID: "t2", CreatedAt: now.Add(-5 * time.Minute),
				Props: map[string]any{"status": "done", "prompt": "Check dash again"},
			},
		},
		relations: []domain.Relation{
			{From: domain.Ref{Kind: "turn", ID: "t1"}, Edge: domain.TopicEdge, To: domain.Ref{Kind: "topic", ID: "top-active"}},
			{From: domain.Ref{Kind: "turn", ID: "t2"}, Edge: domain.TopicEdge, To: domain.Ref{Kind: "topic", ID: "top-active"}},
			{From: domain.Ref{Kind: "task", ID: "task-1"}, Edge: "about", To: domain.Ref{Kind: "topic", ID: "top-active"}},
		},
	}

	b := Read(snap, board.Query{VisibleSections: board.Topics, Sizes: board.Sizes{List: 10}})
	if len(b.Sections) != 1 || b.Sections[0].ID != board.Topics {
		t.Fatalf("sections = %+v", b.Sections)
	}
	sec := b.Sections[0]
	if sec.Title != "Topics" || sec.Tone != "emerald" || sec.NewKind != "topic" {
		t.Fatalf("header = %q/%q/%q", sec.Title, sec.Tone, sec.NewKind)
	}
	if len(sec.Rows) != 2 {
		t.Fatalf("got %d rows, want 2", len(sec.Rows))
	}
	// Pinned first, then active.
	if sec.Rows[0].Record.ID != "top-pinned" || sec.Rows[1].Record.ID != "top-active" {
		t.Fatalf("order = [%s, %s], want [top-pinned, top-active]", sec.Rows[0].Record.ID, sec.Rows[1].Record.ID)
	}
	activeRow := sec.Rows[1]
	if !activeRow.Unread {
		t.Errorf("top-active should be unread via linked unread turn t1")
	}
	if len(activeRow.Pills) < 1 || activeRow.Pills[0].Text != "3 items" {
		t.Errorf("top-active pills = %+v, want leading '3 items'", activeRow.Pills)
	}
	counts := map[string]int{}
	for _, f := range sec.Filters {
		counts[f.ID] = f.Count
	}
	if counts[board.All] != 2 || counts[board.Unread] != 1 || counts[board.Pinned] != 1 {
		t.Errorf("Topics filter counts = %v", counts)
	}
}

func TestReadHonorsDashboardVisibleSectionsSetting(t *testing.T) {
	snap := extraSectionsSnap{
		settings: map[string]string{
			domain.DashboardVisibleSectionsSetting: "agents,questions,panes,tasks,turns,new_from_agents,topics",
		},
	}
	b := Read(snap, board.Query{Checklists: true, Sizes: board.Sizes{List: 6}})
	var ids []string
	for _, sec := range b.Sections {
		ids = append(ids, sec.ID)
	}
	want := []string{board.Agents, board.Questions, board.Panes, board.Tasks, board.Turns, board.NewFromAgents, board.Topics}
	if !slices.Equal(ids, want) {
		t.Fatalf("visible sections = %v, want %v", ids, want)
	}
}
