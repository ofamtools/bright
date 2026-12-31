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

func sortHelpGroup(rows []helpBindingItem, byMode bool) {
	sort.SliceStable(rows, func(i, j int) bool {
		bi, bj := rows[i].binding, rows[j].binding
		if byMode && bi.Mode != bj.Mode {
			return bi.Mode < bj.Mode
		}
		pi, pj := keymap.ActionPrefix(bi.Action), keymap.ActionPrefix(bj.Action)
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
		pi, pj := keymap.ActionPrefix(rows[i].Action), keymap.ActionPrefix(rows[j].Action)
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

// helpBindingItem pairs a live keybinding (from keymap or the active page) with its
// ContextChain scope and resolved mode group identifier.
type helpBindingItem struct {
	binding keymap.Binding
	scope   keymap.Scope
	mode    string
	ring    helpModeRing
}

// factsWithoutOverlay returns facts as they are in normal mode once the overlay is closed.
// The minor modes are asked for again, because some (all of minor.page.*) are off under an
// overlay. The modes that facts already has stay: a page can add its own.
func (a *App) factsWithoutOverlay(facts domain.Facts) domain.Facts {
	facts.OverlayOpen = false
	facts.OverlayKind = ""
	if facts.MajorMode == "" || facts.MajorMode == "picker" || facts.MajorMode == "insert" {
		facts.MajorMode = "normal"
	}
	had := facts.MinorModes
	place := facts
	if place.Page == sideTabsPage { // the list has only its own mode, as in baseFacts
		place.HasFocus, place.FocusedKind, place.FocusedID, place.FocusedProps = false, "", "", nil
	} else if place.MajorMode == "normal" && !place.LiveAttach {
		if here, ok := a.hostedFacts(); ok {
			place.Extra = a.withCycleFacts(place.Extra, here)
			facts.Extra = place.Extra
		}
	}
	facts.MinorModes = a.ui.minorModesForFacts(place)
	facts.AddMinorModes(had...)
	return facts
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

	record(a.keymap.ActiveBindings(a.factsWithoutOverlay(evalFacts)))
	record(a.keymap.AllBindings())
	return keys
}

func (a *App) baseOverlayActionItems(kind overlayKind, facts domain.Facts) []overlayActionItem {
	allSpecs := a.dispatcher.AllActionSpecs(context.Background())
	isActions := kind == overlayActions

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
		return raw
	}

	if !showRelated {
		parentModes = nil
	}
	rows := keymap.ActionContext{
		Facts: evalFacts, OwnModes: ownModes, ParentModes: parentModes,
		Global: showGlobal || !isActions, Others: !isActions, Unguarded: !groupByScope,
	}.Place(allSpecs, liveKeys)
	if groupByScope {
		keymap.SortPlaced(rows)
	}
	items := make([]overlayActionItem, len(rows))
	for i, r := range rows {
		items[i] = overlayActionItem{spec: r.Spec, scope: r.Scope, key: r.Key}
	}
	return items
}

func (a *App) overlayActionItems(facts domain.Facts) []overlayActionItem {
	kind := a.ui.currentOverlay()
	query := a.ui.overlayBuffer().String()
	if pk, ok := a.over.activePickerPage(); ok {
		query = pk.Facts(newPageSnapshot(a)).EditText
	}
	items := a.baseOverlayActionItems(kind, facts)
	if !a.actionsShowScopes(kind) {
		return filterActionEntriesWithMode(items, a.search.filterModeFor("*"), query)
	}
	return filterActionEntriesInPlace(items, a.search.filterModeFor("*"), query)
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
// so `?` Help shows page-local keys right under THIS PAGE. facts are those of the page
// without the overlay: the guards of minor.page.* overrides are judged against them.
func (a *App) activePageHelpBindings(facts domain.Facts) []keymap.Binding {
	pageName := facts.Page
	f, ok := a.hostedFacts()
	if !ok {
		return nil
	}
	guards := a.ui.keyGuards()
	maps.Copy(guards, f.Extra)
	keys := a.hosted.activeKeys(pageID(pageName), "normal", guards)
	var out []keymap.Binding
	for _, k := range keys {
		if a.pageMinorOverride(pageID(pageName), k.Name, func() domain.Facts { return facts }) != pageMinorNone {
			continue
		}
		action, label := describePageKey(k)
		if label == "" {
			continue
		}
		pageMode := "minor.page." + pageName
		if pageName == "" {
			pageMode = "normal"
		}
		out = append(out, keymap.Binding{
			ID:     "page." + pageName + "." + k.Name,
			Key:    k.Name,
			Mode:   pageMode,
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
// when ui.help_group_by_mode is on (default), grouped by exact Mode in ContextChain order
// (focused/noun minor modes -> sub-page -> page -> trait -> major -> global -> other modes);
// when off, grouped into the 4 coarse scope buckets (THIS RECORD -> THIS PAGE -> GLOBAL -> OTHER).
func (a *App) helpEntries(facts domain.Facts) []helpBindingItem {
	baseFacts := a.factsWithoutOverlay(facts)

	var items []helpBindingItem
	seenPageKey := map[string]bool{}
	pageKeys := a.activePageHelpBindings(baseFacts)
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
		ring, modeID, sc := classifyHelpBinding(b, baseFacts, false)
		if sc == keymap.ScopePage {
			seenPageKey[b.Key] = true
		}
		items = append(items, helpBindingItem{binding: b, scope: sc, mode: modeID, ring: ring})
	}

	for _, pb := range pageKeys {
		if seenPageKey[pb.Key] {
			continue
		}
		seenPageKey[pb.Key] = true
		ring, modeID, sc := classifyHelpBinding(pb, baseFacts, false)
		items = append(items, helpBindingItem{binding: pb, scope: sc, mode: modeID, ring: ring})
	}

	// Include other editing/picker/overlay modes under OTHER for completeness.
	modes := map[string]bool{baseFacts.MajorMode: true, "global": true, "": true}
	otherFacts := facts
	otherFacts.OverlayOpen = true
	otherFacts.OverlayKind = string(overlayHelp)
	for _, b := range a.keymap.AllBindings() {
		if modes[b.Mode] || strings.HasPrefix(b.Mode, "minor.") {
			continue
		}
		modes[b.Mode] = true
		otherFacts.MajorMode = b.Mode
		for _, row := range a.keymap.ActiveBindings(otherFacts) {
			if row.Mode == b.Mode {
				ring, modeID, sc := classifyHelpBinding(row, baseFacts, true)
				items = append(items, helpBindingItem{binding: row, scope: sc, mode: modeID, ring: ring})
			}
		}
	}

	if a.ui.settingBool(domain.HelpGroupByModeSetting, true) {
		return groupHelpEntriesByMode(items, baseFacts.MinorModes, a.modePriorities())
	}

	var nounRows, pageRows, globalRows, otherRows []helpBindingItem
	for _, it := range items {
		switch it.scope {
		case keymap.ScopeNoun:
			nounRows = append(nounRows, it)
		case keymap.ScopePage:
			pageRows = append(pageRows, it)
		case keymap.ScopeGlobal:
			globalRows = append(globalRows, it)
		default:
			otherRows = append(otherRows, it)
		}
	}
	sortHelpGroup(nounRows, false)
	sortHelpGroup(pageRows, false)
	sortHelpGroup(globalRows, false)
	sortHelpGroup(otherRows, true)

	out := make([]helpBindingItem, 0, len(items))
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
