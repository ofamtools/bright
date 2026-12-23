package app

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/render"
	"bright/internal/textedit"
	"bright/internal/vt"
)

// recordForm is the universal, schema-driven typed property form used across every
// noun and setting in bright (zero hidden fields, zero raw key=value or ID typing).
// Strictly encapsulated: zero exported fields.
type recordForm struct {
	rec         domain.Record
	fields      []formField
	fieldIdx    int
	scroll      int
	editingText bool
	editBuf     *textedit.Buffer
	dropdown    *formDropdown
}

type formField struct {
	name       string
	label      string
	propType   domain.PropertyType
	options    []string
	targetKind string
	value      any
	isAddRow   bool
}

type formDropdown struct {
	fieldIdx        int
	title           string
	multiSelect     bool
	allowCreate     bool
	createPrefix    string
	createBadge     string
	createColor     string
	createKinds     []string
	createRefFormat bool
	items           []pickerItem
	selected        map[string]bool
	buf             *textedit.Buffer
	idx             int
	insertMode      bool
	mode            filterMode
	onConfirm       func(chosen []string)
	onCancel        func()
}

func (a *App) enumWidgetMode() string {
	for _, s := range a.ui.cache.settings {
		if s.ID == "ui.enum_widget" {
			switch strings.ToLower(strings.TrimSpace(s.StringProp("value"))) {
			case "dropdown":
				return "dropdown"
			case "multiselect":
				return "multiselect"
			case "radio":
				return "radio"
			}
		}
	}
	return "radio"
}

func (a *App) openRecordForm(rec domain.Record) {
	// Fetch freshest record snapshot from store if available.
	if fresh, err := a.store.Get(context.Background(), rec.Ref()); err == nil {
		rec = fresh
	}

	var schema domain.NounSchema
	hasSchema := false
	for _, sc := range a.ui.cache.schemas {
		if sc.Kind == rec.Kind {
			schema = sc
			hasSchema = true
			break
		}
	}

	fields := make([]formField, 0, len(schema.Properties)+len(rec.Props)+3)
	seen := map[string]bool{}

	// Helper to determine effective PropertySpec for `setting.value` from the record's own metadata.
	resolveSettingValueSpec := func(base domain.PropertySpec) domain.PropertySpec {
		if rec.Kind != "setting" || base.Name != "value" {
			return base
		}
		if vt := strings.TrimSpace(rec.StringProp("valueType")); vt != "" {
			base.Type = domain.PropertyType(vt)
		}
		if tk := strings.TrimSpace(rec.StringProp("targetKind")); tk != "" {
			base.TargetKind = tk
		}
		if opts := extractStringSlice(rec.Props["options"]); len(opts) > 0 {
			base.Options = opts
		}
		return base
	}

	// 1. Declared schema properties in schema order.
	if hasSchema {
		for _, ps := range schema.Properties {
			ps = resolveSettingValueSpec(ps)
			val, _ := rec.Prop(ps.Name)
			if val == nil && ps.Default != nil {
				val = ps.Default
			}
			label := ps.Label
			if label == "" {
				label = ps.Name
			}
			fields = append(fields, formField{
				name:       ps.Name,
				label:      label,
				propType:   effectiveFieldType(ps, val),
				options:    ps.Options,
				targetKind: ps.TargetKind,
				value:      val,
			})
			seen[ps.Name] = true
		}
	}

	// 2. Remaining dynamic/extra properties (Complete Transparency — zero hidden fields!).
	extraKeys := make([]string, 0, len(rec.Props))
	for k := range rec.Props {
		if !seen[k] {
			extraKeys = append(extraKeys, k)
		}
	}
	sort.Strings(extraKeys)
	for _, k := range extraKeys {
		// Keep setting schema metadata editable too, just sorted after the primary fields.
		val := rec.Props[k]
		ps := domain.PropertySpec{Name: k}
		ps = resolveSettingValueSpec(ps)
		fields = append(fields, formField{
			name:       k,
			label:      k,
			propType:   effectiveFieldType(ps, val),
			options:    ps.Options,
			targetKind: ps.TargetKind,
			value:      val,
		})
		seen[k] = true
	}

	// 3. Core metadata properties (id, kind) visible & inspectable in the same form.
	for _, coreKey := range []string{"id", "kind"} {
		if !seen[coreKey] {
			val, _ := rec.Prop(coreKey)
			fields = append(fields, formField{
				name:     coreKey,
				label:    coreKey,
				propType: domain.PropString,
				value:    val,
			})
			seen[coreKey] = true
		}
	}

	// 4. "+ Add custom property" row for zero-migration extensibility.
	fields = append(fields, formField{
		name:     "+add",
		label:    "+ Add custom property",
		isAddRow: true,
	})

	startIdx := 0
	if rec.Kind == "setting" {
		for i, f := range fields {
			if f.name == "value" {
				startIdx = i
				break
			}
		}
	} else if rec.Kind == "binding" {
		for i, f := range fields {
			if f.name == "key" {
				startIdx = i
				break
			}
		}
	}

	a.ui.overlay = overlayForm
	a.ui.overlayInsert = false
	a.ui.form = &recordForm{
		rec:      rec,
		fields:   fields,
		fieldIdx: startIdx,
		editBuf:  textedit.New(""),
	}
}

