package nouns

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/keybind"
)

func status(msg string, isErr bool) []page.Effect {
	return []page.Effect{page.Status{Text: msg, IsErr: isErr}}
}

func (p *Page) command(in page.Command, s page.Snapshot) []page.Effect {
	switch in.Name {
	case "open":
		return p.open(s)
	case "inside", "nouns", "esc":
		p.toSide(in.Name == "inside")
		return nil
	case "move":
		p.move(in.N, s)
		return nil
	case "column":
		p.column(in.N)
		return nil
	case "toggle_sort":
		without := p.sortMode == sortWithKeysFirst
		p.sortMode = pick(without, sortWithoutKeysFirst, sortWithKeysFirst)
		p.actSort = p.sortMode
		p.actionsHost.Reset()
		return status(pick(without, "Actions sorted: without keys first", "Actions sorted: with keys first"), false)
	case "cycle_mode":
		step := in.N
		if step == 0 {
			step = 1
		}
		n := len(modeFilterOrder)
		idx := max(0, slices.Index(modeFilterOrder, p.modeFilter))
		p.modeFilter = modeFilterOrder[((idx+step)%n+n)%n]
		p.actMode = p.modeFilter
		p.actionsHost.Reset()
		return status("Showing mode: "+p.modeTabLabel(p.modeFilter), false)
	}
	if !p.det.known() {
		return nil
	}
	row := p.det.noun()
	patchNoun := func(prop, val, msg, action string) []page.Effect {
		p.pendingMsg = msg
		return []page.Effect{page.Patch{Ref: domain.Ref{Kind: "noun", ID: p.kind}, Props: map[string]any{prop: val}, Status: true, Action: action}}
	}
	switch in.Name {
	case "edit_icon":
		return []page.Effect{page.Prompt{Title: "Icon for " + row.plural, Hint: "Enter a symbol or glyph (e.g. ▸, ⎇, ◈, ✦) · Enter saves · Esc cancels", Initial: row.icon, Arg: "set_icon"}}
	case "set_icon":
		if val := strings.TrimSpace(in.Arg); val == "" {
			return status("Icon cannot be empty", true)
		} else {
			return patchNoun("icon", val, fmt.Sprintf("%s icon -> %s", row.plural, val), "noun.set_icon")
		}
	case "edit_color":
		return p.pickColor()
	case "set_color":
		if col := strings.TrimSpace(in.Arg); col != "" {
			return patchNoun("color", col, fmt.Sprintf("%s color -> %s", row.plural, col), "noun.set_color")
		}
	case "edit_opens_on":
		return []page.Effect{page.Pick{
			Title: "Where enter goes for " + row.plural, Hint: "Space checks/unchecks pages without losing others · Enter saves · Show is last resort",
			Choices: p.data.opensOnChoices(row), Arg: "set_opens_on", Many: true, Selected: strings.Fields(row.opensOn),
		}}
	case "set_opens_on":
		if home := mergeOpensOnChoice(row.opensOn, in.Arg); home != "" {
			return patchNoun(domain.OpensOnProp, home, fmt.Sprintf("%s now opens on %s", row.plural, home), "noun.set_opens_on")
		}
	case "toggle_mode":
		return p.toggleMinorMode()
	case "rebind":
		return p.rebindSelected()
	case "apply_rebind":
		if e, ok := p.selectedAction(); ok {
			if e.hasBinding {
				return p.saying(keybind.Rebind(p.data.allBindings(), e.binding, in.Arg))
			}
			return p.bind(e.actionID, e.title, e.when, p.targetModeForEntry(e), in.Arg)
		}
	case "toggle_binding":
		if e, ok := p.selectedAction(); ok {
			if !e.hasBinding {
				return p.rebindSelected()
			}
			return p.saying(keybind.Toggle(e.binding))
		}
	case "remove_binding":
		e, ok := p.selectedAction()
		if !ok || !e.hasBinding {
			return status("This action has no binding to remove", true)
		}
		if e.binding.BoolProp("builtin") {
			p.pendingMsg = "Disabled built-in binding " + e.key + " (space re-enables)"
			return []page.Effect{page.Patch{Ref: e.binding.Ref(), Props: map[string]any{"enabled": false}, Status: true, Action: "binding.disable"}}
		}
		return []page.Effect{page.Delete{Ref: e.binding.Ref()}, page.Status{Text: "Removed binding " + e.key + " -> " + e.actionID}}
	case "run_action":
		if e, ok := p.selectedAction(); ok {
			return []page.Effect{page.Ask{Action: e.actionID}}
		}
	case "add_binding":
		return []page.Effect{page.Pick{Title: "Bind an action for " + row.plural, Hint: "Pick an action to give it a keybinding on " + row.plural, Choices: p.data.bindChoices(p.kind), Arg: "pick_bind_action"}}
	case "pick_bind_action":
		if actID := strings.TrimSpace(in.Arg); actID != "" {
			p.pendingAct = actID
			return []page.Effect{page.Prompt{Title: "Key for " + actID, Hint: fmt.Sprintf("Will bind in %s mode · Enter saves", p.targetModeForEntry(actionEntry{actionID: actID})), Arg: "create_binding"}}
		}
	case "create_binding":
		actID, key := strings.TrimSpace(p.pendingAct), strings.TrimSpace(in.Arg)
		p.pendingAct = ""
		if key != "" && actID != "" {
			return p.bind(actID, p.data.actionLabel(actID), "", p.targetModeForEntry(actionEntry{actionID: actID}), key)
		}
	case "add_wish":
		return []page.Effect{page.Prompt{
			Title: "Missing action for " + row.plural,
			Body:  "Write down an action you wish " + row.plural + " had. It becomes a task under Tailor " + row.plural + " (even when done).",
			Hint:  "Enter saves task · Esc cancels", Arg: "create_wish",
		}}
	case "create_wish":
		if title := strings.TrimSpace(in.Arg); title != "" {
			return []page.Effect{page.Run{Action: "noun.missing_action", Args: map[string]any{"kind": p.kind, "title": title}}}
		}
	}
	return nil
}

