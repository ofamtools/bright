package audit

import (
	"cmp"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/o-tui/value"
)

// Preset simulation lists cycled by p / n / m in Browse mode.
var (
	SimPages = []string{"", "tasks", "feed", "focus", "agents", "by_pane", "files", "queues", "prs", "config", "data", "today", "checklists"}
	SimNouns = []string{"", "task", "pane", "turn", "pr", "pipeline", "lane", "question", "file", "document", "checklist_item", "project"}
	SimModes = []string{"", "normal", "insert", "picker", "terminal", "global"}
)

// Label formats SimContext concisely for badges/headers (empty when all wildcards).
func (c SimContext) Label() string {
	if c.Page == "" && c.Noun == "" && c.Mode == "" {
		return ""
	}
	return fmt.Sprintf("sim[%s/%s/%s]", cmp.Or(c.Page, "*"), cmp.Or(c.Noun, "*"), cmp.Or(c.Mode, "*"))
}

// FilterSlots returns the active Group and its filtered Slot list (0=All, 1=Free, 2=Used, 3=Issues).
func FilterSlots(s page.Snapshot, ctx SimContext, groupIdx, filter int, query string) (Group, []Slot) {
	groups := BuildGroups(LoadBindings(s), ctx)
	if len(groups) == 0 {
		return Group{}, nil
	}
	g := groups[groupIdx%len(groups)]
	var out []Slot
	for _, sl := range g.Slots {
		switch filter {
		case 1:
			if sl.Status != SlotAvailable {
				continue
			}
		case 2:
			if sl.Status == SlotAvailable {
				continue
			}
		case 3:
			if sl.Status != SlotClash && sl.Status != SlotWarn {
				continue
			}
		}
		if !MatchesFilter(s, "binding", query, sl.Key, sl.Summary, sl.WinnerMode) {
			continue
		}
		out = append(out, sl)
	}
	return g, out
}

// FilterActions returns catalog actions filtered by 0=All, 1=Unbound, 2=Bound and optional search query.
func FilterActions(s page.Snapshot, filter int, query string) []ActionRow {
	rows := BuildActionRows(s, LoadBindings(s))
	var out []ActionRow
	for _, r := range rows {
		if filter == 1 && r.Bound || filter == 2 && !r.Bound {
			continue
		}
		if !MatchesFilter(s, "binding", query, r.ID, r.Title, r.Mode, r.Noun, strings.Join(r.Keys, " ")) {
			continue
		}
		out = append(out, r)
	}
	return out
}

// SlotPresentation returns the display status label, tone, and binding text for one Slot.
func SlotPresentation(sl Slot) (statusLabel, statusTone, bindText, bindTone string) {
	switch sl.Status {
	case SlotAvailable:
		return "✦ FREE", "emerald", page.JoinHints("AVAILABLE", page.Hint("to bind", "enter", "b")), "emerald"
	case SlotClash:
		return "CLASH", "rose", sl.Summary, "rose"
	case SlotWarn:
		return "WARN", "amber", sl.Summary, "amber"
	default:
		return "USED", "muted", sl.Summary, "dim"
	}
}

// EvalTone picks the semantic tone for an EvalResult.
func EvalTone(res EvalResult) string {
	switch {
	case res.Clashed:
		return "rose"
	case res.Occluded:
		return "amber"
	case res.Winner == nil:
		return "emerald"
	default:
		return "cyan"
	}
}

// SlotLineValues builds declarative row fields for one Key Box slot.
func SlotLineValues(sl Slot) []value.Field {
	st, stTone, bText, bTone := SlotPresentation(sl)
	return []value.Field{
		declarative.Flag("latest", false),
		declarative.Toned("time", st, stTone),
		declarative.Toned("key", sl.Key, stTone),
		declarative.Toned("hex", cmp.Or(sl.WinnerMode, "open"), stTone),
		declarative.Toned("binding", bText, bTone),
	}
}

// ActionLineValues builds declarative row fields for one Action View entry.
func ActionLineValues(r ActionRow) []value.Field {
	st, tone, keyStr := "BOUND", "muted", strings.Join(r.Keys, ", ")
	if !r.Bound {
		st, tone, keyStr = "✦ FREE", "emerald", page.JoinHints("UNBOUND", page.Hint("to bind", "enter", "b"))
	}
	return []value.Field{
		declarative.Flag("latest", false),
		declarative.Toned("time", st, tone),
		declarative.Toned("key", r.ID, tone),
		declarative.Toned("hex", r.Mode, "dim"),
		declarative.Toned("binding", keyStr, tone),
	}
}

