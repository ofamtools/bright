package app

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/app/autofill"
	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/confirm"
	"ofam.dev/mabuchii/internal/page/data"
	"ofam.dev/mabuchii/internal/page/form"
	"ofam.dev/mabuchii/internal/page/form/entries"
	"ofam.dev/mabuchii/internal/page/form/ruleform"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/page/tasks"
	"ofam.dev/mabuchii/internal/store"
)

func formFieldInt(v any) int { return form.IntValue(v) }

func effectiveFieldType(ps domain.PropertySpec, val any) domain.PropertyType {
	return form.EffectiveFieldType(ps, val)
}

func (u *uiState) schemaFor(kind string) domain.NounSchema {
	for _, sc := range u.cachedSchemas() {
		if sc.Kind == kind {
			return sc
		}
	}
	if sc, ok := store.BuiltinNounSchema(kind); ok {
		return sc
	}
	return domain.NounSchema{Kind: kind}
}

func (l *library) actionTitle(id string) string {
	if l == nil || l.catalog == nil || strings.TrimSpace(id) == "" {
		return ""
	}
	if sp, ok := l.catalog.Get(id); ok {
		return strings.TrimSpace(sp.Title)
	}
	return ""
}

func (l *library) referenceLabel(kind, id string) string {
	if id == "" {
		return ""
	}
	if kind == "action" {
		if title := l.actionTitle(id); title != "" {
			return title
		}
		return id
	}
	ref := domain.Ref{Kind: kind, ID: id}
	if label, ok := l.ui.label(ref); ok {
		return label
	}
	label := id
	if target, ok := l.reads.record(ref); ok {
		label = recordLabel(target, l.ui.schemaFor(kind).EffectiveLabelProp())
	}
	l.ui.setLabel(ref, label)
	return label
}

func recordLabel(rec domain.Record, prop string) string {
	label, _, _ := strings.Cut(strings.TrimSpace(rec.Label(prop)), "\n")
	return truncateTitle(strings.TrimSpace(label), 96)
}

func (l *library) propertyText(r domain.Record, key string, inspect bool) string {
	v, _ := r.Prop(key)
	if r.Kind == "query" && key == "conditions" {
		if sum := domain.QueryConditionSummary(v); sum != "" {
			return sum
		}
	}
	val := form.Summary(v)
	p, ok := l.ui.schemaFor(r.Kind).PropertySpec(key)
	if !ok || p.TargetKind == "" || val == "" {
		return val
	}
	label := l.referenceLabel(p.TargetKind, val)
	if inspect && label != val {
		return label + " (" + val + ")"
	}
	return label
}

func (l *library) formRefLabel(targetKind, id string) string {
	if strings.TrimSpace(id) == "" {
		return "(none)"
	}
	if targetKind == "action" {
		if title := l.actionTitle(id); title != "" && title != id {
			return title + " (" + id + ")"
		}
		return id
	}
	if rec, ok := l.reads.record(domain.Ref{Kind: targetKind, ID: id}); ok {
		return rec.Title()
	}
	return id
}

func (a *App) formRefPickerItems(targetKind string) []picker.Item {
	return a.buildRefPickerItems(targetKind)
}

// recordFields are all properties of a record as fields, and the row that adds one.
func (u *uiState) recordFields(rec domain.Record) []form.Field {
	schema := u.schemaFor(rec.Kind)
	fields := make([]form.Field, 0, len(schema.Properties)+len(rec.Props)+5)
	seen := map[string]bool{}
	for _, ps := range schema.Properties {
		ps = domain.ValueSpec(rec, ps)
		val, _ := rec.Prop(ps.Name)
		if val == nil && ps.Default != nil {
			val = ps.Default
		}
		fields = append(fields, form.FieldOf(ps, val))
		seen[ps.Name] = true
	}

	extraKeys := make([]string, 0, len(rec.Props))
	for k := range rec.Props {
		if !seen[k] {
			extraKeys = append(extraKeys, k)
		}
	}
	sort.Strings(extraKeys)
	for _, k := range extraKeys {
		val := rec.Props[k]
		ps := domain.ValueSpec(rec, domain.PropertySpec{Name: k})
		fields = append(fields, form.FieldOf(ps, val))
		seen[k] = true
	}

	for _, core := range []struct {
		name string
		typ  domain.PropertyType
	}{
		{"id", domain.PropString},
		{"kind", domain.PropString},
		{"createdAt", domain.PropDateTime},
		{"updatedAt", domain.PropDateTime},
	} {
		if !seen[core.name] {
			val, _ := rec.Prop(core.name)
			fields = append(fields, form.Field{
				Name:  core.name,
				Label: core.name,
				Type:  core.typ,
				Value: val,
			})
			seen[core.name] = true
		}
	}

	return append(fields, form.Field{
		Name:     "+add",
		Label:    "+ Add custom property",
		IsAddRow: true,
	})
}

