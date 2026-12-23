package app

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"bright/internal/catalog"
	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/render"
	"bright/internal/textedit"
	"bright/internal/vt"
)

// Drafts share the live record form widgets. Their values stay local until
// submission, including when editing a collection inside a larger form.
type formDraft struct {
	parent   *recordForm
	previous *formDraft
	required map[string]bool
	depends  map[string]string
	submit   func(map[string]any)
}

func (a *App) schemaFor(kind string) domain.NounSchema {
	for _, sc := range a.ui.cache.schemas {
		if sc.Kind == kind {
			return sc
		}
	}
	return domain.NounSchema{Kind: kind}
}

func (a *App) referenceLabel(kind, id string) string {
	if id == "" {
		return ""
	}
	ref := domain.Ref{Kind: kind, ID: id}
	if label, ok := a.ui.cache.labels[ref]; ok {
		return label
	}
	label := id
	if target, err := a.store.Get(context.Background(), ref); err == nil {
		label = recordLabel(target, a.schemaFor(kind).EffectiveLabelProp())
	}
	a.ui.cache.labels[ref] = label
	return label
}

func recordLabel(rec domain.Record, prop string) string {
	label, _, _ := strings.Cut(strings.TrimSpace(rec.Label(prop)), "\n")
	return truncateTitle(strings.TrimSpace(label), 96)
}

func (a *App) propertyText(r domain.Record, key string, inspect bool) string {
	v, _ := r.Prop(key)
	val := summary(v)
	p, ok := a.schemaFor(r.Kind).PropertySpec(key)
	if !ok || p.TargetKind == "" || val == "" {
		return val
	}
	label := a.referenceLabel(p.TargetKind, val)
	if inspect && label != val {
		return label + " (" + val + ")"
	}
	return label
}

func summary(v any) string {
	switch x := v.(type) {
	case map[string]any:
		return fmt.Sprintf("%d entries", len(x))
	case []any:
		return fmt.Sprintf("%d items", len(x))
	case []string:
		return fmt.Sprintf("%d items", len(x))
	}
	return domain.FormatValue(v)
}

func questionFullText(rec domain.Record) string {
	if s := strings.TrimSpace(rec.StringProp("title")); s != "" {
		return s
	}
	return rec.Title()
}

