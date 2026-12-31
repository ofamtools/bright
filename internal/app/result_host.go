package app

import (
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/form"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/page/result"
	"ofam.dev/mabuchii/internal/render"
)

const pageResult pageID = domain.ResultPage

// showAnswer opens the answer of an action. What an action did shows only on the page that
// asked for its values.
func (a *App) showAnswer(actionID string, args map[string]any, res dispatch.Result) {
	if actionID == "usage.summary" && a.ui.usageInNavigation() {
		a.refreshCacheIfNeeded()
		a.switchPage(pageUsage)
		return
	}
	sp, ok := a.actionSpec(actionID)
	_, answered := res.Answer()
	if !ok || !a.ui.settingBool(domain.ActionResultsSetting, true) || !answered && !a.ui.onPage(pageResult) {
		return
	}
	if answered {
		a.ui.keepAnswer(nil) // this one is newer
		a.ui.waitingWarnings().stay()
	}
	a.refreshCacheIfNeeded()
	answer := a.lib.unanswered(sp, args)
	answer.Message, answer.Warnings, answer.Data, answer.Stay = res.Message, res.Warnings, res.Data, !answered
	a.tell(pageResult, page.Answered{Answer: answer})
}

// unanswered is what the Result page says about an action before it has run.
func (l *library) unanswered(sp catalog.ActionSpec, args map[string]any) page.Answer {
	return page.Answer{
		Action: sp.ID, Title: sp.Title, About: sp.Description, Noun: sp.Noun,
		Args: args, Values: l.readableArgs(sp, args), Asks: len(sp.Params) > 0,
		At: time.Now(), Shown: l.ui.onPage(pageResult),
	}
}

// askOnResult makes room on the Result page for the form of an action.
func (a *App) askOnResult(sp catalog.ActionSpec, args map[string]any, fields int, over bool) {
	if a.ui.hasOverlay() || !a.ui.settingBool(domain.ActionResultsSetting, true) {
		return
	}
	answer := a.lib.unanswered(sp, args)
	a.tell(pageResult, page.Asking{Answer: answer, Rows: form.RowsFor(fields, newPageSnapshot(a)), Over: over && answer.Shown})
}

// askAfter opens the form of an action that did not work and that has values which nobody
// was asked for. The form says what was wrong.
func (a *App) askAfter(sp catalog.ActionSpec, args map[string]any) {
	why := a.ui.problem()
	if why == "" || a.ui.hasOverlay() || !a.ui.settingBool(domain.ActionResultsSetting, true) {
		return
	}
	if !slices.ContainsFunc(openValues(sp), func(p catalog.ParamSpec) bool { return domain.FormatValue(args[p.Name]) == "" }) {
		return
	}
	a.actionFormFrom(sp.ID, args)
	if a.ui.currentOverlay() == overlayForm {
		a.tellOpenModal(form.SetError(why))
	}
	a.ui.setStatus(why, true)
}

// formBox is where a form goes: on the Result page when that made room, or in the middle.
func (o *overlays) formBox(area, middle render.Rect) render.Rect {
	if o.ui.currentOverlay() == overlayForm && o.ui.onPage(pageResult) {
		if p, ok := o.hosted.page(pageResult); ok {
			if box, ok := p.(*result.Page).FormBox(area); ok {
				return box
			}
		}
	}
	return middle
}

func (d pageSnapshot) DialogOpen() bool { return d.over.dialogOpen() }

func (u *uiState) problem() string {
	if u.statusIsErr {
		return u.statusMsg
	}
	return ""
}

// readableArgs are the arguments that the action knows and that say something.
func (l *library) readableArgs(sp catalog.ActionSpec, args map[string]any) []page.Value {
	var out []page.Value
	for _, p := range sp.Params {
		if slices.ContainsFunc(sp.Params, func(of catalog.ParamSpec) bool {
			return of.TargetKindFrom == p.Name && domain.FormatValue(args[of.Name]) != ""
		}) {
			continue // the name of the record says it
		}
		text := strings.TrimSpace(domain.FormatValue(args[p.Name]))
		if text == "" || p.Type == "bool" && text == "false" {
			continue
		}
		label := domain.HumanName(p.Name)
		if p.Type == "ref" {
			kind := p.TargetKind
			if p.TargetKindFrom != "" {
				kind = domain.FormatValue(args[p.TargetKindFrom])
			}
			if label = strings.TrimSuffix(label, " ID"); label == "ID" {
				label = domain.HumanName(kind)
			}
			text = l.referenceLabel(kind, text)
		}
		out = append(out, page.Value{Label: label, Text: strings.Join(strings.Fields(text), " ")})
	}
	return out
}

// HomePage is the first page of Mabuchii that the noun opens on.
func (d pageSnapshot) HomePage(kind string) (id, name string) { return d.over.homePage(kind) }

func (o *overlays) homePage(kind string) (id, name string) {
	for _, place := range strings.Fields(o.lib.homeOf(kind)) {
		target := o.ui.shownPage(pageID(place))
		if _, ok := o.hosted.page(target); ok && target != pageShow && target != pageCustom {
			return string(target), pageName(target)
		}
	}
	return "", ""
}

// actionSpec is an action of the catalog, or one that a record or an extension adds.
func (a *App) actionSpec(id string) (catalog.ActionSpec, bool) {
	if sp, ok := a.catalog.Get(id); ok {
		return sp, true
	}
	for _, sp := range a.dispatcher.DynamicActionSpecs(a.ctxBG()) {
		if sp.ID == id {
			return sp, true
		}
	}
	return catalog.ActionSpec{}, false
}

func (u *uiState) resultPickerItems() []picker.Item {
	if !u.settingBool(domain.ActionResultsSetting, true) && u.waitingWarnings().isEmpty() {
		return nil
	}
	return []picker.Item{{
		ID: "page:" + string(pageResult), Label: "≡ Result (What the Last Action Answered)", Badge: "page",
		Detail: "The last list or text that an action such as List panes gave", Color: "cyan",
	}}
}

func (a *App) copyText(e page.Copy) {
	a.storeRegister(domain.RegUnnamed, domain.RegisterEntry{Kind: domain.RegisterText, Text: e.Text, Label: e.What})
	dispatch.CopyClipboard(e.Text)
	a.ui.setStatus("Copied "+e.What, false)
}