func effectiveFieldType(ps domain.PropertySpec, val any) domain.PropertyType {
	if ps.Type != "" && ps.Type != domain.PropString {
		return ps.Type
	}
	if len(ps.Options) > 0 {
		return domain.PropEnum
	}
	if ps.TargetKind != "" {
		return domain.PropRef
	}
	switch v := val.(type) {
	case bool:
		return domain.PropBool
	case int, int64, float64:
		return domain.PropInt
	case []string, []any:
		return domain.PropMultiEnum
	case string:
		if strings.HasPrefix(v, "#") && (len(v) == 7 || len(v) == 4) {
			return domain.PropColor
		}
	}
	if ps.Type != "" {
		return ps.Type
	}
	return domain.PropString
}

func extractStringSlice(raw any) []string {
	switch t := raw.(type) {
	case []string:
		return append([]string(nil), t...)
	case []any:
		out := make([]string, 0, len(t))
		for _, item := range t {
			s := strings.TrimSpace(domain.FormatValue(item))
			if s != "" {
				out = append(out, s)
			}
		}
		return out
	case string:
		if strings.TrimSpace(t) == "" {
			return nil
		}
		parts := strings.Split(t, ",")
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			p = strings.TrimSpace(p)
			if p != "" {
				out = append(out, p)
			}
		}
		return out
	}
	return nil
}

func formFieldBool(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case string:
		l := strings.ToLower(strings.TrimSpace(t))
		return l == "true" || l == "1" || l == "yes" || l == "on"
	case int:
		return t != 0
	case int64:
		return t != 0
	case float64:
		return t != 0
	}
	return false
}

func formFieldInt(v any) int {
	switch t := v.(type) {
	case int:
		return t
	case int64:
		return int(t)
	case float64:
		return int(t)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(t))
		return n
	}
	return 0
}

func (a *App) formRefLabel(targetKind, id string) string {
	if strings.TrimSpace(id) == "" {
		return "(none)"
	}
	if rec, err := a.store.Get(context.Background(), domain.Ref{Kind: targetKind, ID: id}); err == nil {
		return rec.Title()
	}
	return id
}

func (a *App) formRefPickerItems(targetKind string) []pickerItem {
	recs, _ := a.store.List(context.Background(), domain.Query{Kind: targetKind, SortBy: "id"})
	items := make([]pickerItem, 0, len(recs)+1)
	items = append(items, pickerItem{
		id:     "",
		label:  "(none)",
		badge:  "clear",
		detail: "Clear reference",
		color:  "muted",
	})
	for _, r := range recs {
		detail := r.StringProp("description")
		if detail == "" {
			detail = r.StringProp("status")
		}
		if detail == "" {
			detail = r.StringProp("model")
		}
		items = append(items, pickerItem{
			id:     r.ID,
			label:  r.Title(),
			badge:  r.Kind,
			detail: truncateTitle(detail, 42),
			color:  "cyan",
		})
	}
	return items
}

