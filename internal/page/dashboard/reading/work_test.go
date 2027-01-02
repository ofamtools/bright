package reading

import (
	"iter"
	"slices"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/bypane/sections"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
	"ofam.dev/mabuchii/internal/page/panenav"
	"ofam.dev/mabuchii/internal/render"
)

type paneSnapshot struct {
	page.Snapshot
	flags    map[string]bool
	settings map[string]string
}

func (paneSnapshot) PaneAlive(string) bool                      { return true }
func (paneSnapshot) TaskTitle(string) string                    { return "" }
func (paneSnapshot) Starred(domain.Record) bool                 { return false }
func (paneSnapshot) ProjectMark(domain.Record) page.ProjectMark { return page.ProjectMark{} }
func (paneSnapshot) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return nil, render.DotRenderOptions{}
}
func (s paneSnapshot) Flag(name string, fallback bool) bool {
	if v, ok := s.flags[name]; ok {
		return v
	}
	return fallback
}
func (s paneSnapshot) Record(ref domain.Ref) (domain.Record, bool) {
	if ref.Kind == "setting" {
		if v, ok := s.settings[ref.ID]; ok {
			return domain.Record{Kind: "setting", ID: ref.ID, Props: map[string]any{"value": v}}, true
		}
	}
	return domain.Record{}, false
}

func TestPanesSortByLastPromptOrCreation(t *testing.T) {
	x := reader{
		snap: paneSnapshot{},
		live: []domain.Record{
			{Kind: "pane", ID: "newer", CreatedAt: time.Unix(2, 0)},
			{Kind: "pane", ID: "unprompted", CreatedAt: time.Unix(4, 0)},
			{Kind: "pane", ID: "older", CreatedAt: time.Unix(1, 0)},
			{Kind: "pane", ID: "running-old", Props: map[string]any{"status": "running"}, CreatedAt: time.Unix(1, 0)},
		},
		turns: []domain.Record{
			{Kind: "turn", Props: map[string]any{"paneId": "newer"}, CreatedAt: time.Unix(3, 0)},
			{Kind: "turn", Props: map[string]any{"paneId": "older"}, CreatedAt: time.Unix(5, 0)},
			{Kind: "turn", Props: map[string]any{"paneId": "running-old"}, CreatedAt: time.Unix(1, 0)},
		},
	}
	var got []string
	for _, row := range x.section(x.panes(), board.Query{Sizes: board.Sizes{List: len(x.live)}}).Rows {
		got = append(got, row.Pane)
	}
	if want := []string{"running-old", "older", "unprompted", "newer"}; !slices.Equal(got, want) {
		t.Fatalf("panes = %v, want %v", got, want)
	}
}

func TestWorkingPaneUnreadTurnsAgreeAcrossSurfaces(t *testing.T) {
	turn := func(id, pane, status string) domain.Record {
		return domain.Record{Kind: "turn", ID: id, Props: map[string]any{"paneId": pane, "taskId": "shared", "unread": true, "status": status}}
	}
	pane := domain.Record{Kind: "pane", ID: "a", Props: map[string]any{"runStatus": "running", "taskId": "shared"}}
	s := listSnapshot{records: []domain.Record{
		turn("done", "a", "done"), turn("answer", "a", "answered"), turn("other", "b", "done"),
		turn("busy", "a", "running"), turn("empty", "a", "failed"),
		{Kind: "turn", ID: "old", Props: map[string]any{"paneId": "a", "unread": true, "status": "done", "archived": true}},
		{Kind: "turn", ID: "shell", Props: map[string]any{"paneId": "a", "unread": true, "status": "done", "harness": "shell"}},
	}}
	x := reader{snap: s, live: []domain.Record{pane}, paneNews: map[string][]string{}, taskNews: map[string]int{}}
	x.readTurns()
	rows := x.section(x.panes(), board.Query{Sizes: board.Sizes{List: 1}}).Rows
	if len(rows) != 1 || !slices.Equal(rows[0].News, []string{"done", "answer"}) {
		t.Fatalf("dashboard news: %+v", rows)
	}
	if n := panenav.UnreadFinishedPanes(s)[pane.ID]; n != len(rows[0].News) {
		t.Errorf("rail count %d, dashboard %v", n, rows[0].News)
	}
	badges := sections.BuildBadges(s, sections.PaneInput{Pane: pane, Turns: s.records, UnreadBadge: true})
	if len(badges) != 1 || badges[0].Label() != "2 unread" {
		t.Fatalf("By Pane badges %+v", badges)
	}
}

