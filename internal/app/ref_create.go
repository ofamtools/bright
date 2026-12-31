package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/confirm"
	"ofam.dev/mabuchii/internal/page/form"
	"ofam.dev/mabuchii/internal/page/input"
	"ofam.dev/mabuchii/internal/page/picker"
)

// enablePickerCreate attaches create-and-assign support (ctrl+s / alt+n / Normal n)
// to the active picker, passing the newly created record's ID.
func (a *App) enablePickerCreate(kinds ...string) {
	if a.ui.showsOverlay(overlayPicker) && a.over.dialogOpen() {
		a.tellOpenModal(picker.AllowCreate(kinds, false))
	}
}

// enablePickerCreateRef attaches create-and-assign support (ctrl+s / alt+n / Normal n)
// to the active picker, passing "kind:id" for mixed-kind pickers.
func (a *App) enablePickerCreateRef(kinds ...string) {
	if a.ui.showsOverlay(overlayPicker) && a.over.dialogOpen() {
		a.tellOpenModal(picker.AllowCreate(kinds, true))
	}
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
		res, err := a.execute(ctx, actionID, args)
		if err != nil {
			return domain.Record{}, err
		}
		if rec, ok := res.Data.(domain.Record); ok && rec.ID != "" {
			return rec, nil
		}
		return domain.Record{}, fmt.Errorf("%s did not return created record", actionID)
	}

	activeProj := a.ui.activeProjectID()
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
		if activeProj != "" {
			args["projectId"] = activeProj
		}
		if td := a.activeTodayFilterDate(); td != "" {
			args["todayDate"] = td
		}
		resRecord, err = execCreate("task.create", args)
		if err == nil && resRecord.ID != "" {
			a.applyActiveScopeToTaskRecord(ctx, resRecord, false)
		}

	case "project":
		resRecord, err = execCreate("project.create", map[string]any{"title": title})

	case "pane":
		args := map[string]any{
			"title":   title,
			"harness": a.ui.defaultHarness(),
		}
		if activeProj != "" {
			args["projectId"] = activeProj
		}
		resRecord, err = execCreate("pane.spawn", args)

	case "step":
		resRecord, err = execCreate("step.create", map[string]any{
			"name":     title,
			"stepKind": "agent",
			"harness":  a.ui.defaultHarness(),
		})

	case "tag":
		resRecord, err = execCreate("tag.create", map[string]any{"name": domain.NormalizeTagName(title)})

	case "command":
		args := map[string]any{
			"title":   title,
			"command": title,
		}
		if activeProj != "" {
			args["projectId"] = activeProj
		}
		resRecord, err = execCreate("command.create", args)

	case "link":
		props := map[string]any{"title": title}
		if strings.HasPrefix(title, "http://") || strings.HasPrefix(title, "https://") {
			props["url"] = title
		}
		args := map[string]any{"kind": "link", "props": props}
		if activeProj != "" {
			args["projectId"] = activeProj
		}
		resRecord, err = execCreate("record.create", args)

	case "dir":
		props := map[string]any{"title": title, "path": title}
		args := map[string]any{"kind": "dir", "props": props}
		if activeProj != "" {
			args["projectId"] = activeProj
		}
		resRecord, err = execCreate("record.create", args)

	default:
		args := map[string]any{
			"kind":  kind,
			"props": map[string]any{"title": title},
		}
		if activeProj != "" {
			args["projectId"] = activeProj
		}
		resRecord, err = execCreate("record.create", args)
	}
	if err != nil {
		return domain.Record{}, err
	}
	a.reloadCache()
	return resRecord, nil
}

func (u *uiState) createdPickerItem(rec domain.Record, refFormat bool) picker.Item {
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
		Color:  cmp.Or(u.nounColorName(rec.Kind), "emerald"),
	}
}