func (a *App) openFormDropdown(f *recordForm, fieldIdx int, multi bool) {
	fld := f.fields[fieldIdx]
	var items []pickerItem
	title := "Select " + fld.label
	if fld.propType == domain.PropRef && fld.targetKind != "" {
		items = a.formRefPickerItems(fld.targetKind)
		title = "Pick " + fld.targetKind + " for " + fld.label
	} else {
		opts := fld.options
		if len(opts) == 0 {
			opts = extractStringSlice(fld.value)
		}
		for _, opt := range opts {
			items = append(items, pickerItem{
				id:     opt,
				label:  opt,
				badge:  string(fld.propType),
				detail: "",
				color:  opt,
			})
		}
	}

	sel := map[string]bool{}
	if multi {
		for _, v := range extractStringSlice(fld.value) {
			sel[v] = true
		}
	} else {
		cur := strings.TrimSpace(domain.FormatValue(fld.value))
		if cur != "" {
			sel[cur] = true
		}
	}

	startIdx := 0
	if !multi {
		cur := strings.TrimSpace(domain.FormatValue(fld.value))
		for i, it := range items {
			if it.id == cur {
				startIdx = i
				break
			}
		}
	}

	f.dropdown = newFormDropdown(fieldIdx, title, multi, false, items, sel, startIdx, nil, nil)
	if fld.propType == domain.PropRef && fld.targetKind != "" {
		f.dropdown.enableCreateKinds(false, fld.targetKind)
	}
	f.dropdown.setFilterMode(a.activeModalFilterMode())
	a.ui.overlayInsert = true
}

func newFormDropdown(fieldIdx int, title string, multiSelect, allowCreate bool, items []pickerItem, selected map[string]bool, startIdx int, onConfirm func([]string), onCancel func()) *formDropdown {
	if selected == nil {
		selected = make(map[string]bool)
	}
	return &formDropdown{
		fieldIdx: fieldIdx, title: title, multiSelect: multiSelect, allowCreate: allowCreate,
		items: items, selected: selected, buf: textedit.New(""), idx: clampIdx(startIdx, len(items)),
		insertMode: true, mode: filterModeFuzzy, onConfirm: onConfirm, onCancel: onCancel,
	}
}

func (d *formDropdown) setFilterMode(m filterMode) { d.mode = parseFilterMode(string(m)) }
func (d *formDropdown) filterMode() filterMode     { return parseFilterMode(string(d.mode)) }

func (d *formDropdown) titleText() string              { return d.title }
func (d *formDropdown) isMultiSelect() bool            { return d.multiSelect }
func (d *formDropdown) isInsertMode() bool             { return d.insertMode }
func (d *formDropdown) fieldIndex() int                { return d.fieldIdx }
func (d *formDropdown) filterBuffer() *textedit.Buffer { return d.buf }
func (d *formDropdown) itemCount() int                 { return len(d.filtered()) }
func (d *formDropdown) cursor() int                    { return d.cursorFor(d.itemCount()) }
func (d *formDropdown) cursorFor(count int) int {
	d.idx = clampIdx(d.idx, count)
	return d.idx
}
func (d *formDropdown) setCursor(idx int)                  { d.idx = clampIdx(idx, d.itemCount()) }
func (d *formDropdown) resetCursor()                       { d.idx = 0 }
func (d *formDropdown) stepCursor(delta int)               { d.setCursor(d.idx + delta) }
func (d *formDropdown) isSelected(id string) bool          { return d.selected[id] }
func (d *formDropdown) confirmCallback() func([]string)    { return d.onConfirm }
func (d *formDropdown) cancelCallback() func()             { return d.onCancel }
func (d *formDropdown) relabelItems(fn func([]pickerItem)) { fn(d.items) }
func (d *formDropdown) enterInsertMode()                   { d.insertMode = true }
func (d *formDropdown) exitInsertMode() {
	d.insertMode = false
	d.buf.ClampNormal()
}

func (d *formDropdown) selectedIDs() []string {
	var chosen []string
	for _, it := range d.items {
		if d.selected[it.id] {
			chosen = append(chosen, it.id)
		}
	}
	return chosen
}

func (d *formDropdown) handleFilterReadline(k keymap.Key) bool {
	if !d.buf.HandleReadline(k) {
		return false
	}
	d.resetCursor()
	return true
}

func (d *formDropdown) currentID() (string, bool) {
	items := d.filtered()
	if len(items) == 0 {
		return "", false
	}
	return items[d.cursorFor(len(items))].id, true
}