func TestPanesPopulateStatusBadgesAndKeepGutter(t *testing.T) {
	x := reader{
		snap: paneSnapshot{},
		live: []domain.Record{
			{Kind: "pane", ID: "p-run", Props: map[string]any{"title": "Runner", "runStatus": "running"}},
			{Kind: "pane", ID: "p-need", Props: map[string]any{"title": "Asker", "runStatus": "needs_input"}},
			{Kind: "pane", ID: "p-blk", Props: map[string]any{"title": "Blocked", "runStatus": "blocked"}},
			{Kind: "pane", ID: "p-idle", Props: map[string]any{"title": "Shell", "runStatus": "idle"}},
			{Kind: "pane", ID: "p-done", Props: map[string]any{"title": "Done", "runStatus": "done"}},
		},
	}
	rows := x.section(x.panes(), board.Query{Sizes: board.Sizes{List: 10}}).Rows
	got := map[string]board.Row{}
	for _, row := range rows {
		got[row.Pane] = row
	}
	want := map[string]string{
		"p-run":  "working",
		"p-need": "needs you",
		"p-blk":  "blocked",
		"p-idle": "idle",
		"p-done": "done",
	}
	for id, wantText := range want {
		row := got[id]
		if row.StatusBadge.Text != wantText {
			t.Errorf("%s: StatusBadge.Text = %q, want %q", id, row.StatusBadge.Text, wantText)
		}
		if row.StatusBadge.Tone == "" || row.StatusBadge.Tone == "focus" {
			t.Errorf("%s: invalid StatusBadge.Tone = %q", id, row.StatusBadge.Tone)
		}
		if row.Glyph == "" {
			t.Errorf("%s: gutter Glyph was cleared", id)
		}
	}
}

func TestDashboardSectionOrderSwapsPanesAndChecklistsByDefault(t *testing.T) {
	s := listSnapshot{paneSnapshot: paneSnapshot{}}
	b := Read(fullOrderSnap{s: s}, board.Query{Checklists: true, Sizes: board.Sizes{List: 6}})
	var ids []string
	for _, sec := range b.Sections {
		ids = append(ids, sec.ID)
	}
	want := []string{board.Unread, board.Agents, board.Questions, board.Panes, board.Flows, board.Tasks, board.Links, board.Helpers, board.Prompts}
	if !slices.Equal(ids, want) {
		t.Fatalf("default section order = %v, want %v", ids, want)
	}

	sCustom := listSnapshot{paneSnapshot: paneSnapshot{settings: map[string]string{
		domain.DashboardSectionOrderSetting: "tasks, unknown, panes, tasks",
	}}}
	b2 := Read(fullOrderSnap{s: sCustom}, board.Query{Checklists: true, Sizes: board.Sizes{List: 6}})
	var ids2 []string
	for _, sec := range b2.Sections {
		ids2 = append(ids2, sec.ID)
	}
	want2 := []string{board.Tasks, board.Panes, board.Unread, board.Agents, board.Questions, board.Flows, board.Links, board.Helpers, board.Prompts}
	if !slices.Equal(ids2, want2) {
		t.Fatalf("custom section order = %v, want %v", ids2, want2)
	}
}

type fullOrderSnap struct {
	page.Snapshot
	s listSnapshot
}

func (f fullOrderSnap) Now() time.Time                              { return time.Unix(1000, 0) }
func (f fullOrderSnap) Search() string                              { return "" }
func (f fullOrderSnap) FilterMode(string) domain.FilterModeSpec     { return domain.FilterModeSpec{} }
func (f fullOrderSnap) Records(kind string) iter.Seq[domain.Record] { return f.s.Records(kind) }
func (f fullOrderSnap) LivePanes() iter.Seq[domain.Record]          { return func(func(domain.Record) bool) {} }
func (f fullOrderSnap) PaneAlive(string) bool                       { return false }
func (f fullOrderSnap) TaskTree() []domain.Record                   { return nil }
func (f fullOrderSnap) TaskTitle(string) string                     { return "" }
func (f fullOrderSnap) Starred(domain.Record) bool                  { return false }
func (f fullOrderSnap) ProjectMark(domain.Record) page.ProjectMark  { return page.ProjectMark{} }
func (f fullOrderSnap) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return nil, render.DotRenderOptions{}
}
func (f fullOrderSnap) Current(domain.Ref) (domain.Record, bool)    { return domain.Record{}, false }
func (f fullOrderSnap) Version() int64                              { return 0 }
func (f fullOrderSnap) Epoch() int64                                { return 0 }
func (f fullOrderSnap) Style(string) (string, string)               { return "o", "muted" }
func (f fullOrderSnap) Flag(name string, fallback bool) bool        { return f.s.Flag(name, fallback) }
func (f fullOrderSnap) Record(ref domain.Ref) (domain.Record, bool) { return f.s.Record(ref) }

func bodyTexts(lines []board.Line) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = l.Text
	}
	return out
}