func (a *App) emptyNotice(rec domain.Record) (string, string) {
	return autofill.EmptyNotice(a.ui.settingBool(autofill.EmptyRecordNoticeSetting, true), rec)
}

func (a *App) computeAutofill(kind, parentID, todayOverride string, preset map[string]any) autofill.Result {
	in := autofill.Input{
		Enabled: a.ui.settingBool(autofill.Setting, true), Kind: kind,
		Schema: a.ui.schemaFor(kind), ExplicitPreset: preset, ActiveTag: a.ui.activeTag(),
	}
	if !in.Enabled {
		return autofill.Compute(in)
	}
	if kind == "task" {
		if td := cmp.Or(todayOverride, a.activeTodayFilterDate()); a.markNeeded(td, parentID) {
			in.TodayDate = td
		}
		if a.ui.onPage(pageTasks) || a.ui.tasksModalOpen() {
			p, ok := a.hosted.modal(overlayTasks)
			if !ok {
				p, ok = a.hosted.page(pageTasks)
			}
			if tp, is := p.(*tasks.Page); ok && is {
				in.TasksViewID, in.TasksCustomScope, in.HasTasksCustom = tp.ActiveView(newPageSnapshot(a))
			}
		}
		in.Scope, in.HasScope = a.lib.scopeNeedsMembership(parentID)
	} else {
		in.Scope, in.HasScope = a.lib.activeScopeSpec()
	}
	if kind != "project" && (kind != "task" || parentID == "") {
		in.ActiveProjectID = a.ui.activeProjectID()
	}
	if a.ui.onPage(pageData) {
		if p, ok := a.hosted.page(pageData); ok {
			if dp, is := p.(*data.Page); is {
				in.QueryConditions = dp.ActiveConditions(kind)
			}
		}
	}
	if kind == "checklist_item" {
		if a.ui.checklistModalOpen() {
			if f, ok := a.modalFacts(overlayChecklist); ok {
				in.ActiveChecklistID = f.Extra["checklistId"]
			}
		} else if a.ui.tasksModalOpen() {
			if f, ok := a.modalFacts(overlayTasks); ok {
				in.ActiveChecklistID = f.Extra["checklistId"]
			}
		} else if a.ui.onPage(pageChecklists) {
			if f, ok := a.factsOf(pageChecklists); ok {
				in.ActiveChecklistID = f.Extra["checklistId"]
			}
		}
	}
	return autofill.Compute(in)
}

func (a *App) hydrateRecord(ctx context.Context, rec domain.Record) domain.Record {
	if fresh, err := a.stored(ctx, rec.Ref()); err == nil {
		rec = fresh
	}
	if rec.Kind == "pane" {
		if p, ok := a.livePane(rec.ID); ok {
			rec = a.mail.livePaneRecord(p)
		}
	}
	return rec
}

func (a *App) openRecordForm(rec domain.Record) { a.openRecordFormDialog(rec, false) }

