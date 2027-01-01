package app

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/form"
	"ofam.dev/mabuchii/internal/signals"
	"ofam.dev/mabuchii/internal/view"
	"ofam.dev/o-term/vt"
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

// markColumns reads the cells: for each row that has name, how far from its first letter the
// first mark near it stands on the row below.
func (u *hubUI) markColumns(name string) (out []int) {
	u.screen()
	snap := u.term.Snapshot(nil)
	row := func(y int) string {
		var s []rune
		for _, c := range snap.Cells[y*snap.Cols : (y+1)*snap.Cols] {
			s = append(s, max(c.Rune, ' '))
		}
		return string(s)
	}
	for y := 0; y+1 < snap.Rows; y++ {
		line, below := row(y), []rune(row(y+1))
		for from := 0; ; {
			i := strings.Index(line[from:], name)
			if i < 0 {
				break
			}
			at := utf8.RuneCountInString(line[:from+i])
			from += i + len(name)
			for x := max(0, at-3); x < min(len(below), at+4); x++ {
				if below[x] == '●' {
					out = append(out, x-at)
					break
				}
			}
		}
	}
	return out
}

// On every place the marks start in the column of the first letter of the name above them.
func TestSubagentMarksStartUnderTheName(t *testing.T) {
	u := newHub(t, uiW, 60)
	for i := range 8 {
		id := fmt.Sprintf("pane-%d", i)
		u.agentPane(id, fmt.Sprintf("Zed%d", i))
		u.startSubagents(id, 1)
	}
	u.add("task", "task-1", map[string]any{"title": "Ship it", "status": "todo", "paneId": "pane-0"})
	u.add("turn", "turn-1", map[string]any{"title": "Zedturn do it", "prompt": "Zedturn do it", "paneId": "pane-0", "status": "working", "taskId": "task-1"})
	u.add("agent_task", "at-1", map[string]any{"title": "Ship the fan", "status": "running", "paneId": "pane-0"})
	check := func(place string, keys ...string) {
		t.Helper()
		for _, k := range keys {
			u.press(strings.Fields(k)...)
			u.screen()
		}
		got := u.markColumns("Zed")
		if len(got) == 0 || slices.ContainsFunc(got, func(off int) bool { return off != 0 }) {
			t.Errorf("%s: marks stand %v cells from the name:\n%s", place, got, u.screen())
		}
	}
	check("focus", "g 1")
	check("panes", "g 2")
	check("feed", "g 3")
	check("agents tiles and strip", "g 4")
	check("feed modal", "g 3", "enter")
	check("activity", "esc", "g x")
	check("tasks dock", "g 5")
	check("thread card", "g h t")
	check("dashboard", "esc", "g 0")
	u.set("setting", "ui.agents_side_dock", "value", true)
	u.set("setting", "ui.agents_focus_strip", "value", "list")
	check("strip as a list and side dock", "g 4")
	u.set("setting", "ui.agents_focus_strip", "value", "off")
	u.set("setting", domain.NestedPaneNavSetting, "value", false)
	check("classic panes", "g 2")
	check("classic dock line", "g 4", "z", "z")
	u.a.openFieldDropdown(0, form.Field{Label: "paneId", Type: domain.PropRef, TargetKind: "pane"}, false)
	check("reference picker")
}

// listedMux is a daemon that gives a whole list of subagents.
type listedMux struct {
	*hubMux
	list []domain.Subagent
}

func (m *listedMux) Subagents() []domain.Subagent { return m.list }
func (m *listedMux) JoinsSubagents() bool         { return true }

// Each state has its own mark and colour, and one that is at work and quiet is dim.
func TestSubagentMarkForEachState(t *testing.T) {
	u := newHub(t, uiW, uiH)
	rec := u.agentPane("pane-lead", "Lead")
	states := []domain.SubagentState{domain.SubagentNeedsInput, domain.SubagentFailed, domain.SubagentRunning, domain.SubagentBackground, domain.SubagentUnknown, domain.SubagentDone, "", domain.SubagentRunning}
	m := &listedMux{hubMux: u.mux}
	for i, st := range states {
		m.list = append(m.list, domain.Subagent{ID: fmt.Sprint("s", i), PaneID: rec.ID, State: st})
	}
	m.list[len(states)-1].LastOutput = time.Now().Add(-time.Hour)
	u.a.mux = m
	u.screen()
	pal := u.a.ui.cache.palette
	line, ok := newPageSnapshot(u.a).SubagentLine(rec, pal)
	if !ok || len(line.Marks.Marks) != len(states) {
		t.Fatalf("line %v %+v", ok, line.Marks.Marks)
	}
	var none vt.Color
	amber := view.Paint(pal, "amber")
	want := []struct {
		glyph       string
		color, fill vt.Color
		dim         bool
	}{
		{"?", pal.Bg, pal.SemanticColor("needs_input"), false},
		{"✕", pal.SemanticColor("failed"), none, false},
		{"●", amber, none, false},
		{"○", amber, none, false},
		{"•", view.Paint(pal, "muted"), none, false},
		{"✓", pal.SemanticColor("done"), none, false},
		{"●", amber, none, false},
		{"●", amber, none, true},
	}
	for i, w := range want {
		got := line.Marks.Marks[i]
		if got.Glyph != w.glyph || got.Color != w.color || got.Fill != w.fill || got.Dim != w.dim {
			t.Errorf("state %q: %+v, want %+v", states[i], got, w)
		}
	}
}
