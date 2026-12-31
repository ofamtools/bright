package render

import (
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/o-term/vt"
	oscreen "ofam.dev/o-tui/screen"
)

// Palette is an alias for ofam.dev/o-tui/screen.Palette; Mabuchii palettes attach
// mabuchiiStatusTable so domain status tokens resolve automatically.
type Palette = oscreen.Palette

var mabuchiiStatusTable = oscreen.NewStatusTable(func(status string) (string, bool) {
	spec, ok := domain.LookupStatusIndicator(status)
	if !ok {
		return "", false
	}
	return spec.ColorToken, true
})

func DefaultPalette() Palette {
	return oscreen.DefaultPalette().WithStatusTable(mabuchiiStatusTable)
}

// PaletteFromRecord projects a store `theme` record into a live Palette.
func PaletteFromRecord(rec domain.Record) Palette {
	props := map[string]string{}
	for _, k := range []string{"bg", "surface", "accent", "focus", "focusBg", "text", "muted", "noProject", "incoming"} {
		if v := rec.StringProp(k); v != "" {
			props[k] = v
		}
	}
	return oscreen.PaletteFromMap(rec.ID, props).WithStatusTable(mabuchiiStatusTable)
}

func Hex(s string) vt.Color { return oscreen.Hex(s) }
func BlendColor(bg, fg vt.Color, pct int, fallback vt.Color) vt.Color {
	return oscreen.BlendColor(bg, fg, pct, fallback)
}
func ResolveIndicatorColor(token string, pal Palette) vt.Color {
	return pal.ResolveIndicatorColor(token)
}
func StatusColor(status string, pal Palette) vt.Color { return pal.StatusColor(status) }
