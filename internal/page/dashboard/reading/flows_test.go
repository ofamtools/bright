package reading

import (
	"iter"
	"slices"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
	"ofam.dev/mabuchii/internal/page/dashboard/scoreboard"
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

func TestGaugeNeedYouIncludesAgentTasksAndRespectsOptOut(t *testing.T) {
	makeLegacy := func(flags map[string]bool, recs []domain.Record, live []domain.Record, lists func(*reader) []list) []board.Gauge {
		snap := listSnapshot{
			paneSnapshot: paneSnapshot{
				flags:    flags,
				settings: map[string]string{domain.DashboardScoreboardModeSetting: domain.DashboardScoreboardLegacy},
			},
			records: recs,
		}
		x := &reader{
			snap:     snap,
			live:     live,
			paneByID: map[string]domain.Record{},
			paneNews: map[string][]string{},
			taskNews: map[string]int{},
		}
		return scoreboard.Build(scoreboard.Input{
			Snap:      snap,
			LivePanes: live,
			Legacy:    x.legacyCounts(lists(x)),
		})
	}
	decision := domain.Record{Kind: "decision", ID: "d1", Props: map[string]any{"title": "Pick one", "status": "open"}}
	taskNeed := domain.Record{Kind: "agent_task", ID: "at1", Props: map[string]any{"title": "Ask", "agentStatus": "needs_you"}}
	taskBlocked := domain.Record{Kind: "agent_task", ID: "at2", Props: map[string]any{"title": "Stuck", "agentStatus": "blocked"}}
	taskWork := domain.Record{Kind: "agent_task", ID: "at3", Props: map[string]any{"title": "Run", "agentStatus": "working"}}
	paneNeed := domain.Record{Kind: "pane", ID: "p1", Props: map[string]any{"title": "P1", "runStatus": "needs_input"}}
	paneRun := domain.Record{Kind: "pane", ID: "p2", Props: map[string]any{"title": "P2", "runStatus": "running"}}

	t.Run("includes agent tasks with waiting panes", func(t *testing.T) {
		g := makeLegacy(nil, []domain.Record{decision, taskNeed, taskBlocked, taskWork}, []domain.Record{paneNeed, paneRun}, func(x *reader) []list {
			return []list{x.agentTasks(), x.panes()}
		})[0]
		if g.Figure != "4" || g.Detail != "1 panes · 2 tasks · 1 decisions" || g.Tone != "gold" || g.Section != board.Panes || g.Filter != board.NeedsYou {
			t.Fatalf("gauge = %+v, want figure=4 detail='1 panes · 2 tasks · 1 decisions' tone=gold section=panes filter=needs_you", g)
		}
	})

	t.Run("targets Agent tasks card when only agent tasks wait", func(t *testing.T) {
		g := makeLegacy(nil, []domain.Record{taskNeed, taskBlocked}, []domain.Record{paneRun}, func(x *reader) []list {
			return []list{x.agentTasks(), x.panes()}
		})[0]
		if g.Figure != "2" || g.Detail != "0 panes · 2 tasks · 0 decisions" || g.Tone != "gold" || g.Section != board.Agents || g.Filter != board.NeedsYou {
			t.Fatalf("gauge = %+v, want figure=2 detail='0 panes · 2 tasks · 0 decisions' tone=gold section=agents filter=needs_you", g)
		}
	})

	t.Run("opt-out excludes agent tasks and preserves prior subtitle and target", func(t *testing.T) {
		g := makeLegacy(map[string]bool{domain.DashboardNeedsYouIncludeAgentTasksSetting: false}, []domain.Record{decision, taskNeed, taskBlocked}, []domain.Record{paneRun}, func(x *reader) []list {
			return []list{x.agentTasks(), x.panes()}
		})[0]
		if g.Figure != "1" || g.Detail != "0 agents · 1 decisions" || g.Tone != "gold" || g.Section != board.Panes || g.Filter != board.NeedsYou {
			t.Fatalf("opt-out gauge = %+v, want figure=1 detail='0 agents · 1 decisions' tone=gold section=panes filter=needs_you", g)
		}
	})

	t.Run("turns source preserves prior calculation and target", func(t *testing.T) {
		g := makeLegacy(nil, []domain.Record{decision, taskNeed}, []domain.Record{paneNeed}, func(x *reader) []list {
			return []list{x.agents(), x.panes()}
		})[0]
		if g.Figure != "2" || g.Detail != "1 agents · 1 decisions" || g.Tone != "gold" || g.Section != board.Agents || g.Filter != board.NeedsYou {
			t.Fatalf("turns gauge = %+v, want figure=2 detail='1 agents · 1 decisions' tone=gold section=agents filter=needs_you", g)
		}
	})
}
