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
	fieldIdx    int
	title       string
	multiSelect bool
	allowCreate bool
	items       []pickerItem
	selected    map[string]bool
	buf         *textedit.Buffer
	idx         int
	insertMode  bool
	onConfirm   func(chosen []string)
	onCancel    func()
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

	f.dropdown = &formDropdown{
		fieldIdx:    fieldIdx,
		title:       title,
		multiSelect: multi,
		items:       items,
		selected:    sel,
		buf:         textedit.New(""),
		idx:         startIdx,
		insertMode:  true,
	}
	a.ui.overlayInsert = true
}

func (d *formDropdown) filtered() []pickerItem {
	q := strings.ToLower(strings.TrimSpace(d.buf.String()))
	if q == "" {
		return d.items
	}
	var prefixHits, subHits, fuzzyHits []pickerItem
	for _, it := range d.items {
		lbl := strings.ToLower(it.label)
		hay := strings.ToLower(it.label + " " + it.id + " " + it.detail + " " + it.badge)
		if strings.HasPrefix(lbl, q) || strings.HasPrefix(strings.ToLower(it.id), q) {
			prefixHits = append(prefixHits, it)
		} else if strings.Contains(hay, q) {
			subHits = append(subHits, it)
		} else if fuzzySubseq(hay, q) {
			fuzzyHits = append(fuzzyHits, it)
		}
	}
	out := make([]pickerItem, 0, len(prefixHits)+len(subHits)+len(fuzzyHits)+1)
	out = append(out, prefixHits...)
	out = append(out, subHits...)
	out = append(out, fuzzyHits...)
	if d.allowCreate {
		norm := domain.NormalizeTagName(d.buf.String())
		if norm != "" {
			exists := false
			for _, it := range d.items {
				if strings.EqualFold(it.id, norm) {
					exists = true
					break
				}
			}
			if !exists {
				out = append(out, pickerItem{
					id:     "__create__:" + norm,
					label:  "+ Create #" + norm,
					detail: "Create new tag & attach",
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

	avail := box.Y + box.H - 2 - y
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

	labelW := min(20, iw/3)
	typeW := 8
	valX := x + labelW + typeW + 1
	valW := max(10, x+iw-valX)

	for i := f.scroll; i < len(f.fields) && y < box.Y+box.H-2; i++ {
		fld := f.fields[i]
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
			txt := f.editBuf.String()
			a.screen.DrawTruncated(valX+1, y, valW-2, txt, pal.Amber, pal.Bg, vt.AttrBold)
			a.screen.SetCursor(valX+1+min(f.editBuf.Cursor(), max(valW-3, 0)), y, true)
			y++
			continue
		}

		a.drawFormFieldWidget(valX, y, valW, fld, enumStyle, focused, rowBG, pal)
		y++
	}

	// Footer
	foot := "j/k or tab move · space/h/l toggle/cycle/step · enter pick/edit · esc close"
	if f.editingText {
		foot = "INSERT · enter save · esc back to fields · ctrl+_ undo"
	}
	a.screen.DrawTruncated(x, box.Y+box.H-2, iw, foot, pal.Muted, pal.Surface, 0)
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

func (a *App) drawFormDropdown(box render.Rect, pal render.Palette, dd *formDropdown) {
	x := box.X + 2
	iw := box.W - 4
	y := box.Y + 1

	title := dd.title
	if dd.multiSelect {
		title += " (multi-select)"
	}
	a.screen.DrawTruncated(x, y, iw, title, pal.Accent, pal.Surface, vt.AttrBold)
	y++

	// Search / filter input row
	a.screen.FillRect(render.Rect{X: x, Y: y, W: iw, H: 1}, ' ', pal.Text, pal.Bg, 0)
	modeTag := "NORMAL"
	modeBG := pal.Cyan
	if dd.insertMode {
		modeTag = "FILTER"
		modeBG = pal.Emerald
	}
	tx := a.screen.DrawBadge(x, y, x+iw, modeTag, pal.Bg, modeBG, true) + 1
	a.screen.DrawTruncated(tx, y, iw-(tx-x)-1, "> "+dd.buf.String(), pal.Amber, pal.Bg, vt.AttrBold)
	if dd.insertMode {
		a.screen.SetCursor(tx+2+min(dd.buf.Cursor(), max(iw-(tx-x)-4, 0)), y, true)
	}
	y += 2

	items := dd.filtered()
	cur := clampIdx(dd.idx, len(items))
	dd.idx = cur
	avail := box.Y + box.H - 2 - y
	start := 0
	if cur >= avail && avail > 0 {
		start = cur - avail + 1
	}

	if len(items) == 0 {
		a.screen.DrawText(x, y, iw, "No matching options.", pal.Muted, pal.Surface, vt.AttrItalic)
	} else {
		for i := start; i < len(items) && y < box.Y+box.H-2; i++ {
			it := items[i]
			bg := pal.Surface
			if i == cur {
				bg = pal.FocusBg
			}
			a.screen.FillRect(render.Rect{X: x - 1, Y: y, W: iw + 2, H: 1}, ' ', pal.Text, bg, 0)
			if i == cur {
				a.screen.SetCell(x-1, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
			}
			cx := x + 1
			if dd.multiSelect {
				if dd.selected[it.id] {
					cx = a.screen.DrawText(cx, y, 4, "[✓] ", pal.Emerald, bg, vt.AttrBold)
				} else {
					cx = a.screen.DrawText(cx, y, 4, "[ ] ", pal.Muted, bg, 0)
				}
			} else if dd.selected[it.id] {
				cx = a.screen.DrawText(cx, y, 3, "● ", pal.Emerald, bg, vt.AttrBold)
			} else {
				cx = a.screen.DrawText(cx, y, 3, "○ ", pal.Muted, bg, 0)
			}
			cx = a.screen.DrawTruncated(cx, y, 32, it.label, pal.Text, bg, vt.AttrBold) + 1
			if it.detail != "" && cx < x+iw-4 {
				a.screen.DrawTruncated(cx, y, x+iw-cx, it.detail, pal.Muted, bg, 0)
			}
			y++
		}
	}

	foot := "type filter · ↑/↓ move · enter select · esc normal"
	if dd.multiSelect {
		foot = "type filter · space/tab toggle check · enter save selection · esc normal"
	}
	if !dd.insertMode {
		foot = "NORMAL · j/k move · space toggle · enter confirm · i filter · esc back"
	}
	a.screen.DrawTruncated(x, box.Y+box.H-2, iw, foot, pal.Muted, pal.Surface, 0)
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

func (a *App) handleFormDropdownKey(f *recordForm, k keymap.Key) {
	dd := f.dropdown
	items := dd.filtered()

	if k.Name == "esc" {
		if dd.insertMode {
			dd.insertMode = false
			a.ui.overlayInsert = false
			dd.buf.ClampNormal()
			return
		}
		cancelFn := dd.onCancel
		f.dropdown = nil
		a.ui.overlayInsert = false
		if cancelFn != nil {
			cancelFn()
		}
		return
	}

	if k.Name == "enter" {
		if dd.multiSelect {
			// If highlighted row is the "+ Create #new" row, create & select it right away!
			if len(items) > 0 {
				curIt := items[clampIdx(dd.idx, len(items))]
				if newTag, ok := strings.CutPrefix(curIt.id, "__create__:"); ok && newTag != "" {
					dd.items = append(dd.items, pickerItem{
						id:    newTag,
						label: "#" + newTag,
						badge: "tag",
						color: "pink",
					})
					dd.selected[newTag] = true
					dd.buf.Clear()
					dd.idx = 0
					return
				}
			}
			var chosen []string
			for _, it := range dd.items {
				if dd.selected[it.id] {
					chosen = append(chosen, it.id)
				}
			}
			fieldIdx := dd.fieldIdx
			confirmFn := dd.onConfirm
			f.dropdown = nil
			a.ui.overlayInsert = false
			if confirmFn != nil {
				confirmFn(chosen)
				return
			}
			a.commitFormFieldValue(f, fieldIdx, chosen)
			return
		}
		if len(items) > 0 {
			picked := items[clampIdx(dd.idx, len(items))]
			fieldIdx := dd.fieldIdx
			f.dropdown = nil
			a.ui.overlayInsert = false
			a.commitFormFieldValue(f, fieldIdx, picked.id)
		}
		return
	}

	// Toggle check in multiselect mode
	if dd.multiSelect && ((!dd.insertMode && k.Name == "space") || k.Name == "tab") {
		if len(items) > 0 {
			it := items[clampIdx(dd.idx, len(items))]
			if newTag, ok := strings.CutPrefix(it.id, "__create__:"); ok && newTag != "" {
				dd.items = append(dd.items, pickerItem{
					id:    newTag,
					label: "#" + newTag,
					badge: "tag",
					color: "pink",
				})
				dd.selected[newTag] = true
				dd.buf.Clear()
				dd.idx = 0
				return
			}
			dd.selected[it.id] = !dd.selected[it.id]
		}
		return
	}

	if dd.insertMode {
		switch k.Name {
		case "down", "ctrl+n":
			dd.idx = clampIdx(dd.idx+1, len(items))
		case "up", "ctrl+p":
			dd.idx = clampIdx(dd.idx-1, len(items))
		default:
			if dd.buf.HandleReadline(k) {
				dd.idx = 0
			}
		}
		return
	}

	switch k.Name {
	case "j", "down":
		dd.idx = clampIdx(dd.idx+1, len(items))
	case "k", "up":
		dd.idx = clampIdx(dd.idx-1, len(items))
	case "g":
		dd.idx = 0
	case "G":
		dd.idx = clampIdx(len(items)-1, len(items))
	case "i", "a", "/":
		dd.insertMode = true
		a.ui.overlayInsert = true
	case "q":
		cancelFn := dd.onCancel
		f.dropdown = nil
		a.ui.overlayInsert = false
		if cancelFn != nil {
			cancelFn()
		}
	}
}