func (p *Page) open(s page.Snapshot) []page.Effect {
	if !p.det.known() {
		return nil
	}
	if p.side == sideNouns {
		p.toSide(true)
		return nil
	}
	switch p.stop {
	case stopProps:
		switch p.propIdx {
		case propIcon:
			return p.command(page.Command{Name: "edit_icon"}, s)
		case propColor:
			return p.pickColor()
		case propOpensOn:
			return p.command(page.Command{Name: "edit_opens_on"}, s)
		case propMode:
			return p.toggleMinorMode()
		case propTailor:
			if t, ok := p.det.tailor(); ok {
				return []page.Effect{page.Open{Ref: t.Ref()}}
			}
			return []page.Effect{page.Run{Action: "noun.sync_tailors", Args: map[string]any{}}}
		}
	case stopPages:
		if pages := p.det.pageList(); p.pageIdx >= 0 && p.pageIdx < len(pages) {
			if cid, ok := strings.CutPrefix(pages[p.pageIdx].id, domain.HomeCustomPrefix); ok {
				return []page.Effect{page.Open{Ref: domain.Ref{Kind: "page", ID: cid}}}
			}
			return []page.Effect{page.GoTo{Page: pages[p.pageIdx].id}}
		}
	case stopActions:
		return p.rebindSelected()
	case stopMissing:
		missing := p.det.missingList()
		if idx, _ := p.missingHost.Current(); idx < len(missing) {
			return []page.Effect{page.Open{Ref: missing[idx].rec.Ref()}}
		}
		return p.command(page.Command{Name: "add_wish"}, s)
	}
	return nil
}

