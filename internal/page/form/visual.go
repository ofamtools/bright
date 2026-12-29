package form

import (
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/form/visual"
)

// PickVisual asks for a visual color, theme, or icon/glyph picker.
type PickVisual = visual.Pick

func (p *Page) pickVisual(idx int, fld Field, key string, s page.Snapshot) ([]page.Effect, bool) {
	if pick, ok := visual.PickFor(idx, fld.Name, fld.Label, fld.Type, fld.TargetKind, fld.Options, fld.Value, key, p.required[fld.Name], s); ok {
		return []page.Effect{page.Result{Value: pick}}, true
	}
	return nil, false
}
