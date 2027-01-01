package subagents

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
)

func TestJoin(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	pane := func(id, status string) mux.PaneInfo {
		return mux.PaneInfo{ID: id, Harness: "claude", Status: status, Alive: true, StartedAt: now.Add(-2 * time.Hour)}
	}
	turn := func(status string, open bool, stoppedAgo time.Duration) domain.Record {
		props := map[string]any{"status": status, domain.HookOpenProp: open}
		if stoppedAgo > 0 {
			props[domain.StoppedAtProp] = now.Add(-stoppedAgo).Format(time.RFC3339Nano)
		}
		return domain.Record{Kind: "turn", Props: props}
	}
	shell := pane("c", "running")
	shell.Harness = "shell"
	dead := pane("p", "exited")
	dead.Alive = false
	under := []Link{{Parent: "p", Child: "c"}}
	own := []domain.Subagent{{ID: "s", PaneID: "p", Source: "hook", StartedAt: now}}

	for _, c := range []struct {
		name  string
		panes []mux.PaneInfo
		links []Link
		turn  map[string]domain.Record
		own   []domain.Subagent
		want  string // parent<id=state(below/needs)
	}{
		{name: "running", panes: []mux.PaneInfo{pane("p", "idle"), pane("c", "running")}, links: under, want: "p<pane:c=running"},
		{name: "needs you", panes: []mux.PaneInfo{pane("p", "running"), pane("c", "needs_input")}, links: under, want: "p<pane:c=needs_input"},
		{name: "background", panes: []mux.PaneInfo{pane("p", "running"), pane("c", "idle")}, links: under,
			turn: map[string]domain.Record{"c": turn("done", true, time.Minute)}, want: "p<pane:c=background"},
		{name: "background over an hour", panes: []mux.PaneInfo{pane("p", "running"), pane("c", "idle")}, links: under,
			turn: map[string]domain.Record{"c": turn("done", true, 2*time.Hour)}, want: "p<pane:c=unknown"},
		{name: "idle", panes: []mux.PaneInfo{pane("p", "running"), pane("c", "idle")}, links: under, want: ""},
		{name: "idle long after its answer", panes: []mux.PaneInfo{pane("p", "running"), pane("c", "idle")}, links: under,
			turn: map[string]domain.Record{"c": turn("done", false, time.Minute)}, want: ""},
		{name: "just done", panes: []mux.PaneInfo{pane("p", "running"), pane("c", "idle")}, links: under,
			turn: map[string]domain.Record{"c": turn("done", false, time.Second)}, want: "p<pane:c=done"},
		{name: "just failed", panes: []mux.PaneInfo{pane("p", "running"), pane("c", "idle")}, links: under,
			turn: map[string]domain.Record{"c": turn("failed", false, time.Second)}, want: "p<pane:c=failed"},
		{name: "linked twice", panes: []mux.PaneInfo{pane("p", "running"), pane("c", "running")},
			links: []Link{{Parent: "p", Child: "c"}, {Parent: "p", Child: "c"}}, want: "p<pane:c=running"},
		{name: "itself", panes: []mux.PaneInfo{pane("p", "running")}, links: []Link{{Parent: "p", Child: "p"}}, want: ""},
		{name: "circle", panes: []mux.PaneInfo{pane("p", "running"), pane("c", "running")},
			links: []Link{{Parent: "p", Child: "c"}, {Parent: "c", Child: "p"}}, want: "c<pane:p=running p<pane:c=running"},
		{name: "shell", panes: []mux.PaneInfo{pane("p", "running"), shell}, links: under, want: ""},
		{name: "grandchild", panes: []mux.PaneInfo{pane("p", "running"), pane("c", "running"), pane("g", "needs_input")},
			links: []Link{{Parent: "p", Child: "c"}, {Parent: "c", Child: "g"}}, own: []domain.Subagent{{ID: "h", PaneID: "c"}},
			want: "c<pane:g=needs_input c<h=running p<pane:c=running(2/1)"},
		{name: "idle above a question", panes: []mux.PaneInfo{pane("p", "running"), pane("c", "idle"), pane("d", "idle"), pane("g", "needs_input")},
			links: []Link{{Parent: "p", Child: "c"}, {Parent: "c", Child: "d"}, {Parent: "d", Child: "g"}},
			want:  "c<pane:d=background(1/1) d<pane:g=needs_input p<pane:c=background(2/1)"},
		{name: "own, by state", panes: []mux.PaneInfo{pane("p", "idle")},
			own:  append([]domain.Subagent{{ID: "q", PaneID: "p", State: domain.SubagentNeedsInput, Since: now}}, own...),
			want: "p<q=needs_input p<s=running"},
		{name: "ended long ago", panes: []mux.PaneInfo{pane("p", "idle")},
			own: []domain.Subagent{{ID: "s", PaneID: "p", State: domain.SubagentFailed, Since: now.Add(-9 * time.Second)}}, want: ""},
		{name: "dead parent", panes: []mux.PaneInfo{dead, pane("c", "running")}, links: under, own: own, want: ""},
	} {
		out := Join(Input{Own: c.own, Panes: c.panes, Links: c.links, Turns: c.turn, Now: now, DoneFor: 8 * time.Second})
		var got []string
		for _, s := range out.List {
			line := s.PaneID + "<" + s.ID + "=" + string(s.State)
			if s.Below > 0 || s.BelowNeedsInput > 0 {
				line += fmt.Sprintf("(%d/%d)", s.Below, s.BelowNeedsInput)
			}
			got = append(got, line)
		}
		if !slices.Equal(got, strings.Fields(c.want)) {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