func (d *formDropdown) setCreateStyle(prefix, badge, color string) {
	d.createPrefix = prefix
	d.createBadge = badge
	d.createColor = color
}

func (d *formDropdown) enableCreateKinds(refFormat bool, kinds ...string) {
	d.createKinds = sanitizeCreateKinds(kinds)
	d.createRefFormat = refFormat
}

func (d *formDropdown) createKindList() []string { return d.createKinds }
func (d *formDropdown) isCreateRefFormat() bool  { return d.createRefFormat }

func (d *formDropdown) addCreatedItem(it pickerItem, autoSelect bool) {
	d.items = append(d.items, it)
	if autoSelect {
		d.selected[it.id] = true
	}
	d.buf.Clear()
	d.resetCursor()
}

func (d *formDropdown) createMeta() (prefix, badge, color string) {
	prefix = d.createPrefix
	if prefix == "" {
		prefix = "#"
	}
	badge = d.createBadge
	if badge == "" {
		badge = "tag"
	}
	color = d.createColor
	if color == "" {
		color = "pink"
	}
	return prefix, badge, color
}

func (d *formDropdown) createTag(id string) bool {
	val, ok := strings.CutPrefix(id, "__create__:")
	if !d.allowCreate || !ok || val == "" {
		return false
	}
	prefix, badge, color := d.createMeta()
	d.items = append(d.items, pickerItem{id: val, label: prefix + val, badge: badge, color: color})
	d.selected[val] = true
	d.buf.Clear()
	d.resetCursor()
	return true
}

func (d *formDropdown) toggleCurrent() bool {
	id, ok := d.currentID()
	if !ok || !d.multiSelect {
		return false
	}
	if !d.createTag(id) {
		d.selected[id] = !d.selected[id]
	}
	return true
}

func (d *formDropdown) confirmCurrent() (createdTag bool, multiChosen []string, singlePicked string, ok bool) {
	id, found := d.currentID()
	if !d.multiSelect {
		return false, nil, id, found
	}
	if found && d.createTag(id) {
		return true, nil, "", true
	}
	return false, d.selectedIDs(), "", true
}

func (d *formDropdown) filtered() []pickerItem {
	q := strings.TrimSpace(d.buf.String())
	if q == "" {
		return d.items
	}
	out := filterPickerItemsWithMode(d.items, d.filterMode(), q)
	if d.allowCreate {
		prefix, badge, _ := d.createMeta()
		raw := strings.TrimSpace(strings.TrimLeft(d.buf.String(), prefix))
		if prefix == "#" {
			raw = domain.NormalizeTagName(d.buf.String())
		}
		if raw != "" {
			exists := false
			for _, it := range d.items {
				if strings.EqualFold(it.id, raw) || strings.EqualFold(strings.TrimLeft(it.label, prefix+" "), raw) {
					exists = true
					break
				}
			}
			if !exists {
				out = append(out, pickerItem{
					id:     "__create__:" + raw,
					label:  "+ Create " + prefix + raw,
					detail: "Create new " + badge + " & attach",
					color:  "emerald",
				})
			}
		}
	}
	return out
}

func (a *App) commitFormFieldValue(f *recordForm, idx int, newVal any) {
	fld := &f.fields[idx]
	fld.value = newVal
	res, err := a.dispatcher.Execute(context.Background(), "record.set", map[string]any{
		"kind":  f.rec.Kind,
		"id":    f.rec.ID,
		"key":   fld.name,
		"value": newVal,
	})
	if err != nil {
		a.setStatus(err.Error(), true)
		return
	}
	if updated, ok := res.Data.(domain.Record); ok {
		f.rec = updated
	}
	a.setStatus(res.Message, false)
	a.refreshCacheIfNeeded()
}