func (a *App) openRecordFormDialog(rec domain.Record, nest bool) {
	rec = a.hydrateRecord(context.Background(), rec)
	fields := a.ui.recordFields(rec)
	startIdx := 0
	if target := map[string]string{"setting": "value", "binding": "key", "page": "pinned"}[rec.Kind]; target != "" {
		if idx := slices.IndexFunc(fields, func(f form.Field) bool { return f.Name == target }); idx >= 0 {
			startIdx = idx
		}
	}
	noticeMsg, noticeTone := a.emptyNotice(rec)
	labelProp := a.ui.schemaFor(rec.Kind).EffectiveLabelProp()
	a.openFormDialog(form.Ask{Record: rec, Fields: fields, StartIdx: startIdx, LabelProp: labelProp, Notice: noticeMsg, NoticeTone: noticeTone}, nest, nil)
}

func (a *App) openFieldDropdown(fieldIdx int, fld form.Field, multi bool) {
	var items []picker.Item
	title := "Select " + fld.Label
	var createKinds []string
	allowCreate := false
	if fld.Type == domain.PropRef && fld.TargetKind != "" {
		items = a.formRefPickerItems(fld.TargetKind)
		a.lib.labelChoices(fld.TargetKind, items)
		enrichDropdownStatusDetail(fld.TargetKind, items)
		title = "Pick " + fld.TargetKind + " for " + fld.Label
		if fld.TargetKind != "action" {
			createKinds = []string{fld.TargetKind}
		}
	} else if fld.Type == domain.PropTags {
		items = a.tagDropdownItems(domain.Strings(fld.Value))
		title = "Tags"
		allowCreate = true
	} else {
		opts := fld.Options
		if len(opts) == 0 {
			opts = domain.Strings(fld.Value)
		}
		for _, opt := range opts {
			items = append(items, picker.Item{ID: opt, Label: opt, Badge: string(fld.Type), Color: opt})
		}
	}

	sel := map[string]bool{}
	if multi {
		for _, v := range domain.Strings(fld.Value) {
			sel[v] = true
		}
	} else if cur := strings.TrimSpace(domain.FormatValue(fld.Value)); cur != "" {
		sel[cur] = true
	}

	startIdx := 0
	if !multi {
		cur := strings.TrimSpace(domain.FormatValue(fld.Value))
		if idx := slices.IndexFunc(items, func(it picker.Item) bool { return it.ID == cur }); idx >= 0 {
			startIdx = idx
		}
	}

	a.openDropdownDialog(form.DropdownAsk{
		FieldIdx:    fieldIdx,
		Title:       title,
		MultiSelect: multi,
		AllowCreate: allowCreate,
		CreateKinds: createKinds,
		Items:       items,
		Selected:    sel,
		StartIdx:    startIdx,
	}, true, nil, nil, nil)
}

func (a *App) commitFormFieldValue(idx int, name string, newVal any) {
	fp, ok := a.over.activeFormPage()
	if !ok {
		return
	}
	rec := a.ensurePersistedRecord(fp.Record())
	updated, did, err := a.setProperty(rec.Ref(), name, newVal)
	if err != nil {
		a.ui.setStatus(err.Error(), true)
		if fp.Flipped() {
			a.tellOpenModal(form.SetError(err.Error()))
		}
		return
	}
	if fp.Flipped() {
		a.closeModal()
	} else if !updated.Ref().IsZero() {
		a.tellOpenModal(form.SyncRecord(updated))
	}
	a.ui.setStatus(did, false)
	a.refreshCacheIfNeeded()
}

func (a *App) applyFormField(idx int, v any) {
	fp, ok := a.over.activeFormPage()
	if !ok {
		return
	}
	a.applyFieldToForm(fp, idx, v)
}

func (a *App) applyFieldToForm(fp *form.Page, idx int, v any) {
	if fp == nil {
		return
	}
	if idx < 0 {
		idx = fp.FieldIndex()
	}
	a.do(fp, form.SetField(idx, v))
	if !fp.IsDraft() && !fp.IsEditing() {
		fields := fp.Fields()
		if idx >= 0 && idx < len(fields) {
			a.commitFormFieldValueFor(fp, idx, fields[idx].Name, v)
		}
	}
}