// triggerPickerCreate handles ctrl+s / alt+n / Normal n inside any ref-assignment picker.
func (a *App) triggerPickerCreate(req picker.Create, isDrill bool, onSelect func(picker.Item)) {
	if len(req.Kinds) == 0 {
		return
	}
	prefill := req.Query
	deliver := func(rec domain.Record) {
		it := a.ui.createdPickerItem(rec, req.RefFormat)
		if isDrill {
			a.ui.setOverlayInsert(req.Insert)
			if onSelect != nil {
				onSelect(it)
			}
			return
		}
		a.closePicker()
		if onSelect != nil {
			onSelect(it)
		}
	}

	createOfKind := func(kind string) {
		if prefill != "" {
			if req.AskFirst {
				a.askCreateMissingPickerItem(kind, prefill, deliver)
				return
			}
			rec, err := a.quickCreateRefRecord(kind, prefill)
			if err != nil {
				a.ui.setStatus("Create "+kind+" failed: "+err.Error(), true)
				return
			}
			deliver(rec)
			return
		}
		a.openInput(input.Prompt{
			Title: "New " + kind + " Title",
			Hint:  "Type title · Enter creates " + kind + " & assigns · Esc cancel",
		}, true, func(val string) {
			trimmed := strings.TrimSpace(val)
			if trimmed == "" {
				return
			}
			rec, err := a.quickCreateRefRecord(kind, trimmed)
			if err != nil {
				a.ui.setStatus("Create "+kind+" failed: "+err.Error(), true)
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
		Hint:      "Choose record kind to create (" + page.JoinHints(page.Hint("confirm", "Enter"), page.Hint("back", "h")) + ")",
		Items:     choices,
		HasParent: true,
	}, true, true, func(chosen picker.Item) {
		createOfKind(chosen.ID)
	})
}

func (a *App) askCreateMissingPickerItem(kind, title string, deliver func(domain.Record)) {
	noun := strings.ReplaceAll(kind, "_", " ")
	opts := confirm.Options{
		Title:          fmt.Sprintf("Create %s %q?", noun, title),
		Badge:          "CREATE",
		TargetLabel:    title,
		TargetMeta:     "New " + noun,
		TargetColor:    cmp.Or(a.ui.nounColorName(kind), "emerald"),
		Body:           fmt.Sprintf("No matching %s was found. Create %q and select it now?", noun, title),
		ConfirmLabel:   "Create & select",
		CancelLabel:    "Cancel",
		DefaultConfirm: true,
	}
	a.pushDialog(overlayConfirm, confirm.Spec(opts), func(answer any) {
		if _, ok := answer.(confirm.Accepted); !ok {
			return
		}
		rec, err := a.quickCreateRefRecord(kind, title)
		if err != nil {
			a.ui.setStatus("Create "+kind+" failed: "+err.Error(), true)
			return
		}
		deliver(rec)
	})
}

// triggerDropdownCreate handles ctrl+s / alt+n / Normal n inside any ref-assignment dropdown.
func (a *App) triggerDropdownCreate(req form.DropdownCreate) {
	if len(req.Kinds) == 0 {
		return
	}
	prefill := req.Query
	applyCreated := func(rec domain.Record) {
		if req.Multi {
			it := a.ui.createdPickerItem(rec, req.RefFormat)
			if rec.Kind == "project" {
				icon, _, col := a.projectVisual(rec, a.ui.currentPalette())
				it.Label = icon + " " + rec.Title()
				it.Badge = "PROJECT"
				it.Color = col
			} else if rec.Kind == "task" {
				it.Label = "◆ " + rec.Title()
				it.Badge = "TASK"
				it.Color = "amber"
			}
			a.tellOpenModal(form.AddDropdownItem(it, true))
			a.ui.setStatus("Created & selected "+rec.Kind+" "+rec.Title()+" (Enter to save)", false)
			return
		}
		a.closeModal()
		a.applyFormField(req.FieldIdx, rec.ID)
	}

	createOfKind := func(kind string) {
		if prefill != "" {
			rec, err := a.quickCreateRefRecord(kind, prefill)
			if err != nil {
				a.ui.setStatus("Create "+kind+" failed: "+err.Error(), true)
				return
			}
			applyCreated(rec)
			return
		}
		a.openInput(input.Prompt{
			Title: "New " + kind + " Title",
			Hint:  "Type title · Enter creates " + kind + " & assigns · Esc cancel",
		}, true, func(val string) {
			trimmed := strings.TrimSpace(val)
			if trimmed == "" {
				return
			}
			rec, err := a.quickCreateRefRecord(kind, trimmed)
			if err != nil {
				a.ui.setStatus("Create "+kind+" failed: "+err.Error(), true)
				return
			}
			applyCreated(rec)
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
}