func (a *App) drawRecordForm(box render.Rect, pal render.Palette) {
	f := a.ui.form
	if f == nil {
		return
	}
	x := box.X + 2
	iw := box.W - 4
	y := box.Y + 1

	// If nested autocomplete dropdown or multiselect checklist is open, render it cleanly inside the modal!
	if f.dropdown != nil {
		a.drawFormDropdown(box, pal, f.dropdown)
		return
	}

	// Header (using noun's live schema icon & color!)
	hIcon, hCol, _ := a.nounStyle(f.rec.Kind, pal)
	hx := a.screen.DrawTruncated(x, y, iw-20, "Edit "+f.rec.Title(), pal.Accent, pal.Surface, vt.AttrBold) + 1
	a.screen.DrawBadge(hx, y, x+iw, hIcon+" "+f.rec.Kind, pal.Bg, hCol, true)
	y++

	enumStyle := a.enumWidgetMode()
	modeLabel := "FORM NAV"
	modeBG := pal.Cyan
	if f.editingText {
		modeLabel = "INSERT"
		modeBG = pal.Emerald
	}
	mx := a.screen.DrawBadge(x, y, x+iw, modeLabel, pal.Bg, modeBG, true) + 1
	subHint := fmt.Sprintf("enum:%s · j/k/tab field · space/h/l adjust · enter edit/pick · esc close", enumStyle)
	if f.editingText {
		subHint = "enter save field · esc done editing · Readline (ctrl+a/e/w/u/k/y, ctrl+_ undo)"
	}
	a.screen.DrawTruncated(mx, y, x+iw-mx, subHint, pal.Muted, pal.Surface, 0)
	y++
	a.screen.DrawHLine(x, y, iw, pal.Border, pal.Surface)
	y++

	footerY := box.Y + box.H - 2
	previewH := 0
	if box.H >= 15 && len(f.fields) > 0 {
		previewH = 5
	}
	avail := footerY - y - previewH
	if avail < 1 {
		avail = 1
	}
	cur := clampIdx(f.fieldIdx, len(f.fields))
	f.fieldIdx = cur
	if cur < f.scroll {
		f.scroll = cur
	}
	if cur >= f.scroll+avail {
		f.scroll = cur - avail + 1
	}

	labelW := min(22, iw/3)
	typeW := 8
	valX := x + labelW + typeW + 1
	valW := max(10, x+iw-valX)

	rendered := 0
	for i := f.scroll; i < len(f.fields) && rendered < avail; i++ {
		fld := f.fields[i]
		rendered++
		focused := i == cur
		rowBG := pal.Surface
		if focused {
			rowBG = pal.FocusBg
		}
		a.screen.FillRect(render.Rect{X: x - 1, Y: y, W: iw + 2, H: 1}, ' ', pal.Text, rowBG, 0)
		if focused {
			a.screen.SetCell(x-1, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: rowBG, Width: 1})
		}

		if fld.isAddRow {
			col := pal.Emerald
			if focused {
				col = pal.Focus
			}
			a.screen.DrawTruncated(x+1, y, iw-2, fld.label+"  (press Enter)", col, rowBG, vt.AttrBold)
			y++
			continue
		}

		lblFG := pal.TextDim
		if focused {
			lblFG = pal.Text
		}
		a.screen.DrawTruncated(x+1, y, labelW-1, fld.label, lblFG, rowBG, vt.AttrBold)
		a.screen.DrawTruncated(x+labelW, y, typeW, string(fld.propType), pal.Muted, rowBG, 0)

		// Render real widget per PropertyType
		if focused && f.editingText {
			a.screen.FillRect(render.Rect{X: valX, Y: y, W: valW, H: 1}, ' ', pal.Text, pal.Bg, 0)
			visTxt, visCur := windowLine(f.editBuf.String(), f.editBuf.Cursor(), max(valW-2, 4))
			a.screen.DrawText(valX+1, y, max(valW-2, 4), visTxt, pal.Amber, pal.Bg, vt.AttrBold)
			if previewH == 0 {
				a.screen.SetCursor(valX+1+min(visCur, max(valW-3, 0)), y, true)
			}
			y++
			continue
		}

		a.drawFormFieldWidget(valX, y, valW, fld, enumStyle, focused, rowBG, pal)
		y++
	}
	a.drawScrollBadge(x+iw, box.Y+1, f.scroll, rendered, len(f.fields), pal, pal.Surface)

	if previewH > 0 {
		fld := f.fields[cur]
		py := footerY - previewH
		if f.editingText && !fld.isAddRow {
			a.screen.DrawHLine(x, py, iw, pal.Focus, pal.Surface)
			head := fmt.Sprintf(" EDIT %s (%s) · alt+enter newline ", fld.label, fld.propType)
			a.screen.DrawTruncated(x+1, py, max(iw-2, 8), head, pal.Emerald, pal.Surface, vt.AttrBold)
			edH := previewH - 1
			edW := max(iw-2, 10)
			a.screen.FillRect(render.Rect{X: x, Y: py + 1, W: iw, H: edH}, ' ', pal.Text, pal.Bg, 0)
			wrapped, curRow, curCol := wrapComposerText(f.editBuf.String(), f.editBuf.Cursor(), edW)
			scrollRow := 0
			if curRow >= edH {
				scrollRow = curRow - edH + 1
			}
			for row := 0; row < edH; row++ {
				idx := scrollRow + row
				if idx >= len(wrapped) {
					break
				}
				a.screen.DrawText(x+1, py+1+row, edW, wrapped[idx], pal.Amber, pal.Bg, vt.AttrBold)
			}
			a.screen.SetCursor(x+1+min(curCol, edW-1), py+1+(curRow-scrollRow), true)
		} else if !fld.isAddRow {
			valText := domain.FormatValue(fld.value)
			if fld.propType == domain.PropRef && fld.targetKind != "" {
				valText = a.formRefLabel(fld.targetKind, valText)
			}
			if valText == "" {
				valText = "(empty — press enter/i to edit)"
			}
			head := fmt.Sprintf("%s (%s)", fld.label, fld.propType)
			a.drawModalPreview(x, py, iw, previewH, head, wrapMultiline(valText, iw), pal)
		}
	}

	// Footer
	foot := "j/k or tab move · space/h/l toggle/cycle/step · enter pick/edit · esc close"
	if f.editingText {
		foot = "INSERT · enter save · alt+enter newline · esc back to fields · ctrl+_ undo"
	}
	a.screen.DrawTruncated(x, footerY, iw, foot, pal.Muted, pal.Surface, 0)
}

