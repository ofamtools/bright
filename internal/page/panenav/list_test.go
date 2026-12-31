package panenav

import (
	"iter"
	"slices"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

func TestFacetsOfAPaneAreDecidedByItsRecord(t *testing.T) {
	it := Item{
		PaneID: "p1", Title: "Fix the running shoes page", Project: "Mabuchii", Need: "2 msg",
		Record: domain.Record{ID: "p1", Kind: "pane", Props: map[string]any{
			"title": "Fix the running shoes page", "runStatus": "closed", "harness": "claude", "tags": []any{"old"},
		}},
	}
	for query, want := range map[string]bool{
		"!status:closed": false, "!#old": false, "!closed": false, "status:running": false,
		"status:closed": true, "#old": true, "!status:running": true,
		"project:mabuchii": true, "!project:mabuchii": false, "need:msg": true, "harness:claude shoes": true,
	} {
		matcher := domain.CompileFilterMode(domain.ResolveFilterMode(nil, "facet"), query)
		if got := matchesSearch(it, matcher); got != want {
			t.Errorf("%q matches: %v, want %v", query, got, want)
		}
	}
	if _, added := it.Record.Props["projectTitle"]; added {
		t.Error("the search wrote into the record of the pane")
	}
}

func TestIsFinishedUnreadTurn(t *testing.T) {
	cases := []struct {
		name  string
		props map[string]any
		want  bool
	}{
		{"read", map[string]any{"unread": false, "status": "done", "harness": "claude"}, false},
		{"shell", map[string]any{"unread": true, "status": "done", "harness": "shell"}, false},
		{"working", map[string]any{"unread": true, "status": "working", "harness": "claude"}, false},
		{"running", map[string]any{"unread": true, "status": "running", "harness": "claude"}, false},
		{"done", map[string]any{"unread": true, "status": "done", "harness": "claude"}, true},
		{"answered", map[string]any{"unread": true, "status": "answered", "harness": "claude"}, true},
		{"empty_failed", map[string]any{"unread": true, "status": "failed", "harness": "claude", "response": "   "}, false},
		{"response_text", map[string]any{"unread": true, "status": "", "harness": "claude", "response": "hello"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := domain.Record{ID: "tr-1", Kind: "turn", Props: tc.props}
			if got := IsFinishedUnreadTurn(rec); got != tc.want {
				t.Fatalf("IsFinishedUnreadTurn(%+v) = %v, want %v", tc.props, got, tc.want)
			}
		})
	}
}

type stableSortSnap struct {
	page.Snapshot
	panes []page.Pane
	turns []domain.Record
	flags map[string]bool
	now   time.Time
}

func (s stableSortSnap) Now() time.Time               { return s.now }
func (s stableSortSnap) Workspace(string) []page.Pane { return s.panes }
func (s stableSortSnap) Records(kind string) iter.Seq[domain.Record] {
	if kind == "turn" {
		return slices.Values(s.turns)
	}
	return slices.Values([]domain.Record(nil))
}
func (s stableSortSnap) LivePanes() iter.Seq[domain.Record] {
	return slices.Values([]domain.Record(nil))
}
func (s stableSortSnap) Flag(name string, fallback bool) bool {
	if v, ok := s.flags[name]; ok {
		return v
	}
	return fallback
}
func (s stableSortSnap) Search() string { return "" }
func (s stableSortSnap) FilterMode(string) domain.FilterModeSpec {
	return domain.DefaultFilterModes()[0]
}
func (s stableSortSnap) ProjectMark(domain.Record) page.ProjectMark {
	return page.ProjectMark{Title: "Shop", Assigned: true}
}
func (s stableSortSnap) Record(domain.Ref) (domain.Record, bool) { return domain.Record{}, false }
func (s stableSortSnap) LinkedTasks(domain.Ref) []string         { return nil }
func (s stableSortSnap) Pages() iter.Seq2[string, string] {
	return func(func(string, string) bool) {}
}

func TestPaneListingSectionsUseStablePromptTimeAndDoNotFlickerOnUpdatedAt(t *testing.T) {
	t0 := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	// Pane A has a newer user prompt (t0+10m), while Pane B has a much newer mutable UpdatedAt (t0+50m).
	paneA := domain.Record{Kind: "pane", ID: "p-a", CreatedAt: t0, UpdatedAt: t0.Add(11 * time.Minute), Props: map[string]any{"title": "Alpha", "runStatus": "running"}}
	paneB := domain.Record{Kind: "pane", ID: "p-b", CreatedAt: t0.Add(time.Minute), UpdatedAt: t0.Add(50 * time.Minute), Props: map[string]any{"title": "Beta", "runStatus": "running"}}
	turns := []domain.Record{
		{Kind: "turn", ID: "t-a", CreatedAt: t0.Add(10 * time.Minute), Props: map[string]any{"paneId": "p-a", "prompt": "Ship feature"}},
		{Kind: "turn", ID: "t-b", CreatedAt: t0.Add(5 * time.Minute), Props: map[string]any{"paneId": "p-b", "prompt": "Earlier prompt"}},
		// Prompt-less background turn on B at t0+40m must not beat B's last user prompt or jump ahead of A.
		{Kind: "turn", ID: "t-b-bg", CreatedAt: t0.Add(40 * time.Minute), Props: map[string]any{"paneId": "p-b", "prompt": ""}},
	}
	snap := stableSortSnap{
		panes: []page.Pane{{Record: paneA}, {Record: paneB}},
		turns: turns,
		flags: map[string]bool{},
	}
	workingIDs := func(l List) []string {
		var ids []string
		for _, it := range l.Items {
			if it.Section == SecWorking {
				ids = append(ids, it.PaneID)
			}
		}
		return ids
	}

	got := workingIDs(Build(snap, Options{StablePanes: true}, render.DefaultPalette()))
	if want := []string{"p-a", "p-b"}; !slices.Equal(got, want) {
		t.Fatalf("stable working order = %v, want %v (must ignore mutable UpdatedAt flicker)", got, want)
	}

	// Opt-out restores UpdatedAt-driven ordering (p-b jumps ahead because UpdatedAt is t0+50m).
	snap.flags[StableSortSetting] = false
	gotOff := workingIDs(Build(snap, Options{StablePanes: true}, render.DefaultPalette()))
	if want := []string{"p-b", "p-a"}; !slices.Equal(gotOff, want) {
		t.Fatalf("opt-out working order = %v, want %v", gotOff, want)
	}
}

func TestSideNavTimesFollowSnapshotClockAndState(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	start := now.Add(-14 * time.Minute)
	pane := func(id, status string) page.Pane {
		return page.Pane{Record: domain.Record{
			Kind: "pane", ID: id, CreatedAt: now.Add(-2 * time.Hour), UpdatedAt: now,
			Props: map[string]any{"runStatus": status, "harness": "codex", domain.LastWorkProp: now.Add(-12 * time.Minute).Format(time.RFC3339)},
		}}
	}
	s := stableSortSnap{
		now: now, flags: map[string]bool{StableSortSetting: false},
		panes: []page.Pane{pane("work", "running"), pane("idle", "idle"), pane("ask", "needs_input"), pane("closed", "exited")},
		turns: []domain.Record{{Kind: "turn", ID: "t", CreatedAt: start, Props: map[string]any{"paneId": "work", "prompt": "Start"}}},
	}
	s.panes[0].Record.Props[domain.LastWorkProp] = start.Add(3 * time.Second)
	s.panes[1].Record.Props[domain.RunStatusSinceProp] = now.Add(-7 * time.Minute).Format(time.RFC3339Nano)
	s.panes[3].Record.Props["exitedAt"] = now.Add(-time.Minute)
	pal := render.DefaultPalette()
	list := Build(s, Options{StablePanes: true, IncludeClosed: true}, pal)
	check := func(want map[string]string) {
		t.Helper()
		for _, sec := range list.SideNav(s, "Panes", "", true, pal).Sections {
			for _, row := range sec.Items {
				if badge, ok := want[row.ID]; !ok || row.Badge != badge || row.BadgeTone != row.Tone {
					t.Errorf("%s got %q (%s), want %q (%s)", row.ID, row.Badge, row.BadgeTone, badge, row.Tone)
				}
				delete(want, row.ID)
			}
		}
		if len(want) != 0 {
			t.Errorf("missing rows %v", want)
		}
	}
	check(map[string]string{"working:work": "14m", "panes:work": "14m/2h", "panes:idle": "7m/2h", "needs:ask": "waits", "panes:ask": "waits", "closed:closed": "1m"})
	s.now = now.Add(time.Minute)
	check(map[string]string{"working:work": "15m", "panes:work": "15m/2h", "panes:idle": "8m/2h", "needs:ask": "waits", "panes:ask": "waits", "closed:closed": "2m"})
	s.flags["ui.pane_list_times"] = false
	check(map[string]string{"working:work": "", "panes:work": "", "panes:idle": "", "needs:ask": "waits", "panes:ask": "waits", "closed:closed": ""})
}

func TestPaneStateSinceWakeAndLegacyFallbacks(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	turn := now.Add(-12 * time.Minute)
	stop := now.Add(-5 * time.Minute)
	wake := now.Add(-2 * time.Second)
	rec := domain.Record{Kind: "pane", CreatedAt: now.Add(-time.Hour), UpdatedAt: now, Props: map[string]any{
		domain.RunStatusSinceProp: wake.Format(time.RFC3339Nano), domain.LastWorkProp: stop,
	}}
	check := func(state State, prompt, want time.Time) {
		t.Helper()
		if got := paneStateSince(stableSortSnap{}, rec, prompt, state); !got.Equal(want) {
			t.Errorf("state %v since %v, want %v", state, got, want)
		}
	}
	check(StateWorking, turn, wake)
	rec.Props[domain.RunStatusSinceProp] = "bad timestamp"
	check(StateWorking, turn, stop)
	check(StateClosed, turn, stop)
	rec.Props["lastHookAt"] = wake
	check(StateIdle, turn, wake)
	check(StateNeedsYou, now, now)
	delete(rec.Props, domain.LastWorkProp)
	check(StateWorking, time.Time{}, rec.CreatedAt)
}

func TestWorkingPaneKeepsTimeAndFinishedUnreadCount(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	s := stableSortSnap{
		now: now, panes: []page.Pane{{Record: domain.Record{Kind: "pane", ID: "p", CreatedAt: now.Add(-time.Minute), Props: map[string]any{"runStatus": "running"}}}},
		turns: []domain.Record{
			{Kind: "turn", ID: "a", Props: map[string]any{"paneId": "p", "unread": true, "status": "done"}},
			{Kind: "turn", ID: "b", Props: map[string]any{"paneId": "p", "unread": true, "status": "running"}},
		},
	}
	pal := render.DefaultPalette()
	for show, want := range map[bool]string{true: "◆1 1m", false: "1m"} {
		s.flags = map[string]bool{SidebarUnreadPanesSetting: show}
		list := Build(s, Options{}, pal)
		if len(list.Items) != 1 || list.Items[0].Section != SecWorking {
			t.Fatalf("working pane moved: %+v", list.Items)
		}
		if got := list.SideNav(s, "Panes", "", false, pal).Sections[0].Items[0].Badge; got != want {
			t.Errorf("show=%t: badge %q, want %q", show, got, want)
		}
	}
}

func TestPaneFlagsDoNotInventTurnsAndNeedsKeepTheirCount(t *testing.T) {
	s := stableSortSnap{
		panes: []page.Pane{
			{Record: domain.Record{Kind: "pane", ID: "idle", Props: map[string]any{"unread": true}}},
			{Record: domain.Record{Kind: "pane", ID: "waiting", Props: map[string]any{"runStatus": "running", "waitingMessages": 2}}},
		},
		turns: []domain.Record{
			{Kind: "turn", ID: "t", Props: map[string]any{"paneId": "waiting", "status": "answered", "unread": true}},
		},
	}
	pal := render.DefaultPalette()
	list := Build(s, Options{}, pal)
	if len(list.Items) != 2 || list.Items[1].Section != SecPanes || list.Items[1].Unread != 0 {
		t.Fatalf("flag without a finished unread turn: %+v", list.Items)
	}
	if got := list.SideNav(s, "Panes", "", false, pal).Sections[0].Items[0].Badge; got != "◆1 2 msg" {
		t.Errorf("waiting pane badge %q", got)
	}
}