func (p *Page) pickColor() []page.Effect {
	row := p.det.noun()
	choices := make([]page.Choice, len(semanticColorList))
	for i, c := range semanticColorList {
		choices[i] = page.Choice{ID: c, Label: "● " + c, Badge: pick(c == row.colorName, "current", "color"), Detail: "Apply " + c + " to " + row.plural, Color: c}
	}
	return []page.Effect{page.Pick{Title: "Color for " + row.plural, Hint: page.JoinHints(page.Hint("applies semantic color", "Enter"), page.Hint("filter", "/")), Choices: choices, Arg: "set_color"}}
}

func mergeOpensOnChoice(existing, raw string) string {
	tokens := strings.FieldsFunc(strings.TrimSpace(raw), func(r rune) bool { return r == ',' || r == ' ' || r == '\t' })
	chosen, seen := map[string]bool{}, map[string]bool{}
	for _, tok := range tokens {
		if tok != "" {
			chosen[tok] = true
		}
	}
	if len(chosen) > 1 {
		delete(chosen, domain.HomeShow)
	}
	var out []string
	for _, tok := range append(strings.Fields(existing), tokens...) {
		if chosen[tok] && !seen[tok] {
			seen[tok] = true
			out = append(out, tok)
		}
	}
	return cmp.Or(strings.Join(out, " "), domain.HomeShow)
}

func (p *Page) toggleMinorMode() []page.Effect {
	row := p.det.noun()
	modeID := cmp.Or(row.minorMode, "minor."+p.kind)
	if m, ok := p.det.mode(); ok {
		return []page.Effect{page.Run{Action: "ui.minor_mode.toggle", Args: map[string]any{"mode": m.ID}}}
	}
	p.pendingMsg = "Created & enabled " + modeID
	return []page.Effect{
		page.Run{Action: "record.create", Args: map[string]any{
			"kind": "mode", "id": modeID, "title": row.plural + " Mode",
			"props": map[string]any{"targetKind": p.kind, "enabled": true, "priority": 60, "description": "Minor mode for " + row.plural},
		}},
		page.Patch{Ref: domain.Ref{Kind: "noun", ID: p.kind}, Props: map[string]any{"minorMode": modeID}, Status: true, Action: "noun.set_mode"},
	}
}

func (p *Page) selectedAction() (actionEntry, bool) {
	if p.actSort != p.sortMode || p.actMode != p.modeFilter {
		p.actSort, p.actMode = p.sortMode, p.modeFilter
		p.actionsHost.Reset()
		p.actionsHost.Refresh(nil)
	}
	acts := p.shownActions()
	if len(acts) == 0 {
		return actionEntry{}, false
	}
	i, _ := p.actionsHost.Current()
	return acts[min(i, len(acts)-1)], true
}

const defaultRebindExampleKey = "ctrl+r"

func (p *Page) rebindSelected() []page.Effect {
	e, ok := p.selectedAction()
	if !ok {
		return p.command(page.Command{Name: "add_binding"}, nil)
	}
	return []page.Effect{page.Prompt{
		Title: "Key for " + e.title + " (" + e.actionID + ")", Initial: e.key, Arg: "apply_rebind",
		Hint: page.JoinHints("Mode: "+p.targetModeForEntry(e), "e.g. s, g t, "+defaultRebindExampleKey, "empty disables", page.Hint("saves", "Enter")),
	}}
}

func (p *Page) targetModeForEntry(e actionEntry) string {
	if e.hasBinding && e.mode != "" {
		return e.mode
	}
	own := cmp.Or(p.det.noun().minorMode, "minor."+p.kind)
	return cmp.Or(map[string]string{modeNormal: "normal", modeInsert: "insert", modeFilter: "picker", modeOwn: own}[p.modeFilter], e.mode, own)
}

func (p *Page) bind(actionID, label, when, mode, key string) []page.Effect {
	if when == "" && strings.HasPrefix(mode, "minor.") {
		when = "focusedKind==" + p.kind
	}
	return p.saying(keybind.Bind(p.data.allBindings(), page.Action{ID: actionID, Title: label, Mode: mode, When: when}, key))
}

func (p *Page) saying(said string, out []page.Effect) []page.Effect {
	if said != "" {
		p.pendingMsg = said
	}
	return out
}
