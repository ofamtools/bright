package app

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/picker"
)

// promptMissingInputsAndRun inspects the required inputs of actionID (from catalog.ActionSpec
// or explicit declarative `inputs` in args). When one or more required inputs are missing,
// it chains fuzzy pickers (ref/enum/bool) and text inputs one by one until every required
// input is collected, then executes actionID seamlessly and returns true.
// Returns false when no required inputs are missing (or the action cannot be resolved).
func (a *App) promptMissingInputsAndRun(actionID string, args map[string]any) bool {
	spec, ok := a.guide.resolveActionSpecForInputs(actionID)
	collected := make(map[string]any, len(args))
	if args != nil {
		maps.Copy(collected, args)
	}
	if !ok {
		if _, hasDecl := collected["inputs"]; !hasDecl {
			return false
		}
		spec = catalog.ActionSpec{ID: actionID, Title: actionID}
	}

	missing := domain.MissingRequiredInputs(spec, collected)
	if len(missing) == 0 {
		return false
	}

	a.promptNextActionInput(spec, actionID, collected, 1, len(missing))
	return true
}

func (g *actionGuide) resolveActionSpecForInputs(actionID string) (catalog.ActionSpec, bool) {
	if g.catalog != nil {
		if spec, ok := g.catalog.Get(actionID); ok {
			return spec, true
		}
	}
	if g.store != nil {
		if verbs, err := g.store.List(context.Background(), domain.Query{Kind: "verb"}); err == nil {
			for _, rec := range verbs {
				if dispatch.IsVerbActive(rec) && dispatch.VerbActionID(rec) == actionID {
					return dispatch.VerbRecordToSpec(rec), true
				}
			}
		}
	}
	return catalog.ActionSpec{}, false
}

func (a *App) promptNextActionInput(spec catalog.ActionSpec, actionID string, collected map[string]any, step, total int) {
	missing := domain.MissingRequiredInputs(spec, collected)
	if len(missing) == 0 {
		finalArgs := make(map[string]any, len(collected))
		maps.Copy(finalArgs, collected)
		delete(finalArgs, "inputs")
		a.confirmOrRunAction(actionID, finalArgs)
		a.refreshCacheIfNeeded()
		return
	}

	prompt := missing[0]
	title := strings.TrimSpace(spec.Title)
	if title == "" {
		title = actionID
	}
	label := strings.TrimSpace(prompt.Label)
	if label == "" {
		label = prompt.Name
	}
	if total > 1 {
		title = fmt.Sprintf("%s (%d/%d) · %s", title, step, total, label)
	} else {
		title = fmt.Sprintf("%s · %s", title, label)
	}

	hint := strings.TrimSpace(prompt.Description)
	advance := func(val any) {
		collected[prompt.Name] = val
		a.promptNextActionInput(spec, actionID, collected, step+1, total)
	}

	switch prompt.PromptKind {
	case domain.InputPromptRefPicker:
		targetKind := strings.TrimSpace(prompt.TargetKind)
		if targetKind == "" && prompt.TargetKindFrom != "" {
			targetKind = strings.TrimSpace(domain.FormatValue(collected[prompt.TargetKindFrom]))
		}
		items := a.referenceItems(targetKind, prompt.Required)
		if len(items) == 0 && (prompt.AllowNew || targetKind == "") {
			if hint == "" {
				hint = "Enter " + label
			}
			a.openActionTextInputPrompt(title, hint, prompt, advance)
			return
		}
		noticeMsg, noticeTone, paneHint := panePickerFeedback(actionID, targetKind, items)
		if paneHint != "" {
			hint = paneHint
		} else if hint == "" {
			if targetKind != "" {
				hint = "Choose " + targetKind
			} else {
				hint = "Choose " + label
			}
		}
		a.openPickerWith(picker.Ask{
			Title:      title,
			Hint:       hint,
			Notice:     noticeMsg,
			NoticeTone: noticeTone,
			Items:      items,
			Insert:     true,
			TargetKind: targetKind,
		}, false, false, func(it picker.Item) {
			if strings.TrimSpace(it.ID) == "" && prompt.Required {
				a.ui.setStatus(label+" is required", true)
				return
			}
			advance(it.ID)
		})
		if targetKind != "" && targetKind != "noun" {
			a.enablePickerCreate(targetKind)
		}

	case domain.InputPromptEnumPicker:
		if hint == "" {
			hint = "Choose " + label
		}
		defaultVal := strings.TrimSpace(domain.FormatValue(prompt.Default))
		items := make([]picker.Item, 0, len(prompt.Options))
		for _, opt := range prompt.Options {
			detail := ""
			if defaultVal != "" && opt == defaultVal {
				detail = "default"
			}
			items = append(items, picker.Item{
				ID:     opt,
				Label:  opt,
				Badge:  prompt.Name,
				Detail: detail,
				Color:  "cyan",
			})
		}
		a.openPicker(title, hint, items, func(it picker.Item) {
			if strings.TrimSpace(it.ID) == "" && prompt.Required {
				a.ui.setStatus(label+" is required", true)
				return
			}
			advance(it.ID)
		})

	case domain.InputPromptBoolPicker:
		if hint == "" {
			hint = "Choose " + label
		}
		items := []picker.Item{
			{ID: "true", Label: "true", Badge: "bool", Detail: "Enable / Yes", Color: "emerald"},
			{ID: "false", Label: "false", Badge: "bool", Detail: "Disable / No", Color: "rose"},
		}
		a.openPicker(title, hint, items, func(it picker.Item) {
			advance(domain.Truthy(it.ID))
		})

	default:
		if hint == "" {
			hint = "Enter " + label
		}
		a.openActionTextInputPrompt(title, hint, prompt, advance)
	}
}

func (a *App) openActionTextInputPrompt(title, hint string, prompt domain.ActionInputPrompt, onValue func(any)) {
	initial := strings.TrimSpace(domain.FormatValue(prompt.Default))
	a.openInputDialog(title, hint, initial, func(raw string) {
		val := strings.TrimSpace(raw)
		if val == "" && prompt.Required {
			label := strings.TrimSpace(prompt.Label)
			if label == "" {
				label = prompt.Name
			}
			a.ui.setStatus(label+" is required", true)
			return
		}
		parsed, err := coerceActionInputText(prompt.Type, val)
		if err != nil {
			a.ui.setStatus(err.Error(), true)
			return
		}
		onValue(parsed)
	})
}

func coerceActionInputText(paramType, raw string) (any, error) {
	switch strings.ToLower(strings.TrimSpace(paramType)) {
	case "int":
		n, err := strconv.Atoi(raw)
		if err != nil {
			return nil, fmt.Errorf("expected integer value, got %q", raw)
		}
		return n, nil
	case "bool":
		return domain.Truthy(raw), nil
	case "json":
		var parsed any
		if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
			return nil, fmt.Errorf("invalid structured value: %w", err)
		}
		return parsed, nil
	default:
		return raw, nil
	}
}
