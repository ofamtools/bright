package app

import (
	"cmp"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dashboard"
	"ofam.dev/o-tui/codeform"
)

func (a *App) dashboardCodedForms() []codeform.Spec {
	if !a.ui.settingBool(domain.DashboardOmniCodedFormsSetting, true) {
		return nil
	}
	autoInfer := a.ui.settingBool(domain.CodedFormsAutoInferSetting, true)
	recs := a.lib.latestRecords(domain.CodedFormKind, 200)
	out := make([]codeform.Spec, 0, len(recs))
	for _, rec := range recs {
		if rec.BoolProp("archived") {
			continue
		}
		if spec := domain.CodedFormSpec(rec, autoInfer); spec.ID != "" {
			out = append(out, spec)
		}
	}
	slices.SortStableFunc(out, func(x, y codeform.Spec) int {
		return cmp.Compare(x.ID, y.ID)
	})
	return out
}

func (a *App) codedFormMatchWeights() codeform.MatchWeights {
	w := codeform.DefaultMatchWeights()
	if m := a.ui.settingInt(domain.CodedFormsMatchMarginSetting, w.MinMargin); m > 0 {
		w.MinMargin = m
	}
	return w
}

func (a *App) dashboardCodedFormActive() bool {
	if !a.ui.onPage(pageDashboard) || a.ui.hasOverlay() {
		return false
	}
	f, ok := a.factsOf(pageDashboard)
	return ok && f.Extra["codedFormActive"] == "true"
}

func (a *App) executeOmniCodedForm(route domain.OmniRoute, forms []codeform.Spec) dispatch.Result {
	var spec codeform.Spec
	for _, f := range forms {
		if f.ID == route.CodedFormID {
			spec = f
			break
		}
	}
	shortTag := strings.TrimPrefix(route.CodedFormID, "form-")
	for _, tr := range spec.Triggers {
		if tr != "" && tr != "config" && tr != "edit" {
			if shortTag == "" || len(tr) < len(shortTag) {
				shortTag = tr
			}
		}
	}
	if shortTag == "" {
		shortTag = "c"
	}
	codeStr := strings.TrimSpace(route.CodedInput)
	var summaryParts []string
	for _, k := range []string{"harness", "model", "effort", "fast", "size", "priority", "queue"} {
		if fv, ok := route.CodedValues[k]; ok && !fv.Defaulted {
			summaryParts = append(summaryParts, fv.Label)
		}
	}
	if codeStr != "" {
		shorthand := "#" + shortTag + ":" + codeStr + " "
		a.tell(pageDashboard, dashboard.Act("compose", ""))
		a.tell(pageDashboard, page.ReplaceText{Back: 0, Text: shorthand})
	}
	msg := "Configured " + cmp.Or(route.CodedFormTitle, route.CodedFormID)
	if len(summaryParts) > 0 {
		msg += ": " + strings.Join(summaryParts, " · ")
	}
	a.ui.setStatus(msg, false)
	return dispatch.Result{Message: msg}
}

func (a *App) resolveCodedProfileID(route domain.OmniRoute) string {
	if len(route.CodedValues) == 0 {
		return ""
	}
	wantHarness := strings.TrimSpace(route.CodedValues["harness"].Value)
	wantModel := strings.TrimSpace(route.CodedValues["model"].Value)
	wantEffort := strings.TrimSpace(route.CodedValues["effort"].Value)
	if wantHarness == "" && wantModel == "" && wantEffort == "" {
		return ""
	}
	bestID := ""
	bestScore := 0
	for _, rec := range a.lib.latestRecords("profile", 200) {
		if rec.BoolProp("archived") {
			continue
		}
		h := strings.TrimSpace(rec.StringProp("harness"))
		m := strings.TrimSpace(rec.StringProp("model"))
		e := strings.TrimSpace(rec.StringProp("effort"))
		score := 0
		if wantHarness != "" {
			if !strings.EqualFold(h, wantHarness) {
				continue
			}
			score += 4
		}
		if wantModel != "" {
			if strings.EqualFold(m, wantModel) || strings.Contains(strings.ToLower(rec.Title()), strings.ToLower(wantModel)) {
				score += 4
			}
		}
		if wantEffort != "" && strings.EqualFold(e, wantEffort) {
			score += 2
		}
		if score > bestScore {
			bestScore = score
			bestID = rec.ID
		}
	}
	return bestID
}

func applyCodedSpawnOverrides(spawnArgs map[string]any, route domain.OmniRoute) {
	if len(route.CodedValues) == 0 {
		return
	}
	if h := strings.TrimSpace(route.CodedValues["harness"].Value); h != "" {
		spawnArgs["harness"] = h
	}
	if m := strings.TrimSpace(route.CodedValues["model"].Value); m != "" {
		spawnArgs["model"] = m
	}
	if e := strings.TrimSpace(route.CodedValues["effort"].Value); e != "" {
		spawnArgs["effort"] = e
	}
	if f := strings.TrimSpace(route.CodedValues["fast"].Value); f != "" {
		spawnArgs["fast"] = f == "true"
	}
}