// BoxHeaderValues builds inspector header fields for Key Boxes view.
func BoxHeaderValues(s page.Snapshot, g Group, sim string) []value.Field {
	sk := func(cmd, fb string) string { return page.CommandKey(s, "sandbox", cmd, 0, fb) }
	hint := page.JoinHints(
		page.Hint("box", sk("group_prev", "h"), sk("group_next", "l")),
		page.Hint("filter", sk("filter_cycle", "f")),
		page.Hint("search", page.ActionKey(s, "ui.search.open", "/")),
		page.Hint("bind", sk("bind", "enter"), sk("rebind", "b")),
		page.Hint("unbind", sk("clear", "x")),
		page.Hint("reset", sk("reset", "R")),
		page.Hint("view", page.ActionKeyIn(s, "ui.subtab.cycle", "minor.trait.tabs", "tab")),
	)
	return []value.Field{
		declarative.Flag("capturing", false), declarative.Flag("escPending", false),
		declarative.Text("modeBadge", fmt.Sprintf(" ⊞ BOXES · %s ", g.Label)),
		declarative.Text("countLabel", fmt.Sprintf("%d free · %d used %s", g.Free, g.Used, sim)),
		declarative.Text("hint", hint),
		declarative.Text("inspTitle", fmt.Sprintf(" %s (%d free / %d used) ", g.Label, g.Free, g.Used)),
		declarative.Text("col0", "STATUS"), declarative.Text("col1", "KEY"),
		declarative.Text("col2", "MODE"), declarative.Text("col3", "BINDING"),
		declarative.Text("inspLbl0", "Key"), declarative.Text("inspLbl1", "Simulate"),
		declarative.Text("inspLbl2", "Actions"), declarative.Text("inspLbl3", "Bindings"),
		declarative.Flag("showBindCol", true),
	}
}

// ActionHeaderValues builds inspector fields for Action View.
func ActionHeaderValues(s page.Snapshot, count int, act ActionRow, ok bool) []value.Field {
	sk := func(cmd, fb string) string { return page.CommandKey(s, "sandbox", cmd, 0, fb) }
	bindHint := page.Hint("bind", sk("bind", "enter"), sk("rebind", "b"))
	unbindHint := page.Hint("unbind", sk("clear", "x"))
	resetHint := page.Hint("reset", sk("reset", "R"))
	hint := page.JoinHints(
		page.Hint("filter", sk("filter_cycle", "f")),
		page.Hint("search", page.ActionKey(s, "ui.search.open", "/")),
		bindHint, unbindHint, resetHint,
		page.Hint("view", page.ActionKeyIn(s, "ui.subtab.cycle", "minor.trait.tabs", "tab")),
	)
	out := []value.Field{
		declarative.Flag("capturing", false), declarative.Flag("escPending", false),
		declarative.Text("modeBadge", " ⚡ ACTIONS "),
		declarative.Text("countLabel", fmt.Sprintf("%d actions", count)),
		declarative.Text("hint", hint),
		declarative.Text("inspTitle", " Action Inspector "),
		declarative.Text("col0", "STATUS"), declarative.Text("col1", "ACTION"),
		declarative.Text("col2", "MODE"), declarative.Text("col3", "KEYS"),
		declarative.Text("inspLbl0", "Action"), declarative.Text("inspLbl1", "Bound"),
		declarative.Text("inspLbl2", "Summary"), declarative.Text("inspLbl3", "Guard"),
		declarative.Flag("showBindCol", true),
	}
	if !ok {
		return out
	}
	return append(out,
		declarative.Text("inspKey", act.ID), declarative.Flag("hasTs", false),
		declarative.Toned("inspRaw", fmt.Sprintf("mode=%s · keys=%s", act.Mode, cmp.Or(strings.Join(act.Keys, ", "), "UNBOUND")), "cyan"),
		declarative.Toned("inspDetails", cmp.Or(act.Description, act.Title), "dim"),
		declarative.Flag("hasB0", true),
		declarative.Toned("bind0", page.JoinHints("when: "+cmp.Or(act.When, "(always)"), bindHint, unbindHint, resetHint), "muted"),
	)
}
