package app

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/cycles"
	"ofam.dev/mabuchii/internal/store"
)

type pageMinorState uint8

const (
	pageMinorNone pageMinorState = iota
	pageMinorEnabled
	pageMinorDisabled
)

// pageMinorOverride reports whether the store holds an explicit enabled or disabled
// `binding` record in `minor.page.<id>` matching keyName in normal mode.
// Used by pageKey and help projection so user overrides and disables in `minor.page.<id>`
// take precedence over hardcoded hosted Spec().Keys (including KeysFirst: true pages).
// `when` guards are judged against factsNow, which is only called when a record has one.
func (a *App) pageMinorOverride(id pageID, keyName string, factsNow func() domain.Facts) pageMinorState {
	if id == "" || keyName == "" || !a.ui.settingBool(store.PageMinorModesSetting, true) {
		return pageMinorNone
	}
	wantMode := "minor.page." + string(id)
	if a.ui.isPageMinorModeDisabled(wantMode) {
		return pageMinorNone
	}
	normKey := strings.Join(strings.Fields(strings.TrimSpace(keyName)), " ")
	if normKey == "" {
		return pageMinorNone
	}
	var (
		factsLoaded bool
		facts       domain.Facts
		hasDisabled bool
	)
	for _, rec := range a.ui.listOf("binding") {
		if rec.BoolProp("archived") {
			continue
		}
		recMode := strings.TrimSpace(rec.StringProp("mode"))
		owner, ok := keymap.PageMinorModeOwner(recMode)
		if !ok || owner != string(id) || a.ui.isPageMinorModeDisabled(recMode) {
			continue
		}
		recKey := strings.Join(strings.Fields(strings.TrimSpace(rec.StringProp("key"))), " ")
		if recKey != normKey {
			continue
		}
		if keymap.IsSubPageMinorMode(recMode) {
			if !factsLoaded {
				facts = factsNow()
				factsLoaded = true
			}
			if !facts.HasMinorMode(recMode) {
				continue
			}
		}
		if when := strings.TrimSpace(rec.StringProp("when")); when != "" {
			if !factsLoaded {
				facts = factsNow()
				factsLoaded = true
			}
			if !keymap.EvalWhen(when, facts) {
				continue
			}
		}
		enabled := true
		if en, ok := rec.Props["enabled"].(bool); ok {
			enabled = en
		}
		if enabled {
			if strings.TrimSpace(rec.StringProp("action")) != "" {
				return pageMinorEnabled
			}
			continue
		}
		hasDisabled = true
	}
	if hasDisabled {
		return pageMinorDisabled
	}
	return pageMinorNone
}

// isPageMinorModeDisabled reports whether the named `minor.page.*` mode record exists
// in the store and has been explicitly disabled (`enabled: false`).
func (u *uiState) isPageMinorModeDisabled(modeID string) bool {
	if !keymap.IsPageMinorMode(modeID) {
		return false
	}
	return u.isModeDisabled(modeID)
}

func (u *uiState) isModeDisabled(modeID string) bool {
	for _, m := range u.listOf("mode") {
		if m.ID == modeID {
			return !m.BoolProp("enabled")
		}
	}
	return false
}

// pageCommandAction sends a page one of its own commands. The bindings of minor.page.<id> name it.
const pageCommandAction = "ui.page.command"

func pageCommandIntent(args map[string]any) (page.Command, bool) {
	given := domain.Record{Props: args}
	name := strings.TrimSpace(given.StringProp("command"))
	if name == "" {
		return page.Command{}, false
	}
	return page.Command{Name: name, N: cmp.Or(given.IntProp("step"), given.IntProp("count")), Arg: given.StringProp("arg")}, true
}

func (a *App) pageCommand(args map[string]any) (dispatch.Result, error) {
	in, ok := pageCommandIntent(args)
	if !ok {
		return dispatch.Result{}, fmt.Errorf("%s needs a command", pageCommandAction)
	}
	explicitPage := strings.TrimSpace(domain.Record{Props: args}.StringProp("page"))
	if explicitPage == "" && a.ui.hasOverlay() {
		if _, ok := a.hosted.modal(a.ui.currentOverlay()); ok {
			a.tellOpenModal(in)
			return dispatch.Result{}, nil
		}
	}
	id := cmp.Or(pageID(explicitPage), a.ui.currentPage())
	if !a.tell(id, in) {
		return dispatch.Result{}, fmt.Errorf("the page %q takes no commands", id)
	}
	return dispatch.Result{}, nil
}

// submitActiveInputAction dispatches the canonical ui.input.submit action to whichever
// form, dialog, or editable page surface currently owns focus.
func (a *App) submitActiveInputAction() (dispatch.Result, error) {
	facts := a.currentFacts()
	dialog := facts.Extra["dialog"]
	cmd := "submit"
	switch {
	case dialog == "form":
		if a.ui.isOverlayInsert() {
			cmd = "save_and_submit"
		} else {
			cmd = "form_submit"
		}
	case dialog == "launch":
		if a.ui.isOverlayInsert() {
			cmd = "save_and_confirm"
		} else {
			cmd = "confirm"
		}
	case (dialog == "dropdown" || dialog == "picker") && facts.Extra["canCreate"] == "true":
		cmd = "create"
	case facts.Page == "questions":
		cmd = "send"
	case facts.Page == "dashboard" && facts.Extra["composerEditing"] != "true" && facts.Extra["pageEditing"] == "true":
		cmd = "save"
	}
	return a.pageCommand(map[string]any{"command": cmd})
}

// pageMinorIntent resolves an active minor.page.<id> (including sub-modes) or minor.trait.*
// binding for keyName into the page.Intent to send to an embedded page instance (such as About's
// What's new list).
func (a *App) pageMinorIntent(id pageID, keyName string, f page.Facts, facts domain.Facts) (page.Intent, bool) {
	for _, b := range a.keymap.ActiveBindings(facts) {
		if b.Key != keyName {
			continue
		}
		if owner, ok := keymap.PageMinorModeOwner(b.Mode); ok {
			if owner != string(id) {
				continue
			}
		} else if !keymap.IsTraitMinorMode(b.Mode) {
			continue
		}
		if b.Action == pageCommandAction {
			if cmd, ok := pageCommandIntent(b.Args); ok {
				return cmd, true
			}
			return nil, false
		}
		if of, ok := cycleKind(b.Action); ok {
			step := domain.Record{Props: b.Args}.IntProp("delta")
			if in := cycles.Next(a.hosted.spec(id), of, step, a.cycleHolds(f)); in != nil {
				return in, true
			}
		}
		return nil, false
	}
	return nil, false
}

// pageBinds reports whether the page on the screen has a page or trait minor mode binding for a key now.
func (a *App) pageBinds(key string) bool {
	return slices.ContainsFunc(a.keymap.ActiveBindings(a.currentFacts()), func(b keymap.Binding) bool {
		return b.Key == key && (keymap.IsPageMinorMode(b.Mode) || keymap.IsTraitMinorMode(b.Mode))
	})
}

// modalBoundKey dispatches a declarative ui.page.command binding for an open standing modal.
func (a *App) modalBoundKey(name string) bool {
	if name == "" {
		return false
	}
	for _, b := range a.keymap.ActiveBindings(a.currentFacts()) {
		if b.Key == name && b.Action == pageCommandAction {
			a.ui.takeVimCount(0)
			a.executeBoundAction(b.Action, b.Args)
			return true
		}
	}
	return false
}
