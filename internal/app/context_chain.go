package app

import (
	"context"
	"maps"
	"slices"
	"sort"
	"strings"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
)

func actionPrefix(id string) string {
	if p, _, ok := strings.Cut(id, "."); ok && p != "" {
		return p
	}
	return id
}

func sortHelpGroup(rows []helpBindingItem, byMode bool) {
	sort.SliceStable(rows, func(i, j int) bool {
		bi, bj := rows[i].binding, rows[j].binding
		if byMode && bi.Mode != bj.Mode {
			return bi.Mode < bj.Mode
		}
		pi, pj := actionPrefix(bi.Action), actionPrefix(bj.Action)
		if pi != pj {
			return pi < pj
		}
		mi, mj := bi.Action == "ui.motion", bj.Action == "ui.motion"
		if mi != mj {
			return !mi
		}
		if bi.Action != bj.Action {
			return bi.Action < bj.Action
		}
		return bi.Key < bj.Key
	})
}

func sortBindingsByPrefix(rows []keymap.Binding) {
	sort.SliceStable(rows, func(i, j int) bool {
		pi, pj := actionPrefix(rows[i].Action), actionPrefix(rows[j].Action)
		if pi != pj {
			return pi < pj
		}
		if rows[i].Action != rows[j].Action {
			return rows[i].Action < rows[j].Action
		}
		return rows[i].Key < rows[j].Key
	})
}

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
	query := a.ui.overlayBuffer().String()
	isActions := a.ui.currentOverlay() == overlayActions

	evalFacts := facts
	ownModes := slices.Clone(facts.MinorModes)
	var parentModes [][]string
	if dot, ok := a.dots.Focused(); ok {
		target, targetOK := a.dotActionTarget()
		evalFacts.FocusedKind = dot.Kind
		evalFacts.FocusedID = dot.Ref.ID
		evalFacts.FocusedProps = nonEmptyProps(target, targetOK)
		evalFacts.HasFocus = true
		evalFacts.Extra = a.ui.withPlace(evalFacts.Extra, target, nil)
		ownModes = a.ui.minorModesForFacts(evalFacts)
		evalFacts.MinorModes = ownModes
	} else if rec, ok := a.focusedRecord(); ok {
		for _, parent := range a.parentsOf(rec) {
			if pm := a.minorModesOf(parent); len(pm) > 0 {
				parentModes = append(parentModes, pm)
			}
		}
	}

	liveKeys := a.liveActionKeys(evalFacts)
	showGlobal := a.ui.settingBool("ui.actions_show_global", true)
	showRelated := a.ui.settingBool("ui.actions_show_related", true)
	groupByScope := a.ui.settingBool("ui.actions_group_by_scope", true)
	paletteContextual := a.ui.settingBool("ui.palette_contextual", false)

	// Command Palette (`:`) defaults to a flat, non-contextual global catalog list
	// so every command is searchable and runnable regardless of focus/page.
	if !isActions && (!groupByScope || !paletteContextual) {
		raw := make([]overlayActionItem, len(allSpecs))
		for i, sp := range allSpecs {
			raw[i] = overlayActionItem{spec: sp, scope: keymap.ScopeOther, key: liveKeys[sp.ID]}
		}
		sort.SliceStable(raw, func(i, j int) bool {
			return raw[i].spec.ID < raw[j].spec.ID
		})
		return filterActionEntriesWithMode(raw, a.search.filterModeFor("*"), query)
	}

	hasFocusedRecord := evalFacts.HasFocus && evalFacts.FocusedKind != ""
	isDirectRecordAction := func(sp catalog.ActionSpec) bool {
		return hasFocusedRecord && (sp.Noun == "record" || sp.Noun == "relation") && (sp.When == "" || keymap.EvalWhen(sp.When, evalFacts))
	}

	if !groupByScope {
		var parentFlat []string
		if showRelated {
			for _, pm := range parentModes {
				parentFlat = append(parentFlat, pm...)
			}
		}
		var raw []overlayActionItem
		for _, sp := range allSpecs {
			if slices.Contains(ownModes, sp.Mode) || isDirectRecordAction(sp) {
				raw = append(raw, overlayActionItem{spec: sp, scope: keymap.ScopeNoun, key: liveKeys[sp.ID]})
			} else if showRelated && slices.Contains(parentFlat, sp.Mode) {
				raw = append(raw, overlayActionItem{spec: sp, scope: keymap.ScopeRelated, key: liveKeys[sp.ID]})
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
		return filterActionEntriesWithMode(raw, a.search.filterModeFor("*"), query)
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

		if idx := slices.Index(ownModes, sp.Mode); idx >= 0 {
			candidates = append(candidates, ranked{
				item:    overlayActionItem{spec: sp, scope: keymap.ScopeNoun, key: liveKey},
				subrank: idx,
				bound:   bound,
			})
			continue
		}
		if isDirectRecordAction(sp) {
			candidates = append(candidates, ranked{
				item:    overlayActionItem{spec: sp, scope: keymap.ScopeNoun, key: liveKey},
				subrank: len(ownModes),
				bound:   bound,
			})
			continue
		}
		if showRelated {
			if idx := slices.IndexFunc(parentModes, func(pm []string) bool { return slices.Contains(pm, sp.Mode) }); idx >= 0 {
				candidates = append(candidates, ranked{
					item:    overlayActionItem{spec: sp, scope: keymap.ScopeRelated, key: liveKey},
					subrank: idx,
					bound:   bound,
				})
				continue
			}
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

	type groupKey struct {
		scope   keymap.Scope
		subrank int
		prefix  string
	}
	prefixHasBound := map[groupKey]bool{}
	for _, c := range candidates {
		if c.bound {
			prefixHasBound[groupKey{scope: c.item.scope, subrank: c.subrank, prefix: actionPrefix(c.item.spec.ID)}] = true
		}
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].item.scope != candidates[j].item.scope {
			return candidates[i].item.scope < candidates[j].item.scope
		}
		if candidates[i].subrank != candidates[j].subrank {
			return candidates[i].subrank < candidates[j].subrank
		}
		pi, pj := actionPrefix(candidates[i].item.spec.ID), actionPrefix(candidates[j].item.spec.ID)
		if pi != pj {
			bi := prefixHasBound[groupKey{scope: candidates[i].item.scope, subrank: candidates[i].subrank, prefix: pi}]
			bj := prefixHasBound[groupKey{scope: candidates[j].item.scope, subrank: candidates[j].subrank, prefix: pj}]
			if bi != bj {
				return bi
			}
			return pi < pj
		}
		if candidates[i].bound != candidates[j].bound {
			return candidates[i].bound
		}
		mi, mj := candidates[i].item.spec.ID == "ui.motion", candidates[j].item.spec.ID == "ui.motion"
		if mi != mj {
			return !mi
		}
		return candidates[i].item.spec.ID < candidates[j].item.spec.ID
	})

	ordered := make([]overlayActionItem, len(candidates))
	for i, c := range candidates {
		ordered[i] = c.item
	}
	return filterActionEntriesInPlace(ordered, a.search.filterModeFor("*"), query)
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
	guards := a.ui.keyGuards()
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

	var nounRows, pageRows, globalRows, otherRows []helpBindingItem
	seenPageKey := map[string]bool{}
	pageKeys := a.activePageHelpBindings(baseFacts.Page)
	pageTaken := map[string]bool{}
	for _, pb := range pageKeys {
		if !a.keymap.HasCustomMatch(pb.Key, baseFacts) {
			pageTaken[pb.Key] = true
		}
	}

	for _, b := range a.keymap.ActiveBindings(baseFacts) {
		if pageTaken[b.Key] && !a.keymap.HasCustomMatch(b.Key, baseFacts) {
			continue
		}
		sc := keymap.BindingScope(b)
		switch sc {
		case keymap.ScopeNoun:
			nounRows = append(nounRows, helpBindingItem{binding: b, scope: keymap.ScopeNoun})
		case keymap.ScopePage:
			seenPageKey[b.Key] = true
			pageRows = append(pageRows, helpBindingItem{binding: b, scope: keymap.ScopePage})
		case keymap.ScopeGlobal:
			globalRows = append(globalRows, helpBindingItem{binding: b, scope: keymap.ScopeGlobal})
		default:
			otherRows = append(otherRows, helpBindingItem{binding: b, scope: keymap.ScopeOther})
		}
	}

	for _, pb := range pageKeys {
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

	sortHelpGroup(nounRows, false)
	sortHelpGroup(pageRows, false)
	sortHelpGroup(globalRows, false)
	sortHelpGroup(otherRows, true)

	out := make([]helpBindingItem, 0, len(nounRows)+len(pageRows)+len(globalRows)+len(otherRows))
	out = append(out, nounRows...)
	out = append(out, pageRows...)
	out = append(out, globalRows...)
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
	sortBindingsByPrefix(nounRows)
	sortBindingsByPrefix(pageRows)
	sortBindingsByPrefix(globalRows)
	out := make([]keymap.Binding, 0, len(nounRows)+len(pageRows)+len(globalRows))
	out = append(out, nounRows...)
	out = append(out, pageRows...)
	out = append(out, globalRows...)
	return out
}