func (a *App) drawFormFieldWidget(x, y, w int, fld formField, enumStyle string, focused bool, rowBG vt.Color, pal render.Palette) {
	switch fld.propType {
	case domain.PropBool:
		if formFieldBool(fld.value) {
			a.screen.DrawBadge(x, y, x+w, "● ON ", pal.Bg, pal.Emerald, true)
		} else {
			a.screen.DrawBadge(x, y, x+w, "○ OFF", pal.Muted, pal.SurfaceHi, false)
		}

	case domain.PropInt:
		n := formFieldInt(fld.value)
		pill := fmt.Sprintf("◀  %d  ▶", n)
		fg := pal.Cyan
		if focused {
			fg = pal.Amber
		}
		a.screen.DrawTruncated(x, y, w, pill, fg, rowBG, vt.AttrBold)

	case domain.PropColor:
		hexStr := strings.TrimSpace(domain.FormatValue(fld.value))
		swCol := render.Hex(hexStr)
		cx := x
		if !swCol.IsDefault() {
			cx = a.screen.DrawText(cx, y, 3, "██ ", swCol, rowBG, 0)
		}
		a.screen.DrawTruncated(cx, y, x+w-cx, hexStr, pal.Text, rowBG, vt.AttrBold)

	case domain.PropRef:
		lbl := a.formRefLabel(fld.targetKind, domain.FormatValue(fld.value))
		rIcon, rCol, _ := a.nounStyle(fld.targetKind, pal)
		bg := pal.SurfaceHi
		fg := rCol
		if focused {
			bg = rCol
			fg = pal.Bg
		}
		a.screen.DrawBadge(x, y, x+w, rIcon+" "+lbl+" ▾", fg, bg, true)

	case domain.PropMultiEnum, domain.PropTags:
		selected := map[string]bool{}
		vals := extractStringSlice(fld.value)
		for _, v := range vals {
			selected[v] = true
		}
		opts := fld.options
		if len(opts) == 0 {
			opts = vals
		}
		if len(opts) == 0 {
			a.screen.DrawTruncated(x, y, w, "[ none selected ▾ ]", pal.Muted, rowBG, vt.AttrItalic)
			return
		}
		cx := x
		for _, opt := range opts {
			if cx >= x+w-4 {
				break
			}
			if selected[opt] {
				cx = a.screen.DrawBadge(cx, y, x+w, "✓ "+opt, pal.Bg, pal.Emerald, true) + 1
			} else {
				cx = a.screen.DrawBadge(cx, y, x+w, "· "+opt, pal.Muted, pal.SurfaceHi, false) + 1
			}
		}

	case domain.PropEnum:
		cur := strings.TrimSpace(domain.FormatValue(fld.value))
		if enumStyle == "multiselect" {
			sel := map[string]bool{}
			for _, v := range extractStringSlice(fld.value) {
				sel[v] = true
			}
			cx := x
			for _, opt := range fld.options {
				if cx >= x+w-4 {
					break
				}
				if sel[opt] {
					cx = a.screen.DrawBadge(cx, y, x+w, "✓ "+opt, pal.Bg, pal.Emerald, true) + 1
				} else {
					cx = a.screen.DrawBadge(cx, y, x+w, "· "+opt, pal.Muted, pal.SurfaceHi, false) + 1
				}
			}
			return
		}
		if enumStyle == "dropdown" || len(fld.options) > 6 || len(fld.options) == 0 {
			lbl := cur
			if lbl == "" {
				lbl = "(choose)"
			}
			bg := pal.SurfaceHi
			fg := pal.Amber
			if focused {
				bg = pal.Amber
				fg = pal.Bg
			}
			a.screen.DrawBadge(x, y, x+w, lbl+" ▾", fg, bg, true)
			return
		}
		// Inline multiple-choice radio pills
		cx := x
		for _, opt := range fld.options {
			if cx >= x+w-4 {
				break
			}
			if opt == cur {
				cx = a.screen.DrawBadge(cx, y, x+w, "● "+opt, pal.Bg, pal.Accent, true) + 1
			} else {
				cx = a.screen.DrawBadge(cx, y, x+w, "○ "+opt, pal.Muted, pal.SurfaceHi, false) + 1
			}
		}

	default:
		valStr := domain.FormatValue(fld.value)
		if valStr == "" {
			a.screen.DrawTruncated(x, y, w, "— (enter to edit)", pal.Muted, rowBG, vt.AttrItalic)
		} else {
			a.screen.DrawTruncated(x, y, w, valStr, pal.Text, rowBG, 0)
		}
	}
}

