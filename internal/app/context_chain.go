package app

import (
	"context"
	"maps"
	"slices"
	"sort"
	"strings"

	"bright/internal/catalog"
	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/page"
)

// overlayActionItem pairs a catalog action with its ContextChain scope and live configured key.
type overlayActionItem struct {
	spec  catalog.ActionSpec
	scope keymap.Scope
	key   string
}

// helpBindingItem pairs a live keybinding (from keymap or the active page) with its ContextChain scope.
type helpBindingItem struct {
	binding keymap.Binding
	scope   keymap.Scope
}

// liveActionKeys resolves the actual configured key for every action ID from the live keymap
// (respecting user overrides, custom bindings, and disabled/cleared bindings — never falling back
// to stale static DefaultKey when a binding has been removed or disabled).
func (a *App) liveActionKeys(evalFacts domain.Facts) map[string]string {
	keys := map[string]string{}
	record := func(bindings []keymap.Binding) {
		// Pass 1: prefer bindings without static args (the primary key for the action).
		for _, b := range bindings {
			if b.Action == "" || b.Key == "" || len(b.Args) > 0 {
				continue
			}
			if _, ok := keys[b.Action]; !ok {
				keys[b.Action] = b.Key
			}
		}
		// Pass 2: fill in actions whose bindings carry static args (e.g. task.fold z a).
		for _, b := range bindings {
			if b.Action == "" || b.Key == "" {
				continue
			}
			if _, ok := keys[b.Action]; !ok {
				keys[b.Action] = b.Key
			}
		}
	}

	activeFacts := evalFacts
	activeFacts.OverlayOpen = false
	activeFacts.OverlayKind = ""
	if activeFacts.MajorMode == "insert" || activeFacts.MajorMode == "picker" || activeFacts.MajorMode == "" {
		activeFacts.MajorMode = "normal"
	}
	record(a.keymap.ActiveBindings(activeFacts))
	record(a.keymap.AllBindings())
	return keys
}

