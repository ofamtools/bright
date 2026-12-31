package app

import (
	"context"
	"slices"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/form"
	"ofam.dev/mabuchii/internal/render"
)

// editRecord edits the property that has the focus, or the whole record. In the editorial layout
// the property turns into its input where it stands.
func (a *App) editRecord(rec domain.Record) {
	if fresh, err := a.stored(context.Background(), rec.Ref()); err == nil {
		rec = fresh
	}
	prop := ""
	if f, ok := a.hostedFacts(); ok && f.HasFocused && f.Focused.Ref() == rec.Ref() {
		prop = f.Extra["property"]
	}
	if prop == "" {
		a.openTailoredRecordEditor(rec)
		return
	}
	fields := a.ui.recordFields(rec)
	at := slices.IndexFunc(fields, func(f form.Field) bool { return f.Name == prop })
	if at < 0 {
		a.openTailoredRecordEditor(rec)
		return
	}
	fld := fields[at]
	if form.Layout(newPageSnapshot(a)) != form.LayoutEditorial || form.Structured(fld) {
		noticeMsg, noticeTone := a.emptyNotice(rec)
		labelProp := a.ui.schemaFor(rec.Kind).EffectiveLabelProp()
		a.openFormDialog(form.Ask{Record: rec, Fields: fields, StartIdx: at, LabelProp: labelProp, Notice: noticeMsg, NoticeTone: noticeTone}, false, nil)
		return
	}
	if fld.Type == domain.PropBool {
		rec = a.ensurePersistedRecord(rec) // a synthetic file/dir/pane is persisted by its first change
		a.runAction("record.set", map[string]any{"kind": rec.Kind, "id": rec.ID, "key": prop, "value": !domain.Truthy(fld.Value)})
		return
	}
	a.openFormDialog(form.Ask{Record: rec, Fields: []form.Field{fld}, Flip: true}, false, nil)
	a.tellOpenModal(page.Command{Name: "act:e"})
}

// flipBox is where the property with the focus stands on the page, with room for its input.
func (a *App) flipBox(area, middle render.Rect, fp *form.Page) render.Rect {
	box := middle
	if f, ok := a.hostedFacts(); ok {
		if zone, ok := a.screen.FindHit("page", "row", "spot", f.Cursor.At); ok {
			box = zone.Rect
		}
	}
	h := fp.FlipHeight(box.W, newPageSnapshot(a))
	if box != middle {
		h = max(h, box.H)
	}
	box.H = min(h, area.H)
	box.Y = max(area.Y, min(box.Y, area.Y+area.H-box.H))
	return box
}
