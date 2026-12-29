package app

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/picker"
)

const rulePickerCustomID = "__rule_custom__"

// openGuidedRulePicker launches the 4-step picker-driven guided rule creator:
//  1. Target Noun (live schemas + wildcard `*`)
//  2. Property (schema properties + wildcard `*` + custom input)
//  3. Target Value (enum options / bool true|false / wildcard `*` / custom input)
//  4. Action (live catalog actions & dynamic verbs)
//
// Once completed, it creates the rule record (enabled=true) and opens its edit
// form so the user can fine-tune fromValue, actionArgs, phase, or priority.
func (a *App) openGuidedRulePicker() {
	a.refreshCacheIfNeeded()
	schemas := a.ui.cachedSchemas()
	items := ruleNounPickerItems(schemas)
	a.openPicker(
		"New Rule (1/4) · Target Noun",
		"Pick which noun's property transition triggers this rule",
		items,
		func(it picker.Item) {
			a.openGuidedRulePropertyPicker(it.ID)
		},
	)
}

func (a *App) openGuidedRulePropertyPicker(targetKind string) {
	schema := a.ui.schemaFor(targetKind)
	items := rulePropertyPickerItems(targetKind, schema)
	a.openPicker(
		fmt.Sprintf("New Rule (2/4) · Property on %s", targetKind),
		"Pick property to watch (or Custom for an ad-hoc property)",
		items,
		func(it picker.Item) {
			if it.ID == rulePickerCustomID {
				a.openInputDialog(
					fmt.Sprintf("Custom Property on %s", targetKind),
					"Type property name (e.g. status, laneStatus, priority) · Enter continue",
					"",
					func(val string) {
						prop := strings.TrimSpace(val)
						if prop == "" {
							a.ui.setStatus("Property name cannot be empty", true)
							return
						}
						a.openGuidedRuleValuePicker(targetKind, prop, domain.PropertySpec{Name: prop, Type: domain.PropString})
					},
				)
				return
			}
			spec, ok := schema.PropertySpec(it.ID)
			if !ok {
				spec = domain.PropertySpec{Name: it.ID, Type: domain.PropString}
			}
			a.openGuidedRuleValuePicker(targetKind, it.ID, spec)
		},
	)
}

func (a *App) openGuidedRuleValuePicker(targetKind, property string, spec domain.PropertySpec) {
	items := ruleValuePickerItems(property, spec)
	a.openPicker(
		fmt.Sprintf("New Rule (3/4) · %s.%s -> Value", targetKind, property),
		"Pick target value (* matches any change, or Custom to type a value)",
		items,
		func(it picker.Item) {
			if it.ID == rulePickerCustomID {
				a.openInputDialog(
					fmt.Sprintf("Target Value for %s.%s", targetKind, property),
					"Type target value (e.g. done, review, p0, or *) · Enter continue",
					"",
					func(val string) {
						toVal := strings.TrimSpace(val)
						if toVal == "" {
							a.ui.setStatus("Target value cannot be empty", true)
							return
						}
						a.openGuidedRuleActionPicker(targetKind, property, toVal)
					},
				)
				return
			}
			a.openGuidedRuleActionPicker(targetKind, property, it.ID)
		},
	)
}

func (a *App) openGuidedRuleActionPicker(targetKind, property, toValue string) {
	var specs []catalog.ActionSpec
	if a.dispatcher != nil {
		specs = a.dispatcher.AllActionSpecs(context.Background())
	} else if a.catalog != nil {
		specs = a.catalog.All()
	}
	items := ruleActionPickerItems(specs)
	a.openPicker(
		fmt.Sprintf("New Rule (4/4) · Action for %s.%s -> %s", targetKind, property, toValue),
		"Pick catalog action to execute when transition matches",
		items,
		func(it picker.Item) {
			a.finishGuidedRuleCreate(targetKind, property, toValue, it.ID)
		},
	)
}

func (a *App) finishGuidedRuleCreate(targetKind, property, toValue, actionID string) {
	defaultArgs := defaultRuleActionArgs(targetKind, actionID)
	title := fmt.Sprintf("When %s.%s -> %s: %s", targetKind, property, toValue, actionID)
	res, err := a.dispatcher.Execute(context.Background(), "rule.create_guided", map[string]any{
		"title":      title,
		"targetKind": targetKind,
		"property":   property,
		"toValue":    toValue,
		"phase":      domain.RulePhaseAfter,
		"action":     actionID,
		"actionArgs": defaultArgs,
		"enabled":    true,
		"priority":   50,
	})
	if err != nil {
		a.ui.setStatus("Create rule failed: "+err.Error(), true)
		return
	}
	a.reloadCache()
	a.ui.setStatus(res.Message, false)
	if rec, ok := res.Data.(domain.Record); ok && rec.Kind == "rule" && rec.ID != "" {
		a.openRecordForm(rec)
	}
}

func ruleNounPickerItems(schemas []domain.NounSchema) []picker.Item {
	sorted := append([]domain.NounSchema(nil), schemas...)
	slices.SortFunc(sorted, func(a, b domain.NounSchema) int {
		return cmp.Compare(a.Kind, b.Kind)
	})
	items := make([]picker.Item, 0, len(sorted)+1)
	for _, sc := range sorted {
		icon := cmp.Or(sc.Icon, "◆")
		items = append(items, picker.Item{
			ID:     sc.Kind,
			Label:  fmt.Sprintf("%s %s", icon, sc.Kind),
			Badge:  cmp.Or(sc.Plural, sc.Kind),
			Detail: truncateTitle(sc.Description, 56),
			Color:  cmp.Or(sc.Color, "cyan"),
		})
	}
	items = append(items, picker.Item{
		ID:     "*",
		Label:  "⚡ Any Noun (*)",
		Badge:  "wildcard",
		Detail: "Match property transitions on any domain noun",
		Color:  "amber",
	})
	return items
}

