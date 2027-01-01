package scoreboard

import (
	"iter"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
)

type fakeSnap struct {
	page.Snapshot
	records  []domain.Record
	flags    map[string]bool
	settings map[string]string
	alive    map[string]bool
	linked   map[domain.Ref][]string
	runs     map[string]page.RunInfo
	steps    map[string][]page.Step
	subs     []domain.Subagent
	subVer   uint64
}

func (s fakeSnap) Records(kind string) iter.Seq[domain.Record] {
	return func(yield func(domain.Record) bool) {
		for _, rec := range s.records {
			if rec.Kind == kind && !yield(rec) {
				return
			}
		}
	}
}

func (s fakeSnap) Record(ref domain.Ref) (domain.Record, bool) {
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

func (s fakeSnap) Flag(id string, fallback bool) bool {
	if v, ok := s.flags[id]; ok {
		return v
	}
	return fallback
}

func (s fakeSnap) PaneAlive(id string) bool {
	if len(s.alive) == 0 {
		return true
	}
	return s.alive[id]
}

func (s fakeSnap) LinkedTasks(ref domain.Ref) []string { return s.linked[ref] }
func (s fakeSnap) TaskTitle(id string) string          { return id }
func (s fakeSnap) Run(rec domain.Record) page.RunInfo  { return s.runs[rec.ID] }
func (s fakeSnap) Steps(rec domain.Record) []page.Step { return s.steps[rec.ID] }
func (s fakeSnap) ActiveSubagents() []domain.Subagent  { return s.subs }
func (s fakeSnap) SubagentVersion() uint64             { return s.subVer }

func byLabel(gauges []board.Gauge) map[string]board.Gauge {
	out := make(map[string]board.Gauge, len(gauges))
	for _, g := range gauges {
		out[g.Label] = g
	}
	return out
}

func TestActiveScoreboardCountsAndDeduplication(t *testing.T) {
	now := time.Unix(1000, 0)
	livePanes := []domain.Record{
		{Kind: "pane", ID: "p-main", Props: map[string]any{"title": "Main", "runStatus": "working", "taskId": "t-pane-prop"}},
		{Kind: "pane", ID: "p-need", Props: map[string]any{"title": "Asker", "runStatus": "needs_input"}},
		{Kind: "pane", ID: "p-idle", Props: map[string]any{"title": "Shell", "runStatus": "idle"}},
		// Child pane owned by subagent sub-child: MUST be excluded from top-level activePanes & topLive!
		{Kind: "pane", ID: "p-child", Props: map[string]any{"title": "Worker Child", "runStatus": "running"}},
	}
	snap := fakeSnap{
		alive: map[string]bool{"p-main": true, "p-need": true, "p-idle": true, "p-child": true, "p-dead": false},
		linked: map[domain.Ref][]string{
			{Kind: "pane", ID: "p-need"}: {"t-pane-rel"},
		},
		subs: []domain.Subagent{
			{ID: "sub-hook", PaneID: "p-main", Name: "Research", State: domain.SubagentRunning},
			{ID: "sub-child", PaneID: "p-main", Name: "Builder", ChildPaneID: "p-child", State: ""},
			{ID: "sub-done", PaneID: "p-main", Name: "Finished", State: domain.SubagentDone},
			{ID: "sub-dead-child", PaneID: "p-main", Name: "Dead", ChildPaneID: "p-dead", State: domain.SubagentRunning},
		},
		records: []domain.Record{
			{Kind: "task", ID: "t-prog", Props: map[string]any{"title": "In progress", "status": "in_progress"}},
			{Kind: "task", ID: "t-pane-prop", Props: map[string]any{"title": "Pane task", "status": "todo"}},
			{Kind: "task", ID: "t-pane-rel", Props: map[string]any{"title": "Linked task", "status": "todo"}},
			{Kind: "task", ID: "t-lane", Props: map[string]any{"title": "Lane task", "status": "todo"}},
			{Kind: "task", ID: "t-idle", Props: map[string]any{"title": "Backlog", "status": "todo"}},
			{Kind: "task", ID: "t-done", Props: map[string]any{"title": "Shipped", "status": "done"}},
			{Kind: "agent_task", ID: "at-1", Props: map[string]any{"title": "Build UI", "agentStatus": "working"}},
			{Kind: "agent_task", ID: "at-done", Props: map[string]any{"title": "Old", "agentStatus": "done"}},
			{Kind: "lane", ID: "l-run", Props: map[string]any{"title": "Scoreboard", "laneStatus": "running", "task": "task:t-lane"}},
			{Kind: "lane", ID: "l-rev", Props: map[string]any{"title": "Review me", "laneStatus": "review"}},
			{Kind: "lane", ID: "l-done", Props: map[string]any{"title": "Done", "laneStatus": "merged"}},
			{Kind: "pipeline", ID: "pipe-rel", Props: map[string]any{"title": "Release Train"}},
			{Kind: "queue", ID: "q-rel", Props: map[string]any{"title": "Release Queue", "queueKind": "pipeline", "runPipelineId": "pipe-rel"}},
			{Kind: "run", ID: "run-rel-1", CreatedAt: now, Props: map[string]any{"pipelineId": "pipe-rel", "status": "running", "releaseId": "rel-1"}},
			// Already covered by run-rel-1 -> must NOT double count:
			{Kind: "release", ID: "rel-1", Props: map[string]any{"version": "v1.0.0", "state": domain.ReleaseAtWork, "runId": "run-rel-1"}},
			// Separate active release without run in ActiveFlows -> counted once:
			{Kind: "release", ID: "rel-2", Props: map[string]any{"version": "v1.1.0", "state": "needs_repair"}},
			// Completed release -> excluded:
			{Kind: "release", ID: "rel-old", Props: map[string]any{"version": "v0.9.0", "state": domain.ReleaseOut}},
			// Decisions across both decision and question kinds:
			{Kind: "decision", ID: "dec-1", Props: map[string]any{"title": "Pick layout", "status": "open"}},
			{Kind: "question", ID: "q-dec", Props: map[string]any{"title": "Approve PR?", "status": "open", "questionKind": "for_me", "seenAt": now.Format(time.RFC3339)}},
			{Kind: "question", ID: "q-mine", Props: map[string]any{"title": "How does X work?", "status": "open", "questionKind": "my_question"}},
		},
		runs: map[string]page.RunInfo{
			"run-rel-1": {Results: []page.StepResult{
				{Name: "Merge", Status: "passed"},
				{Name: "Build", Status: "running"},
			}},
		},
		steps: map[string][]page.Step{"pipe-rel": {{ID: "1"}, {ID: "2"}, {ID: "3"}, {ID: "4"}}},
	}

	activeFlows := []board.ActiveFlow{
		{Record: domain.Record{Kind: "run", ID: "run-pipe-1"}, Kind: "pipeline", Status: "running"},
		{Record: domain.Record{Kind: "run", ID: "run-pipe-2"}, Kind: "pipeline", Status: "paused"},
		{Record: domain.Record{Kind: "run", ID: "run-rel-1", Props: map[string]any{"releaseId": "rel-1"}}, Kind: "release", Status: "running"},
	}
	calls := []domain.AICall{
		{ID: 1, State: domain.AIRunning},
		{ID: 2, State: domain.AIDone},
	}

	gauges := Build(Input{
		Snap:          snap,
		LivePanes:     livePanes,
		ActiveFlows:   activeFlows,
		Calls:         calls,
		Unread:        UnreadCounts{Total: 3, Agents: 2, Pages: 1},
		UnreadVisible: true,
	})
	if len(gauges) != 8 {
		t.Fatalf("got %d gauges, want 8", len(gauges))
	}
	got := byLabel(gauges)

	// 1. panes + subs: p-main + p-need active (p-child deduplicated!), 2 active subagents (sub-hook + sub-child)
	if g := got["panes + subs"]; g.Figure != "2+2" || g.Detail != "1 need you · 3 live" || g.Tone != "gold" || g.Page != "by_pane" {
		t.Errorf("panes tile = %+v", g)
	}
	// 2. active tasks: t-prog, t-pane-prop, t-pane-rel, t-lane = 4 active, 5 open, 1 active agent_task
	if g := got["active tasks"]; g.Figure != "4" || g.Detail != "5 open · 1 agent" || g.Tone != "emerald" || g.Page != "tasks" {
		t.Errorf("tasks tile = %+v", g)
	}
	// 3. active lanes: 1 running, 1 review/blocked
	if g := got["active lanes"]; g.Figure != "1" || g.Detail != "1 review/blocked" || g.Tone != "pink" || g.Page != "lanes" {
		t.Errorf("lanes tile = %+v", g)
	}
	// 4. pipelines: 2 active standalone pipelines, 1 waiting/paused
	if g := got["pipelines"]; g.Figure != "2" || g.Detail != "1 waiting" || g.Tone != "amber" || g.Page != "pipelines" {
		t.Errorf("pipelines tile = %+v", g)
	}
	// 5. releases: run-rel-1 (deduped with rel-1) + rel-2 = 2, progress 25% · Build
	if g := got["releases"]; g.Figure != "2" || g.Share != 25 || g.Detail != "25% · Build" || g.Tone != "cyan" || g.Page != "releases" {
		t.Errorf("releases tile = %+v", g)
	}
	// 6. helpers: 1 running, 2 calls seen
	if g := got["helpers"]; g.Figure != "1" || g.Detail != "2 calls seen" || g.Tone != "violet" || g.Page != "helpers" {
		t.Errorf("helpers tile = %+v", g)
	}
	// 7. decisions: dec-1 (unseen) + q-dec (seen) = 2 total, 1 unseen
	if g := got["decisions"]; g.Figure != "2" || g.Detail != "1 new · waiting" || g.Tone != "gold" || g.Page != "questions" {
		t.Errorf("decisions tile = %+v", g)
	}
	// 8. unread: 3 total, jumps to local unread section when visible, Page="feed" fallback
	if g := got["unread"]; g.Figure != "3" || g.Detail != "2 agents · 1 page" || g.Tone != "gold" || g.Section != board.Unread || g.Filter != board.All || g.Page != "feed" {
		t.Errorf("unread tile = %+v", g)
	}
}

func TestScoreboardPageTargetFallbacksAndCustomTiles(t *testing.T) {
	snap := fakeSnap{
		flags: map[string]bool{
			domain.ByPanePageSetting:   false,
			domain.LanesOwnPageSetting: false,
			domain.ReleasesPageSetting: false,
			domain.HelpersPageSetting:  false,
		},
		settings: map[string]string{
			domain.DashboardScoreboardTilesSetting: "panes,lanes,releases,helpers,unread",
		},
	}
	gauges := Build(Input{Snap: snap, UnreadVisible: false})
	if len(gauges) != 5 {
		t.Fatalf("custom tiles len = %d, want 5", len(gauges))
	}
	wantPages := []string{"agents", "pipelines", "queues", "pipelines", "feed"}
	for i, want := range wantPages {
		if gauges[i].Page != want {
			t.Errorf("gauge[%d] (%s) Page = %q, want %q", i, gauges[i].Label, gauges[i].Page, want)
		}
	}
	if gauges[4].Section != "" {
		t.Errorf("unread tile when hidden should have empty Section, got %q", gauges[4].Section)
	}
}

func TestScoreboardLegacyOptOutMode(t *testing.T) {
	snap := fakeSnap{
		settings: map[string]string{domain.DashboardScoreboardModeSetting: domain.DashboardScoreboardLegacy},
	}
	gauges := Build(Input{
		Snap: snap,
		Legacy: LegacyCounts{
			PaneNeedsYou:  1,
			AgentRunning:  2,
			AgentUnread:   1,
			OpenTasks:     5,
			LivePaneCount: 3,
		},
	})
	if len(gauges) != 6 {
		t.Fatalf("legacy mode len = %d, want 6", len(gauges))
	}
	if gauges[0].Label != "need you" || gauges[0].Page != "" || gauges[0].Section != board.Agents {
		t.Errorf("legacy gauge[0] = %+v", gauges[0])
	}
}