func (a *App) overlayActionItems(facts domain.Facts) []overlayActionItem {
	allSpecs := a.dispatcher.AllActionSpecs(context.Background())
	query := a.ui.overlayBuf.String()
	isActions := a.ui.currentOverlay() == overlayActions

	evalFacts := facts
	ownModes := slices.Clone(facts.MinorModes)
	var parentModes [][]string
	if dot, ok := a.ui.dots.Focused(); ok {
		ownModes = a.minorModes(dot.Kind, true)
		evalFacts.FocusedKind = dot.Kind
		evalFacts.HasFocus = true
		evalFacts.MinorModes = ownModes
	} else if rec, ok := a.focusedRecord(); ok {
		for _, parent := range a.parentsOf(rec) {
			if pm := a.minorModes(parent.Kind, true); len(pm) > 0 {
				parentModes = append(parentModes, pm)
			}
		}
	}

	liveKeys := a.liveActionKeys(evalFacts)
	showGlobal := a.settingBool("ui.actions_show_global", true)
	groupByScope := a.settingBool("ui.actions_group_by_scope", true)

	if !groupByScope {
		if !isActions {
			raw := make([]overlayActionItem, len(allSpecs))
			for i, sp := range allSpecs {
				raw[i] = overlayActionItem{spec: sp, scope: keymap.ScopeOther, key: liveKeys[sp.ID]}
			}
			return filterActionEntriesWithMode(raw, a.activeModalFilterMode(), query)
		}
		allModes := slices.Clone(ownModes)
		for _, pm := range parentModes {
			allModes = append(allModes, pm...)
		}
		facts.MinorModes = allModes
		var raw []overlayActionItem
		for _, sp := range allSpecs {
			if facts.HasMinorMode(sp.Mode) {
				raw = append(raw, overlayActionItem{spec: sp, scope: keymap.ScopeNoun, key: liveKeys[sp.ID]})
			} else if sp.Mode == "normal" {
				if keymap.IsPageScopedWhen(sp.When) {
					if keymap.EvalWhen(sp.When, evalFacts) {
						raw = append(raw, overlayActionItem{spec: sp, scope: keymap.ScopePage, key: liveKeys[sp.ID]})
					}
				} else if showGlobal {
					raw = append(raw, overlayActionItem{spec: sp, scope: keymap.ScopeGlobal, key: liveKeys[sp.ID]})
				}
			}
		}
		return filterActionEntriesWithMode(raw, a.activeModalFilterMode(), query)
	}

	type ranked struct {
		item    overlayActionItem
		subrank int
		bound   bool
	}
	var candidates []ranked
	for _, sp := range allSpecs {
		liveKey := liveKeys[sp.ID]
		bound := liveKey != ""

		if slices.Contains(ownModes, sp.Mode) {
			candidates = append(candidates, ranked{
				item:    overlayActionItem{spec: sp, scope: keymap.ScopeNoun, key: liveKey},
				subrank: 0,
				bound:   bound,
			})
			continue
		}
		if idx := slices.IndexFunc(parentModes, func(pm []string) bool { return slices.Contains(pm, sp.Mode) }); idx >= 0 {
			candidates = append(candidates, ranked{
				item:    overlayActionItem{spec: sp, scope: keymap.ScopeNoun, key: liveKey},
				subrank: 1 + idx,
				bound:   bound,
			})
			continue
		}
		if sp.Mode == "normal" && (sp.When == "" || keymap.EvalWhen(sp.When, evalFacts)) {
			if keymap.IsPageScopedWhen(sp.When) {
				candidates = append(candidates, ranked{
					item:  overlayActionItem{spec: sp, scope: keymap.ScopePage, key: liveKey},
					bound: bound,
				})
				continue
			}
			if !isActions || showGlobal {
				candidates = append(candidates, ranked{
					item:  overlayActionItem{spec: sp, scope: keymap.ScopeGlobal, key: liveKey},
					bound: bound,
				})
				continue
			}
		}
		if !isActions {
			// Command Palette (`:`) preserves 100% catalog parity under OTHER.
			candidates = append(candidates, ranked{
				item:  overlayActionItem{spec: sp, scope: keymap.ScopeOther, key: liveKey},
				bound: bound,
			})
		}
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].item.scope != candidates[j].item.scope {
			return candidates[i].item.scope < candidates[j].item.scope
		}
		if candidates[i].subrank != candidates[j].subrank {
			return candidates[i].subrank < candidates[j].subrank
		}
		if candidates[i].bound != candidates[j].bound {
			return candidates[i].bound
		}
		return false
	})

	ordered := make([]overlayActionItem, len(candidates))
	for i, c := range candidates {
		ordered[i] = c.item
	}
	return filterActionEntriesWithMode(ordered, a.activeModalFilterMode(), query)
}

func (a *App) overlayActionsList(facts domain.Facts) []catalog.ActionSpec {
	items := a.overlayActionItems(facts)
	out := make([]catalog.ActionSpec, len(items))
	for i, it := range items {
		out[i] = it.spec
	}
	return out
}

// activePageHelpBindings converts the current page's live page.Keys into Binding rows
// so `?` Help shows page-local keys right under THIS PAGE.
func (a *App) activePageHelpBindings(pageName string) []keymap.Binding {
	f, ok := a.hostedFacts()
	if !ok {
		return nil
	}
	guards := a.keyGuards()
	maps.Copy(guards, f.Extra)
	keys := a.hosted.activeKeys(pageID(pageName), "normal", guards)
	var out []keymap.Binding
	for _, k := range keys {
		action, label := describePageKey(k)
		if label == "" {
			continue
		}
		out = append(out, keymap.Binding{
			ID:     "page." + pageName + "." + k.Name,
			Key:    k.Name,
			Mode:   "page." + pageName,
			Action: action,
			Label:  label,
			When:   k.When,
		})
	}
	return out
}

func describePageKey(k page.Key) (action, label string) {
	switch in := k.Intent.(type) {
	case page.Command:
		if in.Name == "bound" && in.Arg != "" {
			return in.Arg, strings.ReplaceAll(in.Arg, "_", " ")
		}
		name := strings.ReplaceAll(in.Name, "_", " ")
		if in.Arg != "" {
			return "page." + in.Name, name + " (" + strings.ReplaceAll(in.Arg, "_", " ") + ")"
		}
		return "page." + in.Name, name
	case page.Window:
		return "page.window", "switch pane"
	case page.Search:
		return "page.search", "search " + strings.ReplaceAll(in.Op, "_", " ")
	default:
		return "", ""
	}
}

