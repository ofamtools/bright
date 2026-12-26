package nouns

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
)

func (p *Page) pickColor() []page.Effect {
	row := p.det.noun()
	choices := make([]page.Choice, 0, len(semanticColors()))
	for _, c := range semanticColors() {
		badge := "color"
		if c == row.colorName {
			badge = "current"
		}
		choices = append(choices, page.Choice{
			ID: c, Label: "● " + c, Badge: badge, Detail: "Apply " + c + " to " + row.plural, Color: c,
		})
	}
	return []page.Effect{page.Pick{
		Title:   "Color for " + row.plural,
		Hint:    "Enter applies semantic color · / filter",
		Choices: choices,
		Arg:     "set_color",
	}}
}

func (p *Page) pickOpensOn() []page.Effect {
	row := p.det.noun()
	current := strings.Fields(row.opensOn)
	var choices []page.Choice
	add := func(id, label, detail, color string) {
		badge := id
		if slices.Contains(current, id) {
			badge = "current"
		}
		choices = append(choices, page.Choice{ID: id, Label: label, Detail: detail, Badge: badge, Color: color})
	}
	for _, pt := range p.data.pageTargets() {
		add(pt.ID, cmp.Or(pt.Icon, "◈")+" "+pt.Label, "Open "+row.plural+" focused on "+pt.Label, cmp.Or(pt.Color, "cyan"))
	}
	for _, cp := range p.data.customPageList() {
		id := domain.HomeCustomPrefix + cp.ID
		add(id, "▤ "+cmp.Or(cp.Title(), cp.ID), "Open on custom page "+cp.ID, "violet")
	}
	add(domain.HomeSelf, "▤ Self", "Record is a page — open it directly", "violet")
	add(domain.HomeSource, "↗ Source record", "Follow the record this one summarizes", "sky")
	add(domain.HomeShow, "◇ Show page (last resort)", "Fall back to the generic record page", "amber")
	return []page.Effect{page.Pick{
		Title:    "Where enter goes for " + row.plural,
		Hint:     "Space checks/unchecks pages without losing others · Enter saves · Show is last resort",
		Choices:  choices,
		Arg:      "set_opens_on",
		Many:     true,
		Selected: current,
	}}
}

// mergeOpensOnChoice parses comma- or space-separated home IDs returned from the multi-picker
// or command, keeping existing home order first so other configured homes are never lost.
func mergeOpensOnChoice(existing, raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return domain.HomeShow
	}
	tokens := strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' })
	if len(tokens) == 0 {
		return domain.HomeShow
	}
	chosen := map[string]bool{}
	for _, tok := range tokens {
		if tok != "" {
			chosen[tok] = true
		}
	}
	// If concrete pages are selected alongside "show", drop "show" because show is the last resort.
	if len(chosen) > 1 {
		delete(chosen, domain.HomeShow)
	}
	var out []string
	seen := map[string]bool{}
	for _, prev := range strings.Fields(existing) {
		if chosen[prev] && !seen[prev] {
			seen[prev] = true
			out = append(out, prev)
		}
	}
	for _, tok := range tokens {
		if chosen[tok] && !seen[tok] {
			seen[tok] = true
			out = append(out, tok)
		}
	}
	if len(out) == 0 {
		return domain.HomeShow
	}
	return strings.Join(out, " ")
}

func (p *Page) toggleMinorMode() []page.Effect {
	row := p.det.noun()
	modeID := cmp.Or(row.minorMode, "minor."+p.kind)
	if m, ok := p.det.mode(); ok {
		return []page.Effect{page.Run{Action: "ui.minor_mode.toggle", Args: map[string]any{"mode": m.ID}}}
	}
	// Create the minor mode record with its exact ID and attach it to the noun.
	p.pendingStatus = "Created & enabled " + modeID
	return []page.Effect{
		page.Run{
			Action: "record.create",
			Args: map[string]any{
				"kind":  "mode",
				"id":    modeID,
				"title": row.plural + " Mode",
				"props": map[string]any{
					"targetKind":  p.kind,
					"enabled":     true,
					"priority":    60,
					"description": "Minor mode for " + row.plural,
				},
			},
		},
		page.Patch{Ref: domain.Ref{Kind: "noun", ID: p.kind}, Props: map[string]any{"minorMode": modeID}, Status: true, Action: "noun.set_mode"},
	}
}