func rulePropertyPickerItems(targetKind string, schema domain.NounSchema) []picker.Item {
	items := make([]picker.Item, 0, len(schema.Properties)+2)
	for _, ps := range schema.Properties {
		detail := ps.Description
		if detail == "" && len(ps.Options) > 0 {
			detail = "options: " + strings.Join(ps.Options, ", ")
		}
		if detail == "" && ps.TargetKind != "" {
			detail = "ref -> " + ps.TargetKind
		}
		if detail == "" {
			detail = fmt.Sprintf("Watch %s.%s changes", targetKind, ps.Name)
		}
		col := "cyan"
		switch ps.Type {
		case domain.PropEnum, domain.PropMultiEnum:
			col = "violet"
		case domain.PropBool:
			col = "emerald"
		case domain.PropRef:
			col = "amber"
		}
		items = append(items, picker.Item{
			ID:     ps.Name,
			Label:  ps.Name,
			Badge:  cmp.Or(string(ps.Type), "string"),
			Detail: truncateTitle(detail, 56),
			Color:  col,
		})
	}
	items = append(items,
		picker.Item{
			ID:     "*",
			Label:  "* (Any property)",
			Badge:  "wildcard",
			Detail: "Trigger when any property changes on " + targetKind,
			Color:  "amber",
		},
		picker.Item{
			ID:     rulePickerCustomID,
			Label:  "+ Custom property name…",
			Badge:  "custom",
			Detail: "Type any custom or ad-hoc property name",
			Color:  "violet",
		},
	)
	return items
}

func ruleValuePickerItems(property string, spec domain.PropertySpec) []picker.Item {
	var items []picker.Item
	switch {
	case len(spec.Options) > 0:
		for _, opt := range spec.Options {
			items = append(items, picker.Item{
				ID:     opt,
				Label:  opt,
				Badge:  "enum",
				Detail: fmt.Sprintf("Trigger when %s transitions to %q", property, opt),
				Color:  "cyan",
			})
		}
	case spec.Type == domain.PropBool:
		items = append(items,
			picker.Item{
				ID:     "true",
				Label:  "true",
				Badge:  "bool",
				Detail: fmt.Sprintf("Trigger when %s becomes true", property),
				Color:  "emerald",
			},
			picker.Item{
				ID:     "false",
				Label:  "false",
				Badge:  "bool",
				Detail: fmt.Sprintf("Trigger when %s becomes false", property),
				Color:  "rose",
			},
		)
	}
	items = append(items,
		picker.Item{
			ID:     "*",
			Label:  "* (Any value)",
			Badge:  "wildcard",
			Detail: fmt.Sprintf("Trigger on any change to %s", property),
			Color:  "amber",
		},
		picker.Item{
			ID:     rulePickerCustomID,
			Label:  "+ Custom value…",
			Badge:  "custom",
			Detail: fmt.Sprintf("Type an exact target value for %s", property),
			Color:  "violet",
		},
	)
	return items
}

func ruleActionPickerItems(specs []catalog.ActionSpec) []picker.Item {
	preferred := map[string]int{
		"record.set":      1,
		"summary.refresh": 2,
		"tag.add":         3,
		"tag.remove":      4,
		"task.complete":   5,
		"record.delete":   6,
		"pipeline.run":    7,
	}
	sorted := append([]catalog.ActionSpec(nil), specs...)
	slices.SortFunc(sorted, func(a, b catalog.ActionSpec) int {
		pa, oka := preferred[a.ID]
		pb, okb := preferred[b.ID]
		switch {
		case oka && okb:
			return cmp.Compare(pa, pb)
		case oka:
			return -1
		case okb:
			return 1
		default:
			return cmp.Compare(a.ID, b.ID)
		}
	})
	items := make([]picker.Item, 0, len(sorted))
	for _, sp := range sorted {
		col := "cyan"
		if _, ok := preferred[sp.ID]; ok {
			col = "emerald"
		}
		items = append(items, picker.Item{
			ID:     sp.ID,
			Label:  sp.ID,
			Badge:  cmp.Or(sp.Noun, "action"),
			Detail: truncateTitle(cmp.Or(sp.Title, sp.Description), 56),
			Color:  col,
		})
	}
	return items
}

func defaultRuleActionArgs(targetKind, actionID string) map[string]any {
	switch actionID {
	case "record.set":
		return map[string]any{"kind": "$kind", "id": "$id", "key": "", "value": ""}
	case "summary.refresh":
		switch targetKind {
		case "task":
			return map[string]any{"taskId": "$id"}
		case "lane":
			return map[string]any{"laneId": "$id"}
		case "pane":
			return map[string]any{"paneId": "$id"}
		case "turn":
			return map[string]any{"turnId": "$id"}
		case "project":
			return map[string]any{"projectId": "$id"}
		default:
			return map[string]any{"scope": "$kind", "targetId": "$id"}
		}
	case "tag.add", "tag.remove":
		return map[string]any{"kind": "$kind", "id": "$id", "tag": ""}
	case "pipeline.run":
		return map[string]any{"taskId": "$id"}
	case "record.delete", "record.restore", "record.toggle_star", "record.toggle_pin":
		return map[string]any{"kind": "$kind", "id": "$id"}
	default:
		return map[string]any{"id": "$id"}
	}
}