func TestPanesInspectorShowsPrevTurnWhileWaiting(t *testing.T) {
	pane := domain.Record{Kind: "pane", ID: "p1", Props: map[string]any{"title": "Worker", "runStatus": "working"}}
	t1 := domain.Record{
		Kind: "turn", ID: "t1", CreatedAt: time.Unix(10, 0),
		Props: map[string]any{"paneId": "p1", "status": "done", "prompt": "old prompt", "response": "old answer"},
	}
	t2 := domain.Record{
		Kind: "turn", ID: "t2", CreatedAt: time.Unix(20, 0),
		Props: map[string]any{"paneId": "p1", "status": "done", "prompt": "prev prompt", "response": "prev answer"},
	}
	t3Waiting := domain.Record{
		Kind: "turn", ID: "t3", CreatedAt: time.Unix(30, 0),
		Props: map[string]any{"paneId": "p1", "status": "working", "prompt": "waiting prompt", "response": ""},
	}
	tArchived := domain.Record{
		Kind: "turn", ID: "t4", CreatedAt: time.Unix(40, 0),
		Props: map[string]any{"paneId": "p1", "status": "done", "archived": true, "prompt": "archived prompt", "response": "archived answer"},
	}

	t.Run("waiting newest turn shows waiting prompt and previous answered turn", func(t *testing.T) {
		s := listSnapshot{records: []domain.Record{t3Waiting, t1, t2, tArchived}}
		x := reader{snap: s, live: []domain.Record{pane}, paneNews: map[string][]string{}, taskNews: map[string]int{}}
		x.readTurns()
		rows := x.section(x.panes(), board.Query{Sizes: board.Sizes{List: 4}}).Rows
		if len(rows) != 1 {
			t.Fatalf("got %d rows, want 1", len(rows))
		}
		got := bodyTexts(rows[0].Body)
		want := []string{
			"Last prompt", "waiting prompt", "Waiting for response…",
			"Previous prompt", "prev prompt", "Previous answer", "prev answer",
		}
		if !slices.Equal(got, want) {
			t.Fatalf("panes body = %q, want %q", got, want)
		}
	})

	t.Run("answered newest turn shows only Last prompt and Last answer", func(t *testing.T) {
		t3Answered := domain.Record{
			Kind: "turn", ID: "t3", CreatedAt: time.Unix(30, 0),
			Props: map[string]any{"paneId": "p1", "status": "done", "prompt": "latest prompt", "response": "latest answer"},
		}
		s := listSnapshot{records: []domain.Record{t1, t2, t3Answered}}
		x := reader{snap: s, live: []domain.Record{pane}, paneNews: map[string][]string{}, taskNews: map[string]int{}}
		x.readTurns()
		rows := x.section(x.panes(), board.Query{Sizes: board.Sizes{List: 4}}).Rows
		if len(rows) != 1 {
			t.Fatalf("got %d rows, want 1", len(rows))
		}
		got := bodyTexts(rows[0].Body)
		want := []string{"Last prompt", "latest prompt", "Last answer", "latest answer"}
		if !slices.Equal(got, want) {
			t.Fatalf("panes body = %q, want %q", got, want)
		}
	})

	t.Run("opt-out setting omits previous turn while waiting", func(t *testing.T) {
		s := listSnapshot{
			paneSnapshot: paneSnapshot{flags: map[string]bool{domain.DashboardInspectorPrevTurnWhileWaitingSetting: false}},
			records:      []domain.Record{t1, t2, t3Waiting},
		}
		x := reader{snap: s, live: []domain.Record{pane}, paneNews: map[string][]string{}, taskNews: map[string]int{}}
		x.readTurns()
		rows := x.section(x.panes(), board.Query{Sizes: board.Sizes{List: 4}}).Rows
		if len(rows) != 1 {
			t.Fatalf("got %d rows, want 1", len(rows))
		}
		got := bodyTexts(rows[0].Body)
		want := []string{"Last prompt", "waiting prompt", "Waiting for response…"}
		if !slices.Equal(got, want) {
			t.Fatalf("panes body = %q, want %q", got, want)
		}
	})
}

