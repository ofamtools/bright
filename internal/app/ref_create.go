package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"

	"bright/internal/domain"
	"bright/internal/page/input"
	"bright/internal/page/picker"
)

// enablePickerCreate attaches create-and-assign support (ctrl+s / alt+n / Normal n)
// to the active picker, passing the newly created record's ID.
func (a *App) enablePickerCreate(kinds ...string) {
	if a.ui.overlay == overlayPicker && a.dialogOpen() {
		a.tellModal(picker.AllowCreate(kinds, false))
	}
}

// enablePickerCreateRef attaches create-and-assign support (ctrl+s / alt+n / Normal n)
// to the active picker, passing "kind:id" for mixed-kind pickers.
func (a *App) enablePickerCreateRef(kinds ...string) {
	if a.ui.overlay == overlayPicker && a.dialogOpen() {
		a.tellModal(picker.AllowCreate(kinds, true))
	}
}

func sanitizeCreateKinds(kinds []string) []string { return picker.SanitizeCreateKinds(kinds) }

func createFooterSuffix(kinds []string, insertMode bool) string {
	return picker.CreateFooterSuffix(kinds, insertMode)
}

func createEmptyHint(baseMsg string, kinds []string, query string) string {
	return picker.CreateEmptyHint(baseMsg, kinds, query)
}

// quickCreateRefRecord creates a new record of any noun kind with the given title
// through the universal dispatcher/store pipeline so it can be immediately assigned.
func (a *App) quickCreateRefRecord(kind, title string) (domain.Record, error) {
	kind = strings.ToLower(strings.TrimSpace(kind))
	title = strings.TrimSpace(title)
	if kind == "" {
		return domain.Record{}, errors.New("record kind is required")
	}
	if title == "" {
		return domain.Record{}, errors.New("title is required")
	}

	ctx := context.Background()
	execCreate := func(actionID string, args map[string]any) (domain.Record, error) {
		res, err := a.dispatcher.Execute(ctx, actionID, args)
		if err != nil {
			return domain.Record{}, err
		}
		if rec, ok := res.Data.(domain.Record); ok && rec.ID != "" {
			return rec, nil
		}
		return domain.Record{}, fmt.Errorf("%s did not return created record", actionID)
	}

	var (
		resRecord domain.Record
		err       error
	)
	switch kind {
	case "task":
		args := map[string]any{
			"title":    title,
			"status":   "todo",
			"priority": "p2",
		}
		if a.ui.activeProjectFilter != "" {
			args["projectId"] = a.ui.activeProjectFilter
		}
		if td := a.activeTodayFilterDate(); td != "" {
			args["todayDate"] = td
		}
		resRecord, err = execCreate("task.create", args)

	case "project":
		resRecord, err = execCreate("project.create", map[string]any{"title": title})

	case "pane":
		resRecord, err = execCreate("pane.spawn", map[string]any{
			"title":   title,
			"harness": a.defaultHarness(),
		})

	case "step":
		resRecord, err = execCreate("step.create", map[string]any{
			"name":     title,
			"stepKind": "agent",
			"harness":  a.defaultHarness(),
		})

	case "tag":
		resRecord, err = execCreate("tag.create", map[string]any{"name": domain.NormalizeTagName(title)})

	case "command":
		resRecord, err = execCreate("command.create", map[string]any{
			"title":   title,
			"command": title,
		})

	case "link":
		props := map[string]any{"title": title}
		if strings.HasPrefix(title, "http://") || strings.HasPrefix(title, "https://") {
			props["url"] = title
		}
		resRecord, err = execCreate("record.create", map[string]any{"kind": "link", "props": props})

	default:
		resRecord, err = execCreate("record.create", map[string]any{
			"kind":  kind,
			"props": map[string]any{"title": title},
		})
	}
	if err != nil {
		return domain.Record{}, err
	}
	a.reloadCache()
	return resRecord, nil
}

func (a *App) createdPickerItem(rec domain.Record, refFormat bool) picker.Item {
	id := rec.ID
	if refFormat {
		id = rec.Ref().String()
	}
	badge := rec.Kind
	if st := rec.StringProp("status"); st != "" {
		badge = st
	} else if rs := rec.StringProp("runStatus"); rs != "" {
		badge = rs
	}
	return picker.Item{
		ID:     id,
		Label:  rec.Title(),
		Badge:  badge,
		Detail: rec.ID,
		Color:  cmp.Or(a.nounColorName(rec.Kind), "emerald"),
	}
}