func (p *Page) selectedAction() (actionEntry, bool) {
	acts := p.shownActions()
	if len(acts) == 0 {
		return actionEntry{}, false
	}
	return acts[p.actions.At(len(acts))], true
}

func (p *Page) rebindSelected() []page.Effect {
	e, ok := p.selectedAction()
	if !ok {
		return p.pickActionToBind()
	}
	mode := p.targetModeForEntry(e)
	hint := fmt.Sprintf("Mode: %s · e.g. s, g t, ctrl+r · empty disables · Enter saves", mode)
	return []page.Effect{page.Prompt{
		Title:   "Key for " + e.title + " (" + e.actionID + ")",
		Hint:    hint,
		Initial: e.key,
		Arg:     "apply_rebind",
	}}
}

func (p *Page) targetModeForEntry(e actionEntry) string {
	if e.hasBinding && e.mode != "" {
		return e.mode
	}
	switch p.modeFilter {
	case modeNormal:
		return "normal"
	case modeInsert:
		return "insert"
	case modeFilter:
		return "picker"
	case modeOwn:
		return cmp.Or(p.det.noun().minorMode, "minor."+p.kind)
	default:
		return cmp.Or(e.mode, p.det.noun().minorMode, "minor."+p.kind)
	}
}

func (p *Page) applyRebind(rawKey string) []page.Effect {
	e, ok := p.selectedAction()
	if !ok {
		return nil
	}
	key := strings.TrimSpace(rawKey)
	if e.hasBinding {
		if key == "" {
			p.pendingStatus = "Disabled binding for " + e.actionID
			return []page.Effect{
				page.Patch{Ref: e.binding.Ref(), Props: map[string]any{"enabled": false}, Status: true, Action: "binding.disable"},
			}
		}
		if clash, hasClash := p.data.findKeyConflict(e.mode, key, e.binding.ID); hasClash {
			return []page.Effect{page.Status{
				Text:  fmt.Sprintf("Key %q is already bound to %s in %s — unbind it first or pick another key", key, cmp.Or(clash.StringProp("action"), clash.ID), e.mode),
				IsErr: true,
			}}
		}
		p.pendingStatus = fmt.Sprintf("Bound %s -> %s (%s)", key, e.actionID, e.mode)
		return []page.Effect{
			page.Patch{Ref: e.binding.Ref(), Props: map[string]any{"key": key, "enabled": true}, Status: true, Action: "binding.rebind"},
		}
	}
	if key == "" {
		return nil
	}
	mode := p.targetModeForEntry(e)
	if clash, hasClash := p.data.findKeyConflict(mode, key, ""); hasClash {
		return []page.Effect{page.Status{
			Text:  fmt.Sprintf("Key %q is already bound to %s in %s — unbind it first or pick another key", key, cmp.Or(clash.StringProp("action"), clash.ID), mode),
			IsErr: true,
		}}
	}
	prio := 10
	if strings.HasPrefix(mode, "minor.") {
		prio = 60
	}
	when := e.when
	if when == "" && strings.HasPrefix(mode, "minor.") {
		when = "focusedKind==" + p.kind
	}
	p.pendingStatus = fmt.Sprintf("Bound %s -> %s (%s)", key, e.actionID, mode)
	return []page.Effect{
		page.Create{
			Kind: "binding",
			Props: map[string]any{
				"key":      key,
				"mode":     mode,
				"action":   e.actionID,
				"label":    e.title,
				"when":     when,
				"priority": prio,
				"enabled":  true,
			},
		},
	}
}

