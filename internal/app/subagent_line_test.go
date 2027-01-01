package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/signals"
)

// startSubagents reports n subagents of a pane, as the hooks of a harness do.
func (u *hubUI) startSubagents(pane string, n int) {
	u.t.Helper()
	for i := range n {
		raw, err := json.Marshal(map[string]any{"harness": "claude", "paneId": pane, "hook_event_name": "SubagentStart", "agent_id": fmt.Sprintf("%s-sub-%02d", pane, i), "agent_type": "Explore"})
		if err != nil {
			u.t.Fatal(err)
		}
		ev, err := signals.ParseHookPayload(raw)
		if err != nil {
			u.t.Fatal(err)
		}
		u.a.signals.IngestHook(context.Background(), ev)
	}
}

func (u *hubUI) agentPane(id, title string) domain.Record {
	u.t.Helper()
	u.add("pane", id, map[string]any{"title": title, "harness": "claude", "runStatus": "running"})
	u.mux.add(id, title, "", "running")
	return u.get("pane", id)
}

// A pane has a line with one mark for each subagent; the setting says whether a pane
// without any keeps the line, and "strip" leaves the subagents in the dot strip.
func TestSubagentLineForEachCountAndSetting(t *testing.T) {
	for _, n := range []int{0, 1, 3, 8, 20} {
		u := newHub(t, uiW, uiH)
		rec := u.agentPane("pane-lead", "Lead")
		u.startSubagents("pane-lead", n)
		for slot, want := range map[string]struct {
			line         bool
			marks, strip int
		}{"below": {true, n, 0}, "auto": {n > 0, n, 0}, "strip": {false, 0, n}} {
			u.inSubagentSlot(slot)
			u.screen()
			line, ok := newPageSnapshot(u.a).SubagentLine(rec, u.a.ui.cache.palette)
			strip := len(subagentDotsOf(u.a.dotsForRecord(rec)))
			if ok != want.line || len(line.Marks.Marks) != want.marks || strip != want.strip {
				t.Errorf("%d subagents, %s: line %v with %d marks and %d dots in the strip, want %+v", n, slot, ok, len(line.Marks.Marks), strip, want)
			}
		}
	}
}

// Rows of two lines: the last row of a long list is scrolled into view with its line, and a
// click on that line picks its row.
func TestAListWithTheSubagentLineScrollsAndClicksTheRightRow(t *testing.T) {
	u := newHub(t, 145, 24)
	for i := range 14 {
		u.agentPane(fmt.Sprintf("pane-%02d", i), fmt.Sprintf("worker %02d", i))
		u.startSubagents(fmt.Sprintf("pane-%02d", i), 1+i%3)
	}
	u.screen()
	u.a.switchPage(pageByPane)
	u.screen()
	u.press("G")
	row := func(name string) int {
		for y, l := range strings.Split(u.screen(), "\n") {
			if r := []rune(l); strings.Contains(string(r[:min(30, len(r))]), "▎● "+name) {
				return y
			}
		}
		return -1
	}
	picked := func() domain.Record {
		f, _ := u.a.factsOf(pageByPane)
		return u.get("pane", f.Extra["pane"])
	}
	last := picked()
	y := row(last.Title())
	lines := strings.Split(u.screen(), "\n")
	if y < 0 || y+1 >= len(lines) || !strings.Contains(lines[y+1], "●") {
		t.Fatalf("%q is not in view with its line:\n%s", last.Title(), u.screen())
	}
	u.press("k")
	u.screen()
	u.a.handleLeftClick(8, row(last.Title())+1)
	if got := picked(); got.Ref() != last.Ref() {
		t.Fatalf("a click on the line of %q picked %q:\n%s", last.Title(), got.Title(), u.screen())
	}
}

// `.` reaches the subagents first and then the linked records; `,` the other way round.
func TestDotKeysReachSubagentsBeforeLinkedRecords(t *testing.T) {
	u := newHub(t, uiW, uiH)
	rec := u.agentPane("pane-lead", "Lead")
	u.add("task", "task-1", map[string]any{"title": "Ship it", "status": "todo", "paneId": "pane-lead"})
	u.startSubagents("pane-lead", 2)
	u.screen()
	links, steps := u.a.dotsForRecord(rec), u.a.focusDots(rec)
	if len(links) == 0 || len(steps) != 2+len(links) || steps[0].Kind != "subagent" || steps[1].Kind != "subagent" || steps[2].Ref != links[0].Ref {
		t.Fatalf("steps = %+v, links = %+v", steps, links)
	}
	u.on(pageShow, rec.Ref())
	u.press(".")
	if f := u.dotFacts(); f.Kind != "subagent" {
		t.Fatalf("`.` reached %s first", f.Kind)
	}
	u.press("esc")
	u.press(",")
	u.wantDot(links[len(links)-1].Ref)
}