func (a *App) handleFormKey(k keymap.Key) {
	f := a.ui.form
	if f == nil {
		a.ui.overlay = overlayNone
		return
	}

	// 1. Nested autocomplete dropdown / multiselect checklist
	if f.dropdown != nil {
		a.handleFormDropdownKey(f, k)
		return
	}

	// 2. Inline text editing inside a focused form field
	if f.editingText {
		switch k.Name {
		case "esc":
			f.editingText = false
			a.ui.overlayInsert = false
			return
		case "alt+enter", "shift+enter", "ctrl+j":
			f.editBuf.InsertText("\n")
			return
		case "enter":
			fld := f.fields[f.fieldIdx]
			raw := f.editBuf.String()
			var val any = raw
			if fld.propType == domain.PropInt {
				if n, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil {
					val = n
				}
			}
			f.editingText = false
			a.ui.overlayInsert = false
			a.commitFormFieldValue(f, f.fieldIdx, val)
			return
		default:
			f.editBuf.HandleReadline(k)
			return
		}
	}

	// 3. Form Field Navigation (NORMAL)
	switch k.Name {
	case "esc", "q":
		a.ui.overlay = overlayNone
		a.ui.overlayInsert = false
		a.ui.form = nil
		return
	case "j", "down", "tab":
		f.fieldIdx = clampIdx(f.fieldIdx+1, len(f.fields))
		return
	case "k", "up", "backtab":
		f.fieldIdx = clampIdx(f.fieldIdx-1, len(f.fields))
		return
	case "g":
		f.fieldIdx = 0
		return
	case "G":
		f.fieldIdx = clampIdx(len(f.fields)-1, len(f.fields))
		return
	}

	fld := f.fields[clampIdx(f.fieldIdx, len(f.fields))]
	if fld.isAddRow {
		if k.Name == "enter" || k.Name == "space" || k.Name == "i" {
			rec := f.rec
			a.openInputDialog("New Property Name on "+rec.Title(), "Enter property name (e.g. owner, sprint, notes)", "", func(propName string) {
				propName = strings.TrimSpace(propName)
				if propName == "" {
					a.openRecordForm(rec)
					return
				}
				a.openInputDialog("Value for "+propName, "Enter value", "", func(propVal string) {
					a.runAction("record.set", map[string]any{
						"kind":  rec.Kind,
						"id":    rec.ID,
						"key":   propName,
						"value": propVal,
					})
					a.openRecordForm(rec)
				})
			})
		}
		return
	}

	switch fld.propType {
	case domain.PropBool:
		if k.Name == "space" || k.Name == "enter" || k.Name == "h" || k.Name == "l" || k.Name == "left" || k.Name == "right" {
			a.commitFormFieldValue(f, f.fieldIdx, !formFieldBool(fld.value))
		}

	case domain.PropInt:
		switch k.Name {
		case "h", "left", "-":
			a.adjustFormFieldHorizontal(-1)
		case "l", "right", "+", "=":
			a.adjustFormFieldHorizontal(1)
		case "enter", "i", "a":
			f.editBuf.Set(strconv.Itoa(formFieldInt(fld.value)))
			f.editingText = true
			a.ui.overlayInsert = true
		}

	case domain.PropRef:
		if k.Name == "enter" || k.Name == "space" || k.Name == "l" || k.Name == "i" {
			a.openFormDropdown(f, f.fieldIdx, false)
		}

	case domain.PropMultiEnum, domain.PropTags:
		if k.Name == "enter" || k.Name == "space" || k.Name == "l" || k.Name == "i" {
			a.openFormDropdown(f, f.fieldIdx, true)
		}

	case domain.PropEnum:
		enumStyle := a.enumWidgetMode()
		if enumStyle == "multiselect" {
			if k.Name == "enter" || k.Name == "space" || k.Name == "l" || k.Name == "i" {
				a.openFormDropdown(f, f.fieldIdx, true)
			}
			return
		}
		if enumStyle == "dropdown" || len(fld.options) > 6 {
			if k.Name == "enter" || k.Name == "space" || k.Name == "l" || k.Name == "i" {
				a.openFormDropdown(f, f.fieldIdx, false)
			}
			return
		}
		// Inline radio mode: h/l/space cycles options live, Enter opens fuzzy dropdown!
		switch k.Name {
		case "l", "right", "space":
			a.adjustFormFieldHorizontal(1)
		case "h", "left":
			a.adjustFormFieldHorizontal(-1)
		case "enter", "i":
			a.openFormDropdown(f, f.fieldIdx, false)
		}

	default:
		if k.Name == "enter" || k.Name == "i" || k.Name == "a" || k.Name == "A" {
			f.editBuf.Set(domain.FormatValue(fld.value))
			f.editingText = true
			a.ui.overlayInsert = true
		}
	}
}