// helpEntries returns every binding for the `?` Help overlay ordered by ContextChain:
// THIS NOUN -> THIS PAGE (keymap page bindings + page-local keys) -> GLOBAL -> OTHER (other modes).
func (a *App) helpEntries(facts domain.Facts) []helpBindingItem {
	baseFacts := facts
	baseFacts.OverlayOpen = false
	baseFacts.OverlayKind = ""
	if baseFacts.MajorMode == "" || baseFacts.MajorMode == "picker" || baseFacts.MajorMode == "insert" {
		baseFacts.MajorMode = "normal"
	}

	var nounRows, pageRows, globalRows, globalMotions, otherRows []helpBindingItem
	seenPageKey := map[string]bool{}

	for _, b := range a.keymap.ActiveBindings(baseFacts) {
		sc := keymap.BindingScope(b)
		switch sc {
		case keymap.ScopeNoun:
			nounRows = append(nounRows, helpBindingItem{binding: b, scope: keymap.ScopeNoun})
		case keymap.ScopePage:
			seenPageKey[b.Key] = true
			pageRows = append(pageRows, helpBindingItem{binding: b, scope: keymap.ScopePage})
		case keymap.ScopeGlobal:
			if b.Action == "ui.motion" {
				globalMotions = append(globalMotions, helpBindingItem{binding: b, scope: keymap.ScopeGlobal})
			} else {
				globalRows = append(globalRows, helpBindingItem{binding: b, scope: keymap.ScopeGlobal})
			}
		default:
			otherRows = append(otherRows, helpBindingItem{binding: b, scope: keymap.ScopeOther})
		}
	}

	for _, pb := range a.activePageHelpBindings(baseFacts.Page) {
		if seenPageKey[pb.Key] {
			continue
		}
		seenPageKey[pb.Key] = true
		pageRows = append(pageRows, helpBindingItem{binding: pb, scope: keymap.ScopePage})
	}

	// Include other editing/picker/overlay modes under OTHER for completeness.
	modes := map[string]bool{baseFacts.MajorMode: true, "global": true, "": true}
	otherFacts := facts
	otherFacts.OverlayOpen = true
	otherFacts.OverlayKind = string(a.ui.currentOverlay())
	for _, b := range a.keymap.AllBindings() {
		if modes[b.Mode] || strings.HasPrefix(b.Mode, "minor.") {
			continue
		}
		modes[b.Mode] = true
		otherFacts.MajorMode = b.Mode
		for _, row := range a.keymap.ActiveBindings(otherFacts) {
			if row.Mode == b.Mode {
				otherRows = append(otherRows, helpBindingItem{binding: row, scope: keymap.ScopeOther})
			}
		}
	}

	out := make([]helpBindingItem, 0, len(nounRows)+len(pageRows)+len(globalRows)+len(globalMotions)+len(otherRows))
	out = append(out, nounRows...)
	out = append(out, pageRows...)
	out = append(out, globalRows...)
	out = append(out, globalMotions...)
	out = append(out, otherRows...)
	return out
}

// helpBindings returns the flat Binding list for `?` Help motions/scroll sizing.
func (a *App) helpBindings(facts domain.Facts) []keymap.Binding {
	entries := a.helpEntries(facts)
	out := make([]keymap.Binding, len(entries))
	for i, e := range entries {
		out[i] = e.binding
	}
	return out
}

// inspectorTopActions returns live bindings for the Inspector's TOP ACTIONS section
// ordered by ContextChain: this noun -> this page -> core global record actions.
func (a *App) inspectorTopActions(inspFacts domain.Facts, recKind string) []keymap.Binding {
	active := a.hintBindings(inspFacts)
	var nounRows, pageRows, globalRows []keymap.Binding
	for _, b := range active {
		switch keymap.BindingScope(b) {
		case keymap.ScopeNoun:
			nounRows = append(nounRows, b)
		case keymap.ScopePage:
			pageRows = append(pageRows, b)
		case keymap.ScopeGlobal:
			if b.Action == "record.set" || b.Action == "record.delete" || b.Action == "record.toggle_star" || b.Action == "project.capture" {
				if b.Action == "project.capture" {
					b.Label = addToProjectLabel(recKind)
				}
				globalRows = append(globalRows, b)
			}
		}
	}
	out := make([]keymap.Binding, 0, len(nounRows)+len(pageRows)+len(globalRows))
	out = append(out, nounRows...)
	out = append(out, pageRows...)
	out = append(out, globalRows...)
	return out
}