func (a *App) handleFormUpdate(req form.UpdateRequested) {
	apply := func() {
		popped := a.popDialogOverlay()
		rec := a.ensurePersistedRecord(req.Record)
		if len(req.Changed) == 0 {
			a.refreshRevealedPicker()
			popped.runSaved()
			a.ui.setStatus("No changes", false)
			return
		}
		keys := make([]string, 0, len(req.Changed))
		for k := range req.Changed {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var lastMsg string
		for _, k := range keys {
			updated, did, err := a.setProperty(rec.Ref(), k, req.Changed[k])
			if err != nil {
				a.showDialog(popped, true)
				a.tellOpenModal(form.SetError(err.Error()))
				a.ui.setStatus(err.Error(), true)
				return
			}
			if !updated.Ref().IsZero() {
				rec = updated
			}
			lastMsg = did
		}
		a.refreshCacheIfNeeded()
		a.refreshRevealedPicker()
		popped.runSaved()
		a.ui.setStatus(cmp.Or(lastMsg, fmt.Sprintf("Updated %s %q", rec.Kind, cmp.Or(req.Title, rec.Title()))), false)
	}
	if !req.NeedsConfirm {
		apply()
		return
	}
	sc := a.ui.schemaFor(req.Record.Kind)
	title := cmp.Or(req.Title, req.Record.Title())
	opts := confirm.Options{
		Title:        fmt.Sprintf("Update existing %s %q?", req.Record.Kind, title),
		Badge:        "UPDATE",
		TargetLabel:  title,
		TargetMeta:   req.Record.Ref().String(),
		TargetIcon:   cmp.Or(sc.Icon, "◆"),
		TargetColor:  cmp.Or(sc.Color, "cyan"),
		Body:         fmt.Sprintf("Overwrite existing %s %q in place with your edits? Cancel returns to the form without losing edits.", req.Record.Kind, title),
		ConfirmLabel: "Update",
		CancelLabel:  "Cancel",
	}
	a.pushDialog(overlayConfirm, confirm.Spec(opts), func(answer any) {
		switch answer.(type) {
		case confirm.Accepted:
			apply()
		case confirm.Cancelled:
			a.ui.setStatus("Cancelled", false)
		}
	})
}

func (a *App) handleFormSaveAsNew(req form.SaveAsNewRequested) {
	popped := a.popDialogOverlay()
	res, err := a.execute(context.Background(), "record.create", map[string]any{
		"kind":  req.Kind,
		"props": form.SaveAsNewProps(req.Values),
	})
	if err != nil {
		a.showDialog(popped, true)
		a.tellOpenModal(form.SetError(err.Error()))
		a.ui.setStatus(err.Error(), true)
		return
	}
	a.refreshCacheIfNeeded()
	a.ui.setStatus(res.Message, false)
	if rec, ok := res.Data.(domain.Record); ok && rec.ID != "" {
		if popped.runSavedAsNew(rec) {
			return
		}
	}
	a.refreshRevealedPicker()
	popped.runSaved()
}

func (a *App) allRecordTargetPickerItems() []picker.Item {
	return a.buildAllRecordTargetPickerItems()
}

func (a *App) answerQuestion(rec domain.Record) {
	a.sawDecision(rec)
	if rec.BoolProp(domain.SeveralProp) {
		a.openQuestionsPageFor(rec) // the list below allows one option only
		return
	}
	send := func(val string) {
		if strings.TrimSpace(val) != "" {
			a.runAction("question.answer", map[string]any{"id": rec.ID, "answer": val})
		}
	}
	title := "Answer · " + cmp.Or(strings.TrimSpace(rec.StringProp("title")), rec.Title())
	details := rec.StringProp("details")
	custom := func() {
		a.openInputDialogWithContext(title, details, "Enter answer (g q opens the whole explanation)", rec.StringProp("answer"), send)
	}
	var items []picker.Item
	for _, s := range domain.Strings(rec.Props["choices"]) {
		items = append(items, picker.Item{ID: s, Label: s, Detail: details})
	}
	if len(items) == 0 {
		custom()
		return
	}
	items = append(items, picker.Item{Label: "✎ Custom answer…", Detail: "Type a freeform response"})
	a.openPicker(title, "Select an answer", items, func(it picker.Item) {
		if it.ID == "" {
			custom()
		} else {
			send(it.ID)
		}
	})
}

func needsInput(sp catalog.ActionSpec, args map[string]any) bool {
	for _, p := range sp.Params {
		if p.Required && domain.FormatValue(args[p.Name]) == "" {
			return true
		}
	}
	return false
}

func (a *App) paletteAction(sp catalog.ActionSpec) {
	rec, ok := a.focusedRecord()
	a.paletteActionForTarget(sp, rec, ok)
}

func (a *App) paletteActionForTarget(sp catalog.ActionSpec, rec domain.Record, ok bool) {
	a.ui.setOverlayInsert(false)
	if sp.ID == "record.create" {
		a.openPicker(sp.Title, "Choose noun", a.referenceItems("noun", true), func(it picker.Item) { a.createForm(it.ID) })
		return
	}
	if sp.ID == "record.restore" {
		a.executeBoundAction(sp.ID, nil)
		return
	}
	rec, args := a.commandRecord(sp, rec, ok)
	if ok && commandTakesNoun(sp, rec.Kind) {
		if sp.ID == "record.set" {
			a.openRecordForm(rec)
			return
		}
		if sp.ID == "question.answer" {
			a.answerQuestion(rec)
			return
		}
		if sp.ID == "turn.reply" && rec.Kind == "turn" {
			a.startReply(rec)
			return
		}
	}
	if sp.ID == "record.set" {
		a.pickRecord()
		return
	}
	if sp.Launch != "" && a.handleCatalogLaunchUI(sp.ID, rec, ok, args) {
		a.askAfter(sp, args)
		return
	}
	if needsInput(sp, args) {
		a.actionFormFrom(sp.ID, args)
		return
	}
	a.ui.setStatus("", false)
	a.executeActionForTarget(sp.ID, args, rec, ok)
	a.askAfter(sp, args)
}

func (a *App) pickRecord() {
	a.openDrillPicker("Edit record", "Choose noun (l/enter open)", a.referenceItems("noun", true), func(noun picker.Item) {
		a.pushPicker(noun.Label, "Choose record (h back to nouns)", a.referenceItems(noun.ID, true), false, a.ui.isOverlayInsert(), func(it picker.Item) {
			rec, err := a.stored(context.Background(), domain.Ref{Kind: noun.ID, ID: it.ID})
			if err != nil {
				a.ui.setStatus(err.Error(), true)
				return
			}
			a.openRecordForm(rec)
		})
	})
}

func (a *App) referenceItems(kind string, required bool) []picker.Item {
	if kind == "" {
		return nil
	}
	items := a.formRefPickerItems(kind)
	if required {
		items = items[1:]
	}
	a.lib.labelChoices(kind, items)
	return items
}

// Title already prefers title. Other label properties take precedence
// even if the record also has an unrelated title.
func (l *library) labelChoices(kind string, items []picker.Item) {
	prop := l.ui.schemaFor(kind).EffectiveLabelProp()
	if prop == "title" {
		return
	}
	records, err := l.store.List(context.Background(), domain.Query{Kind: kind})
	if err != nil {
		return
	}
	for _, r := range records {
		l.ui.setLabel(r.Ref(), recordLabel(r, prop))
	}
	for i, it := range items {
		if label, _ := l.ui.label(domain.Ref{Kind: kind, ID: it.ID}); label != "" {
			items[i].Label = label
		}
	}
}

func (a *App) beginDraft(title string, fields []form.Field, required map[string]bool, depends map[string]string, submit func(map[string]any)) {
	a.beginDraftOn(domain.Record{Props: map[string]any{"title": title}}, 0, fields, required, depends, submit)
}

func (a *App) beginDraftOn(rec domain.Record, startIdx int, fields []form.Field, required map[string]bool, depends map[string]string, submit func(map[string]any)) {
	a.beginDraftNotice(rec, startIdx, fields, required, depends, "", "", submit)
}

func (a *App) beginDraftNotice(rec domain.Record, startIdx int, fields []form.Field, required map[string]bool, depends map[string]string, noticeMsg, noticeTone string, submit func(map[string]any)) {
	a.ui.setStatus("", false)
	a.openFormDialog(form.Ask{
		Record: rec, Fields: fields, StartIdx: startIdx, Draft: true, Required: required, Depends: depends, Notice: noticeMsg, NoticeTone: noticeTone,
	}, a.ui.currentOverlay() == overlayForm, submit)
}

func (a *App) createForm(kind string) {
	var preset map[string]any
	if parent, ok := a.openedTask(); kind == "task" && ok {
		preset = map[string]any{"parentId": parent.ID, "level": max(1, parent.IntProp("level")) + 1}
	}
	a.createFormWith(kind, "", preset, nil)
}

// createFormWith asks for every property of a noun. The property lead comes first and has to be
// filled in: without one, that is the label.
func (a *App) createFormWith(kind, lead string, preset map[string]any, onCreated func(domain.Record)) {
	af := a.computeAutofill(kind, domain.FormatValue(preset["parentId"]), "", preset)
	label, fields := autofill.BuildCreateFields(a.ui.schemaFor(kind), lead, af)
	noticeMsg, noticeTone := af.Notice()
	a.beginDraftNotice(domain.Record{Props: map[string]any{"title": "New " + kind}}, 0, fields, map[string]bool{label: true}, nil, noticeMsg, noticeTone, func(values map[string]any) {
		if kind == "task" {
			if td := strings.TrimSpace(domain.FormatValue(values["todayDate"])); td != "" && len(domain.Strings(values["todayHistory"])) == 0 {
				values["todayHistory"] = []string{td}
			}
		}
		callArgs := map[string]any{"kind": kind, "props": values}
		withoutProject := af.ApplyProjectChoice(a.ui.schemaFor(kind), values, callArgs)
		if onCreated == nil {
			a.runAction("record.create", callArgs)
			return
		}
		res, err := a.execute(context.Background(), "record.create", callArgs)
		if err != nil {
			a.ui.setStatus(err.Error(), true)
			return
		}
		a.ui.setStatus(res.Message, false)
		if rec, ok := res.Data.(domain.Record); ok && rec.ID != "" {
			if rec.Kind == "task" {
				a.applyActiveScopeToTaskRecord(context.Background(), rec, withoutProject)
			}
			onCreated(rec)
		}
	})
}

func (a *App) actionForm(id string, args map[string]any) {
	if a.ui.onPage(pageResult) {
		a.actionFormFrom(id, args)
		return
	}
	if id == "tag.customize" && a.tagForm(args) {
		return
	}
	sp, _ := a.catalog.Get(id)
	a.actionFormFor(sp, args, nil, func(values map[string]any) { a.confirmOrRunAction(id, values) })
}

// actionFormFrom opens the form on the Result page.
func (a *App) actionFormFrom(id string, args map[string]any) {
	sp, _ := a.actionSpec(id)
	place := func(fields int) { a.askOnResult(sp, args, fields, domain.FormatValue(args["id"]) != "") }
	a.actionFormFor(sp, args, place, func(values map[string]any) { a.confirmOrRunAction(id, values) })
}

// actionFormFor asks for the arguments of an action. One choice alone is a plain list.
// place, if any, makes room for the form.
func (a *App) actionFormFor(sp catalog.ActionSpec, args map[string]any, place func(fields int), submit func(map[string]any)) {
	required := map[string]bool{}
	depends := map[string]string{}
	var fields []form.Field
	for _, p := range sp.Params {
		typ := domain.PropertyType(p.Type)
		if len(p.Enum) > 0 && typ != domain.PropRef {
			typ = domain.PropEnum
		}
		v, ok := args[p.Name]
		if !ok {
			v = p.Default
			if v == nil && p.Name == "harness" {
				v = a.ui.defaultHarness()
			}
		}
		if p.TargetKindFrom != "" {
			depends[p.Name] = p.TargetKindFrom
		}
		required[p.Name] = p.Required
		target := p.TargetKind
		if p.TargetKindFrom != "" {
			target = domain.FormatValue(args[p.TargetKindFrom])
		}
		if typ == domain.PropJSON && v == nil && p.Multiple {
			v = []any{}
		}
		label := p.Name
		if place != nil {
			label = domain.HumanName(p.Name)
		}
		fields = append(fields, form.Field{Name: p.Name, Label: label, Type: typ, Options: p.Enum, TargetKind: target, Value: v})
	}
	if len(fields) == 1 {
		f := fields[0]
		switch f.Type {
		case domain.PropRef, domain.PropEnum, domain.PropBool:
			items := a.fieldItems(f, required[f.Name])
			hint := "Choose " + f.Name
			noticeMsg, noticeTone, paneHint := panePickerFeedback(sp.ID, f.TargetKind, items)
			if paneHint != "" {
				hint = paneHint
			}
			a.openPickerWith(picker.Ask{
				Title:      sp.Title,
				Hint:       hint,
				Notice:     noticeMsg,
				NoticeTone: noticeTone,
				Items:      items,
				Insert:     true,
				TargetKind: f.TargetKind,
			}, false, false, func(it picker.Item) {
				var v any = it.ID
				if f.Type == domain.PropBool {
					v = domain.Truthy(v)
				}
				submit(map[string]any{f.Name: v})
			})
			if f.Type == domain.PropRef && f.TargetKind != "" {
				a.enablePickerCreate(f.TargetKind)
			}
			return
		}
	}
	if place != nil {
		place(len(fields) + 1)
	}
	a.beginDraft(sp.Title, fields, required, depends, submit)
}

func (a *App) fieldItems(f form.Field, required bool) []picker.Item {
	if f.Type == domain.PropRef {
		return a.referenceItems(f.TargetKind, required)
	}
	options := f.Options
	if f.Type == domain.PropBool {
		options = []string{"true", "false"}
	}
	var items []picker.Item
	for _, s := range options {
		items = append(items, picker.Item{ID: s, Label: s})
	}
	return items
}

func textField(name, label string, value any) form.Field {
	return form.Field{Name: name, Label: label, Type: domain.PropString, Value: value}
}

func (a *App) customProperty() {
	fp, ok := a.over.activeFormPage()
	if !ok {
		return
	}
	rec := fp.Record()
	a.beginDraft("New property", []form.Field{textField("key", "Property Name", ""), textField("value", "Value", "")}, map[string]bool{"key": true}, nil, func(v map[string]any) {
		rec := a.ensurePersistedRecord(rec)
		a.runAction("record.set", map[string]any{"kind": rec.Kind, "id": rec.ID, "key": v["key"], "value": v["value"]})
		if _, isErr := a.ui.status(); !isErr {
			if fp, ok := a.over.activeFormPage(); ok && fp.Record().Ref() == rec.Ref() {
				a.closeModal()
			}
			a.openRecordFormDialog(rec, a.over.dialogOpen())
		}
	})
}

// editEntries works on copies, so cancellation never changes the parent.
// Entries are edited directly with enter, added with n, and removed with d (no fake action rows).
func (a *App) editEntries(fieldIdx int, field form.Field) {
	parentForm, _ := a.over.activeFormPage()
	field, isRules := a.ruleField(field)
	props := a.ui.schemaFor(field.Of).Properties
	if isRules {
		a.editRules(ruleform.New(field.Label, props, field.Value), func(rules []any) { a.applyFieldToForm(parentForm, fieldIdx, rules) })
		return
	}
	obj, list, _ := entries.Read(field)
	buildItems := func() []picker.Item {
		cur := field
		if list != nil {
			cur.Value = list
		} else {
			cur.Value = obj
		}
		_, _, rows := entries.Read(cur)
		return entries.WithRules(field, obj, props, rows)
	}
	save := func() {
		if list != nil {
			a.applyFieldToForm(parentForm, fieldIdx, slices.Clone(list))
		} else {
			cp := make(map[string]any, len(obj))
			for k, v := range obj {
				cp[k] = v
			}
			a.applyFieldToForm(parentForm, fieldIdx, cp)
		}
		a.tellOpenModal(picker.Refresh())
	}
	listNoun := ""
	if list != nil && field.ListOf != "" && field.ListOf != domain.ListOfFolders {
		if sc := a.ui.schemaFor(field.ListOf); sc.Kind != "" {
			listNoun = sc.Kind
		}
	}
	openEntryDraft := func(it picker.Item, isAdd bool) {
		if list != nil && listNoun != "" && isAdd {
			recItems := a.referenceItems(listNoun, true)
			a.openNestedPicker("Add "+listNoun, "Choose "+listNoun+" to append", recItems, func(chosen picker.Item) {
				if chosen.ID != "" {
					list = append(list, chosen.ID)
					save()
				}
			})
			return
		}
		if field.Of != "" && !isAdd && it.ID == ruleform.Prop {
			a.editRules(ruleform.New(domain.FormatValue(obj["name"]), props, obj[it.ID]), func(rules []any) {
				if obj[it.ID] = rules; len(rules) == 0 {
					delete(obj, it.ID)
				}
				save()
			})
			return
		}
		var fields []form.Field
		var req map[string]bool
		var value any
		idx := len(list)
		if list == nil {
			keyVal := ""
			if !isAdd {
				keyVal = it.ID
				value = obj[it.ID]
			}
			fields = append(fields, textField("key", "Key", keyVal))
			req = map[string]bool{"key": true}
		} else if !isAdd {
			idx, _ = strconv.Atoi(it.ID)
			if idx >= 0 && idx < len(list) {
				value = list[idx]
			}
		}
		val := textField("value", "Value", value)
		val.Of = field.Of
		if form.Structured(val) {
			val.Type = domain.PropJSON
		} else if field.ListOf == domain.ListOfFolders {
			val.Type = domain.PropDir
		} else if listNoun != "" {
			val.Type = domain.PropRef
			val.TargetKind = listNoun
		}
		fields = append(fields, val)
		title := "Edit Entry"
		if isAdd {
			title = "Add Entry"
		}
		a.ui.setStatus("", false)
		a.openFormDialog(form.Ask{
			Record: domain.Record{Props: map[string]any{"title": title}}, Fields: fields, StartIdx: 0, Draft: true, Required: req,
		}, true, func(v map[string]any) {
			next := v["value"]
			if s, ok := next.(string); ok && !val.Type.IsPlace() && val.Type != domain.PropRef {
				next = entries.Scalar(s)
			}
			if list != nil {
				if isAdd || idx >= len(list) {
					list = append(list, next)
				} else {
					list[idx] = next
				}
			} else {
				if !isAdd {
					delete(obj, it.ID)
				}
				obj[domain.FormatValue(v["key"])] = next
			}
			save()
		})
	}

	rowKeys := []picker.RowKey{
		{Key: "n", Label: "add", Name: "add", Empty: true},
		{Key: "d", Label: "remove", Name: "remove"},
	}
	hints := []page.KeyHint{{Key: "enter", Label: "edit"}}
	for _, k := range rowKeys {
		hints = append(hints, page.KeyHint{Key: k.Key, Label: k.Label})
	}
	hints = append(hints, page.KeyHint{Key: "/", Label: "filter"}, page.KeyHint{Key: "esc", Label: "done"})

	a.openKeyedPicker(picker.Ask{
		Title:      field.Label,
		Hint:       page.FormatKeyHint(nil, " · ", hints...),
		Items:      buildItems(),
		Reload:     buildItems,
		EnterLabel: "edit",
		KeepOpen:   true,
		RowKeys:    rowKeys,
	}, true, true, func(it picker.Item) {
		openEntryDraft(it, false)
	}, func(it picker.Item, action string) {
		switch action {
		case "add":
			openEntryDraft(picker.Item{}, true)
		case "remove":
			if list != nil {
				if i, err := strconv.Atoi(it.ID); err == nil && i >= 0 && i < len(list) {
					list = append(list[:i], list[i+1:]...)
					save()
				}
			} else if it.ID != "" {
				delete(obj, it.ID)
				save()
			}
		}
	})
}
