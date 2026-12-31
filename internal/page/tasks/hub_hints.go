package tasks

import (
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"

	"github.com/mattn/go-runewidth"
)

// pageKeyOf is the page's own key for a command.
func pageKeyOf(command string) string {
	for _, k := range pageKeys() {
		if in, ok := k.Intent.(page.Command); ok && in.Name == command && k.Mode == "normal" {
			return k.Name
		}
	}
	return ""
}

// boundKey is the key that a binding record gives an action, with a binding of the user before
// a built-in one. guard is the condition that holds here.
func boundKey(s page.Snapshot, action, guard string) string {
	key := ""
	for rec := range s.Records("binding") {
		if rec.StringProp("action") != action || rec.StringProp("key") == "" {
			continue
		}
		if enabled, ok := rec.Props["enabled"].(bool); ok && !enabled {
			continue
		}
		if args, _ := rec.Props["args"].(map[string]any); len(args) > 0 {
			continue
		}
		if when := rec.StringProp("when"); when != "" && when != guard {
			continue
		}
		if key == "" || !rec.BoolProp("builtin") {
			key = rec.StringProp("key")
		}
	}
	return key
}

// hubHints says what the keys do for the focused row of list, and for the open tab, as far as
// w cells go.
func (p *Page) hubHints(list hubList, w int, s page.Snapshot) []declarative.Word {
	var out []declarative.Word
	used := 0
	hint := func(key, does string) {
		if key == "" {
			return
		}
		add := []declarative.Word{{Text: " · ", Tone: "border"}, {Text: key, Tone: "cyan", Bold: true}, {Text: " " + does, Tone: "muted"}}
		if len(out) == 0 {
			add = add[1:]
		}
		more := 0
		for _, word := range add {
			more += runewidth.StringWidth(word.Text)
		}
		if used+more <= w {
			out, used = append(out, add...), used+more
		}
	}
	if p.lanesLayout(s) && p.hubFocused(s) {
		hint("esc", "close")
		hint(page.WinKey("h"), "list")
		hint(page.JoinKeys("/", page.CommandKey(s, "tasks", "drawer_shrink", 0, "-"), page.CommandKey(s, "tasks", "drawer_grow", 0, "+")), "width")
	}
	_, onDot := s.FocusedDot()
	if r, ok := list.focused(); ok && p.hubFocused(s) && !onDot {
		does := "expand"
		if p.expanded[r.Ref()] {
			does = "collapse"
		}
		enter, space := pageKeyOf("hub_activate"), pageKeyOf("hub_expand")
		switch r.Kind {
		case "turn":
			hint(enter, does)
			if p.onThreadCard(r, s) {
				hint(boundKey(s, "turn.cycle_view", "focusedKind==turn"), "flip")
			}
			hint(space, "big card")
		case "pane":
			hint(enter, "open "+openedBy(r, s))
			hint(space, "expand")
		case "lane", "run":
			hint(enter, "open "+openedBy(r, s))
		default:
			hint(enter, "open "+strings.ReplaceAll(r.Kind, "_", " "))
			hint(space, does)
		}
	}
	const here = "page==tasks"
	hint(boundKey(s, "task.hub_compose", here), "message")
	if len(list.records()) == 0 { // then the task itself has the focus
		if p.hubTab <= 1 {
			hint(boundKey(s, "task.run_pipeline", "focusedKind==task"), "run pipeline")
		}
		if p.hubTab == 0 || p.hubTab == 2 {
			hint(boundKey(s, "task.dispatch_agent", "focusedKind==task"), "dispatch agent")
		}
	}
	switch p.hubTab {
	case 0:
		if sec, ok := list.section(); ok {
			if sec.hasPager {
				hint("< >", "page "+nounPlural(sec.kind, s))
			}
			if len(sec.rows) < sec.total {
				hint(pageKeyOf("toggle_expand"), "show all")
			} else if (sec.kind != "" && p.hubExpandedKind[sec.kind]) || (sec.kind == "" && p.hubExpandedSec[sec.group]) {
				hint(pageKeyOf("toggle_expand"), "show less")
			}
		}
	case 1:
		hint(pageKeyOf("task.hub_cycle_lane_scope"), "group")
		hint(pageKeyOf("task.hub_cycle_tag"), "tag")
	case artifactTab:
		if sec, ok := list.section(); ok && sec.hasPager {
			hint("< >", "page "+nounPlural(sec.kind, s))
		}
		hint(pageKeyOf("task.hub_filter_artifacts"), "filter")
	case threadTab:
		if r, _ := list.focused(); !p.hubFocused(s) || p.paneFilterFocus || !p.onThreadCard(r, s) {
			hint(pageKeyOf("task.hub_filter_threads"), "filter")
		} else if p.hubIdx == 0 && p.canFocusPaneFilter(s) {
			hint(pageKeyOf("focus_pane_filter"), "filter")
		}
	}
	hint(boundKey(s, "task.hub_pick_target", here), "target")
	hint(boundKey(s, "task.hub_cycle_tab", here), "next tab")
	return out
}

// openedBy is what enter opens for a lane, run or pane: its live pane, or its record.
func openedBy(r domain.Record, s page.Snapshot) string {
	if live, ok := livePaneByID(hubPaneID(r), s); ok && live.BoolProp("alive") {
		return "pane"
	}
	if r.Kind == "pane" {
		return "record"
	}
	return r.Kind
}