// adjustFormFieldHorizontal handles h/l/left/right catalog motions on the focused form field:
// toggles bools, steps ints, and cycles inline radio enum options live.
func (a *App) adjustFormFieldHorizontal(delta int) {
	f := a.ui.form
	if f == nil || len(f.fields) == 0 {
		return
	}
	idx := clampIdx(f.fieldIdx, len(f.fields))
	fld := f.fields[idx]
	if fld.isAddRow {
		return
	}
	switch fld.propType {
	case domain.PropBool:
		a.commitFormFieldValue(f, idx, !formFieldBool(fld.value))
	case domain.PropInt:
		step := 1
		if strings.HasSuffix(fld.name, "_ms") {
			step = 50
		} else if strings.Contains(strings.ToLower(fld.name), "minutes") {
			step = 5
		}
		next := formFieldInt(fld.value) + delta*step
		if next < 0 {
			next = 0
		}
		a.commitFormFieldValue(f, idx, next)
	case domain.PropEnum:
		if a.enumWidgetMode() != "radio" || len(fld.options) == 0 || len(fld.options) > 6 {
			return
		}
		cur := strings.TrimSpace(domain.FormatValue(fld.value))
		pos := 0
		for i, o := range fld.options {
			if o == cur {
				pos = i
				break
			}
		}
		nextIdx := ((pos+delta)%len(fld.options) + len(fld.options)) % len(fld.options)
		a.commitFormFieldValue(f, idx, fld.options[nextIdx])
	}
}