func (a *App) answerQuestion(rec domain.Record) {
	send := func(val string) {
		if strings.TrimSpace(val) != "" {
			a.runAction("question.answer", map[string]any{"id": rec.ID, "answer": val})
		}
	}
	title := "Answer · " + questionFullText(rec)
	details := rec.StringProp("details")
	custom := func() {
		a.openInputDialogWithContext(title, details, "Enter answer (g q opens the grouped Questions page)", rec.StringProp("answer"), send)
	}
	var items []pickerItem
	for _, s := range extractStringSlice(rec.Props["choices"]) {
		items = append(items, pickerItem{id: s, label: s, detail: details})
	}
	if len(items) == 0 {
		custom()
		return
	}
	items = append(items, pickerItem{label: "✎ Custom answer…", detail: "Type a freeform response"})
	a.openPicker(title, "Select an answer", items, func(it pickerItem) {
		if it.id == "" {
			custom()
		} else {
			send(it.id)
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
	a.ui.overlayInsert = false
	if sp.ID == "record.create" {
		a.openPicker(sp.Title, "Choose noun", a.referenceItems("noun", true), func(it pickerItem) { a.createForm(it.id) })
		return
	}
	if sp.ID == "record.restore" {
		a.executeBoundAction(sp.ID, nil)
		return
	}
	args := map[string]any{}
	if ok && (sp.Noun == rec.Kind || sp.Noun == "record" || sp.Noun == "relation" || sp.Noun == "slack" && rec.Kind == "slack_message") {
		for _, p := range sp.Params {
			if p.Name == "id" && p.Type == "ref" {
				args[p.Name] = rec.ID
			}
			if p.Name == "kind" && p.Type == "ref" {
				args[p.Name] = rec.Kind
			}
		}
		if sp.ID == "record.set" {
			a.openRecordForm(rec)
			return
		}
		if sp.ID == "question.answer" {
			a.answerQuestion(rec)
			return
		}
		if sp.ID == "turn.reply" && rec.Kind == "turn" {
			a.startFeedReply(rec)
			return
		}
	}
	if sp.ID == "record.set" {
		a.pickRecord()
		return
	}
	if needsInput(sp, args) {
		a.actionForm(sp.ID, args)
		return
	}
	a.executeActionForTarget(sp.ID, args, rec, ok)
}

func (a *App) pickRecord() {
	a.openDrillPicker("Edit record", "Choose noun (l/enter open)", a.referenceItems("noun", true), func(noun pickerItem) {
		a.pushPicker(noun.label, "Choose record (h back to nouns)", a.referenceItems(noun.id, true), false, a.ui.overlayInsert, func(it pickerItem) {
			rec, err := a.store.Get(context.Background(), domain.Ref{Kind: noun.id, ID: it.id})
			if err != nil {
				a.setStatus(err.Error(), true)
				return
			}
			a.openRecordForm(rec)
		})
	})
}

func (a *App) referenceItems(kind string, required bool) []pickerItem {
	if kind == "" {
		return nil
	}
	items := a.formRefPickerItems(kind)
	if required {
		items = items[1:]
	}
	a.labelChoices(kind, items)
	return items
}

// Title already prefers title. Other label properties take precedence
// even if the record also has an unrelated title.
func (a *App) labelChoices(kind string, items []pickerItem) {
	prop := a.schemaFor(kind).EffectiveLabelProp()
	if prop == "title" {
		return
	}
	records, err := a.store.List(context.Background(), domain.Query{Kind: kind})
	if err != nil {
		return
	}
	for _, r := range records {
		a.ui.cache.labels[r.Ref()] = recordLabel(r, prop)
	}
	for i, it := range items {
		if label := a.ui.cache.labels[domain.Ref{Kind: kind, ID: it.id}]; label != "" {
			items[i].label = label
		}
	}
}

func (a *App) beginDraft(title string, fields []formField, d *formDraft) {
	if a.ui.overlay == overlayForm {
		d.parent = a.ui.form
		d.previous = a.ui.draft
	}
	fields = append(fields, formField{isAddRow: true, label: "✓ Submit"})
	a.ui.form = &recordForm{fields: fields, rec: domain.Record{Props: map[string]any{"title": title}}, editBuf: textedit.New("")}
	a.ui.draft = d
	a.ui.overlay = overlayForm
	a.ui.overlayInsert = false
	a.setStatus("", false)
}

func (a *App) endDraft() {
	d := a.ui.draft
	a.ui.form, a.ui.draft = d.parent, d.previous
	a.ui.overlayInsert = false
	if d.parent == nil {
		a.ui.overlay = overlayNone
	}
}

func (a *App) createForm(kind string) {
	sc := a.schemaFor(kind)
	label := sc.EffectiveLabelProp()
	fields := []formField{{name: label, label: label, propType: domain.PropString}}
	todayAuto := ""
	if kind == "task" {
		todayAuto = a.activeTodayFilterDate()
	}
	for _, p := range sc.Properties {
		defVal := p.Default
		if p.Name == "harness" && p.TargetKind == "harness" && domain.FormatValue(defVal) == "claude" {
			defVal = nil
		}
		if todayAuto != "" && p.Name == "todayDate" && domain.FormatValue(defVal) == "" {
			defVal = todayAuto
		}
		f := formField{name: p.Name, label: p.Label, propType: effectiveFieldType(p, defVal), targetKind: p.TargetKind, options: p.Options, value: defVal}
		if f.label == "" {
			f.label = f.name
		}
		if p.Name == label {
			fields[0] = f
		} else {
			fields = append(fields, f)
		}
	}
	a.beginDraft("New "+kind, fields, &formDraft{required: map[string]bool{label: true}, submit: func(values map[string]any) {
		if kind == "task" {
			if td := strings.TrimSpace(domain.FormatValue(values["todayDate"])); td != "" {
				if _, hasHist := values["todayHistory"]; !hasHist {
					values["todayHistory"] = []string{td}
				}
			}
		}
		a.runAction("record.create", map[string]any{"kind": kind, "props": values})
	}})
}

func (a *App) actionForm(id string, args map[string]any) {
	sp, _ := a.catalog.Get(id)
	d := &formDraft{required: map[string]bool{}, depends: map[string]string{}}
	var fields []formField
	for _, p := range sp.Params {
		typ := domain.PropertyType(p.Type)
		if len(p.Enum) > 0 && typ != domain.PropRef {
			typ = domain.PropEnum
		}
		v, ok := args[p.Name]
		if !ok {
			v = p.Default
			if v == nil && p.Name == "harness" {
				v = a.defaultHarness()
			}
		}
		if p.TargetKindFrom != "" {
			d.depends[p.Name] = p.TargetKindFrom
		}
		d.required[p.Name] = p.Required
		target := p.TargetKind
		if p.TargetKindFrom != "" {
			target = domain.FormatValue(args[p.TargetKindFrom])
		}
		if typ == domain.PropJSON && v == nil && p.Multiple {
			v = []any{}
		}
		fields = append(fields, formField{name: p.Name, label: p.Name, propType: typ, options: p.Enum, targetKind: target, value: v})
	}
	d.submit = func(values map[string]any) { a.confirmOrRunAction(id, values) }
	if len(fields) == 1 {
		f := fields[0]
		switch f.propType {
		case domain.PropRef, domain.PropEnum, domain.PropBool:
			a.openPicker(sp.Title, "Choose "+f.name, a.fieldItems(f, d.required[f.name]), func(it pickerItem) {
				var v any = it.id
				if f.propType == domain.PropBool {
					v = formFieldBool(v)
				}
				d.submit(map[string]any{f.name: v})
			})
			if f.propType == domain.PropRef && f.targetKind != "" {
				a.enablePickerCreate(f.targetKind)
			}
			return
		}
	}
	a.beginDraft(sp.Title, fields, d)
}

func (a *App) fieldItems(f formField, required bool) []pickerItem {
	if f.propType == domain.PropRef {
		return a.referenceItems(f.targetKind, required)
	}
	options := f.options
	if f.propType == domain.PropBool {
		options = []string{"true", "false"}
	}
	var items []pickerItem
	for _, s := range options {
		items = append(items, pickerItem{id: s, label: s})
	}
	return items
}

func (a *App) submitDraft() {
	f, d := a.ui.form, a.ui.draft
	values := map[string]any{}
	for i, field := range f.fields {
		if field.isAddRow {
			continue
		}
		val := field.value
		s := strings.TrimSpace(domain.FormatValue(val))
		if s == "" {
			if d.required[field.name] {
				a.setStatus(field.name+" is required", true)
				f.fieldIdx = i
				return
			}
			if val == nil {
				continue
			}
		} else if field.propType == domain.PropInt {
			n, err := strconv.Atoi(s)
			if err != nil {
				a.setStatus(field.name+" must be an integer", true)
				f.fieldIdx = i
				return
			}
			val = n
		}
		values[field.name] = val
	}
	a.setStatus("", false)
	a.endDraft()
	d.submit(values)
	if a.ui.statusIsErr {
		a.ui.form = f
		a.ui.draft = d
		a.ui.overlay = overlayForm
	}
}

func (a *App) closePicker() {
	a.ui.overlay = overlayNone
	if a.ui.picker.nested {
		a.ui.overlay = overlayForm
	}
	a.ui.picker = nil
	a.ui.overlayInsert = false
}

func (a *App) setField(v any) {
	f, d := a.ui.form, a.ui.draft
	i := f.fieldIdx
	if d == nil {
		a.commitFormFieldValue(f, i, v)
		return
	}
	fld := &f.fields[i]
	fld.value = v
	for j, dep := range f.fields {
		if d.depends[dep.name] == fld.name && dep.targetKind != domain.FormatValue(v) {
			f.fields[j].targetKind = domain.FormatValue(v)
			f.fields[j].value = nil
		}
	}
}

func (a *App) adjustField(delta int) {
	if a.ui.draft == nil {
		a.adjustFormFieldHorizontal(delta)
		return
	}
	f := a.ui.form
	fld := f.fields[f.fieldIdx]
	switch fld.propType {
	case domain.PropBool:
		a.setField(!formFieldBool(fld.value))
	case domain.PropInt:
		a.setField(formFieldInt(fld.value) + delta)
	case domain.PropEnum:
		if n := len(fld.options); n > 0 {
			idx := 0
			for i, s := range fld.options {
				if s == fld.value {
					idx = i
				}
			}
			a.setField(fld.options[((idx+delta)%n+n)%n])
		}
	}
}

func (a *App) structuredKey(k keymap.Key) {
	f, d := a.ui.form, a.ui.draft
	if f != nil && f.dropdown != nil && d != nil && k.Name == "enter" {
		a.setField(f.dropdown.selectedIDs())
		a.ui.overlayInsert = false
		f.dropdown = nil
		return
	}
	if f == nil || f.dropdown != nil {
		a.handleFormKey(k)
		return
	}
	field := f.fields[f.fieldIdx]
	if f.editingText {
		if d != nil && (k.Name == "enter" || k.Name == "ctrl+s") {
			a.setField(f.editBuf.String())
			f.editingText = false
			a.ui.overlayInsert = false
			if k.Name == "ctrl+s" {
				a.submitDraft()
			}
			return
		}
		a.handleFormKey(k)
		return
	}
	if d != nil {
		switch k.Name {
		case "esc", "q":
			a.endDraft()
			a.setStatus("", false)
			return
		case "ctrl+s":
			a.submitDraft()
			return
		case "left", "h", "-":
			a.adjustField(-1)
			return
		case "right", "l", "+", "=":
			a.adjustField(1)
			return
		}
	}
	switch k.Name {
	case "enter", "space", "i", "a", "A":
		switch {
		case field.isAddRow:
			if d != nil {
				a.submitDraft()
			} else {
				a.customProperty()
			}
			return
		case structured(field):
			a.editEntries(field)
			return
		case d != nil:
			switch field.propType {
			case domain.PropBool:
				a.adjustField(1)
			case domain.PropMultiEnum, domain.PropTags:
				a.openFormDropdown(f, f.fieldIdx, true)
			case domain.PropRef, domain.PropEnum:
				if field.propType == domain.PropRef && field.targetKind == "" {
					a.setStatus("Choose "+d.depends[field.name]+" first", true)
					return
				}
				items := a.fieldItems(field, d.required[field.name])
				a.openPicker(field.label, "Choose value", items, func(it pickerItem) { a.setField(it.id) })
				a.ui.picker.nested = true
				if field.propType == domain.PropRef && field.targetKind != "" {
					a.enablePickerCreate(field.targetKind)
				}
			default:
				f.editingText = true
				a.ui.overlayInsert = true
				f.editBuf.Set(domain.FormatValue(field.value))
			}
			return
		}
	}
	a.handleFormKey(k)
	if f.dropdown != nil && field.propType == domain.PropRef {
		f.dropdown.relabelItems(func(items []pickerItem) { a.labelChoices(field.targetKind, items) })
	}
}

func structured(field formField) bool {
	if (field.propType == domain.PropMultiEnum || field.propType == domain.PropTags) && len(field.options) == 0 {
		return true
	}
	if field.propType == domain.PropJSON {
		return true
	}
	switch field.value.(type) {
	case map[string]any:
		return true
	case []any, []string:
		return len(field.options) == 0 && field.propType != domain.PropTags && field.propType != domain.PropMultiEnum
	}
	return false
}

func (a *App) drawStructuredForm(box render.Rect, pal render.Palette) {
	f := a.ui.form
	if f == nil {
		return
	}
	original := f.fields
	f.fields = append([]formField(nil), original...)
	for i, field := range original {
		if d := a.ui.draft; d != nil && d.required[field.name] {
			f.fields[i].label += " *"
		}
		if field.propType == domain.PropRef && field.targetKind != "" && a.schemaFor(field.targetKind).EffectiveLabelProp() != "title" {
			f.fields[i].propType = domain.PropString
			f.fields[i].value = "◆ " + a.referenceLabel(field.targetKind, domain.FormatValue(field.value)) + " ▾"
		}
		if structured(field) {
			f.fields[i].propType = domain.PropJSON
			f.fields[i].value = summary(field.value)
		}
	}
	a.drawRecordForm(box, pal)
	f.fields = original
	if a.ui.draft != nil && f.dropdown == nil {
		msg, fg := "ctrl+s submit · enter edit/pick · esc back", pal.Muted
		if a.ui.statusIsErr {
			msg, fg = a.ui.statusMsg, pal.Rose
		}
		a.screen.FillRect(render.Rect{X: box.X + 2, Y: box.Y + box.H - 2, W: box.W - 4, H: 1}, ' ', fg, pal.Surface, 0)
		a.screen.DrawTruncated(box.X+2, box.Y+box.H-2, box.W-4, msg, fg, pal.Surface, 0)
	}
}

func textField(name, label string, value any) formField {
	return formField{name: name, label: label, propType: domain.PropString, value: value}
}

func (a *App) customProperty() {
	rec := a.ui.form.rec
	a.beginDraft("New property", []formField{textField("key", "Property Name", ""), textField("value", "Value", "")}, &formDraft{required: map[string]bool{"key": true}, submit: func(v map[string]any) {
		a.runAction("record.set", map[string]any{"kind": rec.Kind, "id": rec.ID, "key": v["key"], "value": v["value"]})
		if !a.ui.statusIsErr {
			a.openRecordForm(rec)
		}
	}})
}

func scalar(s string) any {
	if s == "true" || s == "false" {
		return s == "true"
	}
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	if n, err := strconv.ParseFloat(s, 64); err == nil && strings.ContainsAny(s, ".eE") {
		return n
	}
	return s
}

// Copy collections before edits so cancellation never changes the parent.
func (a *App) editEntries(field formField) {
	obj := map[string]any{}
	var list []any
	if field.propType == domain.PropMultiEnum || field.propType == domain.PropTags {
		list = []any{}
	}
	var keys []string
	var items []pickerItem
	switch v := field.value.(type) {
	case []any:
		list = append([]any{}, v...)
	case []string:
		list = []any{}
		for _, s := range v {
			list = append(list, s)
		}
	case map[string]any:
		for k, val := range v {
			obj[k] = val
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, key := range keys {
			items = append(items, pickerItem{id: key, label: key, detail: summary(obj[key])})
		}
	}
	for i, v := range list {
		items = append(items, pickerItem{id: strconv.Itoa(i), label: summary(v)})
	}
	existing := items
	items = append(items, pickerItem{label: "+ Add entry…", badge: "add"})
	if len(existing) > 0 {
		items = append(items, pickerItem{label: "✕ Remove entry…", badge: "remove"})
	}
	a.openPicker(field.label, "Choose an entry", items, func(it pickerItem) {
		if it.badge == "remove" {
			a.openPicker(field.label, "Remove entry", existing, func(remove pickerItem) {
				if list != nil {
					i, _ := strconv.Atoi(remove.id)
					a.setField(append(list[:i], list[i+1:]...))
				} else {
					delete(obj, remove.id)
					a.setField(obj)
				}
			})
			a.ui.picker.nested = true
			return
		}
		var fields []formField
		d := &formDraft{}
		value := obj[it.id]
		idx := len(list)
		if list == nil {
			fields = append(fields, textField("key", "Key", it.id))
			d.required = map[string]bool{"key": true}
		} else if it.badge != "add" {
			idx, _ = strconv.Atoi(it.id)
			value = list[idx]
		}
		val := textField("value", "Value", value)
		if structured(val) {
			val.propType = domain.PropJSON
		}
		fields = append(fields, val)
		d.submit = func(v map[string]any) {
			next := v["value"]
			if s, ok := next.(string); ok {
				next = scalar(s)
			}
			if list != nil {
				if idx == len(list) {
					list = append(list, next)
				} else {
					list[idx] = next
				}
				a.setField(list)
			} else {
				delete(obj, it.id)
				obj[domain.FormatValue(v["key"])] = next
				a.setField(obj)
			}
		}
		a.beginDraft("Entry", fields, d)
	})
	a.ui.picker.nested = true
}

func (a *App) drawFormDropdown(box render.Rect, pal render.Palette, dd *formDropdown) {
	x := box.X + 2
	iw := box.W - 4
	y := box.Y + 1

	title := dd.titleText()
	if dd.isMultiSelect() {
		title += " (multi-select)"
	}
	a.screen.DrawTruncated(x, y, iw, title, pal.Accent, pal.Surface, vt.AttrBold)
	y++

	// Search / filter input row (unified 3-mode filter bar preserving FILTER/NORMAL > layout)
	dd.setFilterMode(a.activeModalFilterMode())
	a.drawModalFilterBar(x, y, iw, "FILTER", dd.isInsertMode(), dd.filterBuffer(), pal)
	y += 2

	items := dd.filtered()
	cur := dd.cursorFor(len(items))
	footerY := box.Y + box.H - 2
	previewH := 0
	if box.H >= 15 && len(items) > 0 {
		previewH = 3
	}
	avail := max(1, footerY-y-previewH)
	start := 0
	if cur >= avail && avail > 0 {
		start = cur - avail + 1
	}

	rendered := 0
	if len(items) == 0 {
		msg := "No matching options."
		if len(dd.createKindList()) > 0 {
			msg = createEmptyHint(msg, dd.createKindList(), dd.filterBuffer().String())
		}
		a.screen.DrawTruncated(x, y, iw, msg, pal.Muted, pal.Surface, vt.AttrItalic)
	} else {
		for i := start; i < len(items) && i < start+avail; i++ {
			it := items[i]
			rendered++
			bg := pal.Surface
			if i == cur {
				bg = pal.FocusBg
			}
			a.screen.FillRect(render.Rect{X: x - 1, Y: y, W: iw + 2, H: 1}, ' ', pal.Text, bg, 0)
			if i == cur {
				a.screen.SetCell(x-1, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
			}
			cx := x + 1
			if dd.isMultiSelect() {
				if dd.isSelected(it.id) {
					cx = a.screen.DrawText(cx, y, 4, "[✓] ", pal.Emerald, bg, vt.AttrBold)
				} else {
					cx = a.screen.DrawText(cx, y, 4, "[ ] ", pal.Muted, bg, 0)
				}
			} else if dd.isSelected(it.id) {
				cx = a.screen.DrawText(cx, y, 3, "● ", pal.Emerald, bg, vt.AttrBold)
			} else {
				cx = a.screen.DrawText(cx, y, 3, "○ ", pal.Muted, bg, 0)
			}
			lblW := min(44, max(24, iw/2))
			cx = a.screen.DrawTruncated(cx, y, lblW, it.label, pal.Text, bg, vt.AttrBold) + 1
			if it.detail != "" && cx < x+iw-4 {
				a.screen.DrawTruncated(cx, y, x+iw-cx, it.detail, pal.Muted, bg, 0)
			}
			y++
		}
	}
	a.drawScrollBadge(x+iw, box.Y+1, start, rendered, len(items), pal, pal.Surface)
	if previewH > 0 {
		it := items[cur]
		var plines []string
		plines = append(plines, wrapMultiline(it.label, iw)...)
		if it.detail != "" {
			plines = append(plines, wrapMultiline(it.detail, iw)...)
		}
		a.drawModalPreview(x, footerY-previewH, iw, previewH, "OPTION", plines, pal)
	}

	foot := "type filter · ctrl+r mode · ↑/↓ move · enter select · esc normal"
	if dd.isMultiSelect() {
		foot = "type filter · ctrl+r mode · space/tab toggle · enter save · esc normal"
	}
	if !dd.isInsertMode() {
		foot = "NORMAL · j/k move · m/ctrl+r mode · space toggle · enter confirm · i filter · esc back"
	}
	foot += createFooterSuffix(dd.createKindList(), dd.isInsertMode())
	a.screen.DrawTruncated(x, box.Y+box.H-2, iw, foot, pal.Muted, pal.Surface, 0)
}

func (a *App) handleFormDropdownKey(f *recordForm, k keymap.Key) {
	dd := f.dropdown
	if k.Name == "esc" && dd.isInsertMode() {
		dd.exitInsertMode()
		a.ui.overlayInsert = false
		return
	}
	if k.Name == "esc" || (k.Name == "q" && !dd.isInsertMode()) {
		f.dropdown = nil
		a.ui.overlayInsert = false
		if cancel := dd.cancelCallback(); cancel != nil {
			cancel()
		}
		return
	}
	if k.Name == "ctrl+s" || k.Name == "alt+n" {
		if a.triggerDropdownCreate(f, dd) {
			return
		}
	}
	if k.Name == "enter" {
		created, chosen, single, ok := dd.confirmCurrent()
		if created || !ok {
			return
		}
		f.dropdown = nil
		a.ui.overlayInsert = false
		if !dd.isMultiSelect() {
			a.commitFormFieldValue(f, dd.fieldIndex(), single)
		} else if confirm := dd.confirmCallback(); confirm != nil {
			confirm(chosen)
		} else {
			a.commitFormFieldValue(f, dd.fieldIndex(), chosen)
		}
		return
	}
	if dd.isMultiSelect() && ((!dd.isInsertMode() && k.Name == "space") || k.Name == "tab") {
		dd.toggleCurrent()
		return
	}
	if dd.isInsertMode() {
		switch k.Name {
		case "down", "ctrl+n":
			dd.stepCursor(1)
		case "up", "ctrl+p":
			dd.stepCursor(-1)
		default:
			dd.handleFilterReadline(k)
		}
		return
	}
	switch k.Name {
	case "j", "down":
		dd.stepCursor(1)
	case "k", "up":
		dd.stepCursor(-1)
	case "g":
		dd.resetCursor()
	case "G":
		dd.setCursor(dd.itemCount() - 1)
	case "i", "a", "/":
		dd.enterInsertMode()
		a.ui.overlayInsert = true
	case "n":
		a.triggerDropdownCreate(f, dd)
	}
}
