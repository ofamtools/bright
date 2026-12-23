package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"

	"bright/internal/domain"
	"bright/internal/textedit"
)

// enablePickerCreate attaches create-and-assign support (ctrl+s / alt+n / Normal n)
// to the active pickerDialog, passing the newly created record's ID.
func (a *App) enablePickerCreate(kinds ...string) {
	if a.ui.picker == nil {
		return
	}
	a.ui.picker.createKinds = sanitizeCreateKinds(kinds)
	a.ui.picker.createRefFormat = false
}

// enablePickerCreateRef attaches create-and-assign support (ctrl+s / alt+n / Normal n)
// to the active pickerDialog, passing "kind:id" for mixed-kind pickers.
func (a *App) enablePickerCreateRef(kinds ...string) {
	if a.ui.picker == nil {
		return
	}
	a.ui.picker.createKinds = sanitizeCreateKinds(kinds)
	a.ui.picker.createRefFormat = true
}

func sanitizeCreateKinds(kinds []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, k := range kinds {
		k = strings.ToLower(strings.TrimSpace(k))
		if k == "" || k == "noun" || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, k)
	}
	return out
}

func createKindLabel(kinds []string) string {
	if len(kinds) == 0 {
		return ""
	}
	if len(kinds) == 1 {
		return kinds[0]
	}
	return strings.Join(kinds, "/")
}

func createFooterSuffix(kinds []string, insertMode bool) string {
	lbl := createKindLabel(kinds)
	if lbl == "" {
		return ""
	}
	if insertMode {
		return " · ctrl+s/alt+n new " + lbl
	}
	return " · n new " + lbl
}

func createEmptyHint(baseMsg string, kinds []string, query string) string {
	lbl := createKindLabel(kinds)
	if lbl == "" {
		return baseMsg
	}
	q := strings.TrimSpace(query)
	if q != "" {
		return fmt.Sprintf("%s  ·  ctrl+s / alt+n (or esc n) to create %s %q", baseMsg, lbl, truncateTitle(q, 28))
	}
	return fmt.Sprintf("%s  ·  ctrl+s / alt+n (or esc n) to create new %s", baseMsg, lbl)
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
	a.ui.cache.epoch = -1
	a.refreshCacheIfNeeded()
	return resRecord, nil
}

func (a *App) createdPickerItem(rec domain.Record, refFormat bool) pickerItem {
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
	return pickerItem{
		id:     id,
		label:  rec.Title(),
		badge:  badge,
		detail: rec.ID,
		color:  cmp.Or(a.nounColorName(rec.Kind), "emerald"),
	}
}

// triggerPickerCreate handles ctrl+s / alt+n / Normal n inside any ref-assignment pickerDialog.
// If the filter buffer already contains text, it creates immediately (or lets the user pick
// which kind when multiple kinds are allowed); otherwise it prompts for a title and assigns.
func (a *App) triggerPickerCreate(p *pickerDialog) bool {
	if p == nil || len(p.createKinds) == 0 {
		return false
	}
	prefill := strings.TrimSpace(a.ui.overlayBuf.String())
	keepInsert := a.ui.overlayInsert
	isDrill := p.canDrill
	nested := p.nested
	refFmt := p.createRefFormat
	fn := p.onSelect

	restorePicker := func() {
		a.ui.overlay = overlayPicker
		a.ui.picker = p
		a.ui.overlayBuf.Set(prefill)
		a.ui.overlayInsert = keepInsert
	}

	deliver := func(rec domain.Record) {
		it := a.createdPickerItem(rec, refFmt)
		if isDrill {
			a.ui.overlay = overlayPicker
			a.ui.picker = p
			a.ui.overlayInsert = keepInsert
			if fn != nil {
				fn(it)
			}
			if a.ui.overlay == overlayPicker && a.ui.picker != nil && a.ui.picker != p {
				a.ui.overlayInsert = keepInsert
			}
			return
		}
		if nested && a.ui.form != nil {
			a.ui.overlay = overlayForm
			a.ui.overlayInsert = false
		}
		if fn != nil {
			fn(it)
		}
	}

	createOfKind := func(kind string) {
		if prefill != "" {
			rec, err := a.quickCreateRefRecord(kind, prefill)
			if err != nil {
				a.setStatus("Create "+kind+" failed: "+err.Error(), true)
				return
			}
			if !isDrill {
				a.closePicker()
			}
			deliver(rec)
			return
		}
		a.ui.picker = nil
		a.ui.overlay = overlayInput
		a.ui.overlayInsert = true
		a.ui.dialog = &inputDialog{
			title: "New " + kind + " Title",
			hint:  "Type title · Enter creates " + kind + " & assigns · Esc cancel",
			buf:   textedit.New(""),
			onSubmit: func(val string) {
				trimmed := strings.TrimSpace(val)
				if trimmed == "" {
					restorePicker()
					return
				}
				rec, err := a.quickCreateRefRecord(kind, trimmed)
				if err != nil {
					a.setStatus("Create "+kind+" failed: "+err.Error(), true)
					restorePicker()
					return
				}
				deliver(rec)
			},
			onCancel: restorePicker,
		}
	}

	if len(p.createKinds) == 1 {
		createOfKind(p.createKinds[0])
		return true
	}

	// Multiple target kinds (e.g. project / task): let user pick which kind to create.
	choices := make([]pickerItem, 0, len(p.createKinds))
	for _, k := range p.createKinds {
		lbl := "+ New " + k
		if prefill != "" {
			lbl = fmt.Sprintf("+ Create %s: %q", k, prefill)
		}
		choices = append(choices, pickerItem{
			id:     k,
			label:  lbl,
			badge:  "new",
			detail: "Create new " + k + " & assign",
			color:  "emerald",
		})
	}
	a.pushPicker("Create & Assign", "Choose record kind to create (Enter confirm · h back)", choices, false, false, func(chosen pickerItem) {
		createOfKind(chosen.id)
	})
	return true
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
				it.label = icon + " " + rec.Title()
				it.badge = "PROJECT"
				it.color = col
			} else if rec.Kind == "task" {
				it.label = "◆ " + rec.Title()
				it.badge = "TASK"
				it.color = "amber"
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
		a.ui.overlay = overlayInput
		a.ui.overlayInsert = true
		a.ui.dialog = &inputDialog{
			title: "New " + kind + " Title",
			hint:  "Type title · Enter creates " + kind + " & assigns · Esc cancel",
			buf:   textedit.New(""),
			onSubmit: func(val string) {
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
			},
			onCancel: restoreDropdown,
		}
	}

	if len(kinds) == 1 {
		createOfKind(kinds[0])
		return true
	}

	choices := make([]pickerItem, 0, len(kinds))
	for _, k := range kinds {
		lbl := "+ New " + k
		if prefill != "" {
			lbl = fmt.Sprintf("+ Create %s: %q", k, prefill)
		}
		choices = append(choices, pickerItem{
			id:     k,
			label:  lbl,
			badge:  "new",
			detail: "Create new " + k + " & select",
			color:  "emerald",
		})
	}
	a.openPicker("Create & Select", "Choose record kind to create (Enter confirm · Esc back)", choices, func(chosen pickerItem) {
		createOfKind(chosen.id)
	})
	a.ui.picker.nested = true
	a.ui.overlayInsert = false
	return true
}