func TestAgentRowInspectorShowsPrevTurnWhileWaiting(t *testing.T) {
	pane := domain.Record{Kind: "pane", ID: "p1", Props: map[string]any{"title": "Worker", "runStatus": "working"}}
	t1 := domain.Record{
		Kind: "turn", ID: "t1", CreatedAt: time.Unix(10, 0),
		Props: map[string]any{"paneId": "p1", "status": "done", "prompt": "prev prompt", "response": "prev answer"},
	}
	t2Waiting := domain.Record{
		Kind: "turn", ID: "t2", CreatedAt: time.Unix(20, 0),
		Props: map[string]any{"paneId": "p1", "status": "working", "prompt": "waiting prompt", "response": ""},
	}

	t.Run("waiting newest turn shows waiting prompt and previous answered turn", func(t *testing.T) {
		s := listSnapshot{records: []domain.Record{t1, t2Waiting}}
		x := reader{
			snap:     s,
			paneByID: map[string]domain.Record{pane.ID: pane},
			paneNews: map[string][]string{},
			taskNews: map[string]int{},
		}
		x.readTurns()
		rows := x.section(x.agents(), board.Query{Sizes: board.Sizes{List: 4}}).Rows
		if len(rows) != 1 {
			t.Fatalf("got %d rows, want 1", len(rows))
		}
		got := bodyTexts(rows[0].Body)
		want := []string{
			"Prompt", "waiting prompt", "Waiting for response…",
			"Previous prompt", "prev prompt", "Previous answer", "prev answer",
		}
		if !slices.Equal(got, want) {
			t.Fatalf("agentRow body = %q, want %q", got, want)
		}
	})

	t.Run("answered newest turn shows only Prompt and Answer", func(t *testing.T) {
		t2Answered := domain.Record{
			Kind: "turn", ID: "t2", CreatedAt: time.Unix(20, 0),
			Props: map[string]any{"paneId": "p1", "status": "done", "prompt": "latest prompt", "response": "latest answer"},
		}
		s := listSnapshot{records: []domain.Record{t1, t2Answered}}
		x := reader{
			snap:     s,
			paneByID: map[string]domain.Record{pane.ID: pane},
			paneNews: map[string][]string{},
			taskNews: map[string]int{},
		}
		x.readTurns()
		rows := x.section(x.agents(), board.Query{Sizes: board.Sizes{List: 4}}).Rows
		if len(rows) != 1 {
			t.Fatalf("got %d rows, want 1", len(rows))
		}
		got := bodyTexts(rows[0].Body)
		want := []string{"Prompt", "latest prompt", "Answer", "latest answer"}
		if !slices.Equal(got, want) {
			t.Fatalf("agentRow body = %q, want %q", got, want)
		}
	})

	t.Run("opt-out setting omits previous turn while waiting", func(t *testing.T) {
		s := listSnapshot{
			paneSnapshot: paneSnapshot{flags: map[string]bool{domain.DashboardInspectorPrevTurnWhileWaitingSetting: false}},
			records:      []domain.Record{t1, t2Waiting},
		}
		x := reader{
			snap:     s,
			paneByID: map[string]domain.Record{pane.ID: pane},
			paneNews: map[string][]string{},
			taskNews: map[string]int{},
		}
		x.readTurns()
		rows := x.section(x.agents(), board.Query{Sizes: board.Sizes{List: 4}}).Rows
		if len(rows) != 1 {
			t.Fatalf("got %d rows, want 1", len(rows))
		}
		got := bodyTexts(rows[0].Body)
		want := []string{"Prompt", "waiting prompt", "Waiting for response…"}
		if !slices.Equal(got, want) {
			t.Fatalf("agentRow body = %q, want %q", got, want)
		}
	})
}

type subagentPaneSnapshot struct {
	paneSnapshot
	subs []domain.Subagent
}

func (s subagentPaneSnapshot) ActiveSubagents() []domain.Subagent { return s.subs }
func (s subagentPaneSnapshot) SubagentVersion() uint64            { return 1 }

func TestPaneWithRunningSubagentDoesNotShowNeedsYou(t *testing.T) {
	pane := domain.Record{Kind: "pane", ID: "p-orch", Props: map[string]any{"title": "Orch", "runStatus": "needs_input"}}
	snap := subagentPaneSnapshot{
		subs: []domain.Subagent{{ID: "sub-1", PaneID: "p-orch", Name: "Worker", State: domain.SubagentRunning}},
	}
	x := reader{
		snap:     snap,
		live:     []domain.Record{pane},
		paneByID: map[string]domain.Record{pane.ID: pane},
		paneNews: map[string][]string{},
	}
	needs := x.section(x.panes(), board.Query{Filters: map[string]string{board.Panes: board.NeedsYou}, Sizes: board.Sizes{List: 4}})
	if len(needs.Rows) != 0 {
		t.Fatalf("pane with active running subagent should not appear in NeedsYou, got %+v", needs.Rows)
	}
	running := x.section(x.panes(), board.Query{Filters: map[string]string{board.Panes: board.Running}, Sizes: board.Sizes{List: 4}})
	if len(running.Rows) != 1 || running.Rows[0].Status != "running" {
		t.Fatalf("pane with active running subagent should appear in Running, got %+v", running.Rows)
	}
}
