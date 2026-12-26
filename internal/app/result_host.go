package app

import (
	"slices"
	"strings"
	"time"

	"bright/internal/catalog"
	"bright/internal/dispatch"
	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/picker"
)

const pageResult pageID = domain.ResultPage

// showAnswer opens what an action returned, when people run the action for that.
func (a *App) showAnswer(actionID string, args map[string]any, res dispatch.Result) {
	sp, ok := a.actionSpec(actionID)
	if !ok || !sp.Answers || !a.settingBool(domain.ActionResultsSetting, true) {
		return
	}
	a.refreshCacheIfNeeded()
	a.tell(pageResult, page.Answered{Answer: page.Answer{
		Action: actionID, Title: sp.Title, About: sp.Description, Noun: sp.Noun,
		Args: args, Values: a.readableArgs(sp, args),
		Message: res.Message, Warnings: res.Warnings, Data: res.Data,
		At: time.Now(), Shown: a.ui.onPage(pageResult),
	}})
}

// readableArgs are the arguments that the action knows and that say something.
func (a *App) readableArgs(sp catalog.ActionSpec, args map[string]any) []page.Value {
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
			text = a.referenceLabel(kind, text)
		}
		out = append(out, page.Value{Label: label, Text: strings.Join(strings.Fields(text), " ")})
	}
	return out
}

// HomePage is the first page of Bright that the noun opens on.
func (d pageSnapshot) HomePage(kind string) (id, name string) { return d.app.homePage(kind) }

func (a *App) homePage(kind string) (id, name string) {
	for _, place := range strings.Fields(a.homeOf(kind)) {
		target := a.shownPage(pageID(place))
		if _, ok := a.hosted.page(target); ok && target != pageShow && target != pageCustom {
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

func (a *App) resultPickerItems() []picker.Item {
	if !a.settingBool(domain.ActionResultsSetting, true) {
		return nil
	}
	return []picker.Item{{
		ID: "page:" + string(pageResult), Label: "≡ Result (What the Last Action Answered)", Badge: "page",
		Detail: "The last list or text that an action such as List panes gave", Color: "cyan",
	}}
}

func (a *App) copyText(e page.Copy) {
	a.ui.keepYank(e.Text)
	dispatch.CopyClipboard(e.Text)
	a.setStatus("Copied "+e.What, false)
}

// keepYank remembers the last copied text for p.
func (u *uiState) keepYank(text string) { u.yankText = text }