// triggerPickerCreate handles ctrl+s / alt+n / Normal n inside any ref-assignment picker.
func (a *App) triggerPickerCreate(req picker.Create, isDrill, nested bool, onSelect func(picker.Item)) {
	if len(req.Kinds) == 0 {
		return
	}
	prefill := req.Query
	deliver := func(rec domain.Record) {
		it := a.createdPickerItem(rec, req.RefFormat)
		if isDrill {
			a.ui.overlayInsert = req.Insert
			if onSelect != nil {
				onSelect(it)
			}
			return
		}
		a.closePickerStack(nested)
		if onSelect != nil {
			onSelect(it)
		}
	}

	createOfKind := func(kind string) {
		if prefill != "" {
			rec, err := a.quickCreateRefRecord(kind, prefill)
			if err != nil {
				a.setStatus("Create "+kind+" failed: "+err.Error(), true)
				return
			}
			deliver(rec)
			return
		}
		a.openInput(input.Prompt{
			Title: "New " + kind + " Title",
			Hint:  "Type title · Enter creates " + kind + " & assigns · Esc cancel",
		}, func(val string) {
			trimmed := strings.TrimSpace(val)
			if trimmed == "" {
				return
			}
			rec, err := a.quickCreateRefRecord(kind, trimmed)
			if err != nil {
				a.setStatus("Create "+kind+" failed: "+err.Error(), true)
				return
			}
			deliver(rec)
		}, nil)
	}

	if len(req.Kinds) == 1 {
		createOfKind(req.Kinds[0])
		return
	}

	choices := make([]picker.Item, 0, len(req.Kinds))
	for _, k := range req.Kinds {
		lbl := "+ New " + k
		if prefill != "" {
			lbl = fmt.Sprintf("+ Create %s: %q", k, prefill)
		}
		choices = append(choices, picker.Item{
			ID:     k,
			Label:  lbl,
			Badge:  "new",
			Detail: "Create new " + k + " & assign",
			Color:  "emerald",
		})
	}
	a.openPickerWith(picker.Ask{
		Title:     "Create & Assign",
		Hint:      "Choose record kind to create (Enter confirm · h back)",
		Items:     choices,
		HasParent: true,
	}, nested, true, func(chosen picker.Item) {
		createOfKind(chosen.ID)
	})
}

// triggerDropdownCreate handles ctrl+s / alt+n / Normal n inside any ref-assignment formDropdown
// (both single-select PropRef fields and multi-select context/ref pickers).
func (a *App) triggerDropdownCreate(f *recordForm, dd *formDropdown) bool {
	if f == nil || dd == nil {
		return false
	}
	kinds := dd.createKindList()
	if len(kinds) == 0 {
		return false
	}
	prefill := strings.TrimSpace(dd.filterBuffer().String())
	multi := dd.isMultiSelect()
	refFmt := dd.isCreateRefFormat()

	restoreDropdown := func() {
		a.ui.overlay = overlayForm
		a.ui.form = f
		f.dropdown = dd
		a.ui.overlayInsert = dd.isInsertMode()
	}

	applyCreated := func(rec domain.Record) {
		if multi {
			it := a.createdPickerItem(rec, refFmt)
			if rec.Kind == "project" {
				icon, _, col := a.projectVisual(rec, a.ui.cache.palette)
				it.Label = icon + " " + rec.Title()
				it.Badge = "PROJECT"
				it.Color = col
			} else if rec.Kind == "task" {
				it.Label = "◆ " + rec.Title()
				it.Badge = "TASK"
				it.Color = "amber"
			}
			dd.addCreatedItem(it, true)
			a.ui.overlay = overlayForm
			a.ui.form = f
			f.dropdown = dd
			dd.enterInsertMode()
			a.ui.overlayInsert = true
			a.setStatus("Created & selected "+rec.Kind+" "+rec.Title()+" (Enter to save)", false)
			return
		}
		f.dropdown = nil
		a.ui.overlay = overlayForm
		a.ui.form = f
		a.ui.overlayInsert = false
		a.commitFormFieldValue(f, dd.fieldIndex(), rec.ID)
	}

	createOfKind := func(kind string) {
		if prefill != "" {
			rec, err := a.quickCreateRefRecord(kind, prefill)
			if err != nil {
				a.setStatus("Create "+kind+" failed: "+err.Error(), true)
				return
			}
			applyCreated(rec)
			return
		}
		a.openInput(input.Prompt{
			Title: "New " + kind + " Title",
			Hint:  "Type title · Enter creates " + kind + " & assigns · Esc cancel",
		}, func(val string) {
			trimmed := strings.TrimSpace(val)
			if trimmed == "" {
				restoreDropdown()
				return
			}
			rec, err := a.quickCreateRefRecord(kind, trimmed)
			if err != nil {
				a.setStatus("Create "+kind+" failed: "+err.Error(), true)
				restoreDropdown()
				return
			}
			applyCreated(rec)
		}, restoreDropdown)
	}

	if len(kinds) == 1 {
		createOfKind(kinds[0])
		return true
	}

	choices := make([]picker.Item, 0, len(kinds))
	for _, k := range kinds {
		lbl := "+ New " + k
		if prefill != "" {
			lbl = fmt.Sprintf("+ Create %s: %q", k, prefill)
		}
		choices = append(choices, picker.Item{
			ID:     k,
			Label:  lbl,
			Badge:  "new",
			Detail: "Create new " + k + " & select",
			Color:  "emerald",
		})
	}
	a.openPickerWith(picker.Ask{
		Title: "Create & Select",
		Hint:  "Choose record kind to create (Enter confirm · Esc back)",
		Items: choices,
	}, true, false, func(chosen picker.Item) {
		createOfKind(chosen.ID)
	})
	return true
}