func (p *Page) toggleSelectedBinding() []page.Effect {
	e, ok := p.selectedAction()
	if !ok {
		return nil
	}
	if !e.hasBinding {
		return p.rebindSelected()
	}
	next := !e.enabled
	if next {
		if clash, hasClash := p.data.findKeyConflict(e.mode, e.key, e.binding.ID); hasClash {
			return []page.Effect{page.Status{
				Text:  fmt.Sprintf("Cannot enable: key %q is already bound to %s in %s", e.key, cmp.Or(clash.StringProp("action"), clash.ID), e.mode),
				IsErr: true,
			}}
		}
	}
	state := "off"
	if next {
		state = "on"
	}
	p.pendingStatus = fmt.Sprintf("Binding %s (%s) -> %s", e.key, e.actionID, state)
	return []page.Effect{
		page.Patch{Ref: e.binding.Ref(), Props: map[string]any{"enabled": next}, Status: true, Action: "binding.toggle"},
	}
}

func (p *Page) removeSelectedBinding() []page.Effect {
	e, ok := p.selectedAction()
	if !ok || !e.hasBinding {
		return []page.Effect{page.Status{Text: "This action has no binding to remove", IsErr: true}}
	}
	if e.binding.BoolProp("builtin") {
		p.pendingStatus = "Disabled built-in binding " + e.key + " (space re-enables)"
		return []page.Effect{
			page.Patch{Ref: e.binding.Ref(), Props: map[string]any{"enabled": false}, Status: true, Action: "binding.disable"},
		}
	}
	return []page.Effect{
		page.Delete{Ref: e.binding.Ref()},
		page.Status{Text: "Removed binding " + e.key + " -> " + e.actionID},
	}
}

func (p *Page) runSelectedAction() []page.Effect {
	e, ok := p.selectedAction()
	if !ok {
		return nil
	}
	return []page.Effect{page.Ask{Action: e.actionID}}
}

func (p *Page) pickActionToBind() []page.Effect {
	row := p.det.noun()
	var choices []page.Choice
	for _, a := range p.data.catalogActions() {
		col := "cyan"
		if a.Noun == p.kind {
			col = "emerald"
		}
		choices = append(choices, page.Choice{
			ID: a.ID, Label: cmp.Or(a.Title, a.ID), Detail: a.ID + " · " + a.Description, Badge: a.Mode, Color: col,
		})
	}
	return []page.Effect{page.Pick{
		Title:   "Bind an action for " + row.plural,
		Hint:    "Pick an action to give it a keybinding on " + row.plural,
		Choices: choices,
		Arg:     "pick_bind_action",
	}}
}

func (p *Page) promptKeyForAction(actionID string) []page.Effect {
	actionID = strings.TrimSpace(actionID)
	if actionID == "" {
		return nil
	}
	p.pendingAction = actionID
	mode := p.targetModeForEntry(actionEntry{actionID: actionID})
	return []page.Effect{page.Prompt{
		Title: "Key for " + actionID,
		Hint:  fmt.Sprintf("Will bind in %s mode · Enter saves", mode),
		Arg:   "create_binding",
	}}
}

func (p *Page) applyCreateBinding(raw string) []page.Effect {
	actID := strings.TrimSpace(p.pendingAction)
	p.pendingAction = ""
	key := strings.TrimSpace(raw)
	if key == "" || actID == "" {
		return nil
	}
	mode := p.targetModeForEntry(actionEntry{actionID: actID})
	if clash, hasClash := p.data.findKeyConflict(mode, key, ""); hasClash {
		return []page.Effect{page.Status{
			Text:  fmt.Sprintf("Key %q is already bound to %s in %s — unbind it first or pick another key", key, cmp.Or(clash.StringProp("action"), clash.ID), mode),
			IsErr: true,
		}}
	}
	prio := 10
	when := ""
	if strings.HasPrefix(mode, "minor.") {
		prio = 60
		when = "focusedKind==" + p.kind
	}
	label := actID
	if spec, has := p.data.actionSpec(actID); has {
		label = cmp.Or(spec.ShortLabel, spec.Title, actID)
	}
	p.pendingStatus = fmt.Sprintf("Bound %s -> %s (%s)", key, actID, mode)
	return []page.Effect{
		page.Create{
			Kind: "binding",
			Props: map[string]any{
				"key":      key,
				"mode":     mode,
				"action":   actID,
				"label":    label,
				"when":     when,
				"priority": prio,
				"enabled":  true,
			},
		},
	}
}
