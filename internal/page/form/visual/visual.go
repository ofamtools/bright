// Package visual classifies form fields that open dedicated visual pickers
// (colors, themes, icons/glyphs) and draws inline swatches for them.
package visual

import (
	"cmp"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// Setting controls whether color, theme, and icon/glyph fields open visual pickers.
const Setting = "ui.visual_pickers"

// Picker kinds emitted by form.Page via Pick.
const (
	KindColor = "color"
	KindTheme = "theme"
	KindIcon  = "icon"
)

// Color return modes for KindColor.
const (
	ModeSemantic = "semantic"
	ModeHex      = "hex"
)

// Pick is a value object asking the shell to open a visual picker for one form field.
type Pick struct {
	FieldIdx   int
	Name       string
	Label      string
	Kind       string
	Mode       string
	Current    string
	Options    []string
	AllowEmpty bool
}

// SemanticNames is Mabuchii's 21 semantic palette tokens in hue order.
var SemanticNames = []string{
	"cyan", "sky", "blue", "indigo", "violet", "plum", "magenta", "orchid", "pink",
	"rose", "crimson", "orange", "amber", "gold", "lime", "emerald", "jade", "teal",
	"slate", "zinc", "muted",
}

// Enabled reports whether visual field pickers are enabled in settings.
func Enabled(s page.Snapshot) bool { return s == nil || s.Flag(Setting, true) }

// IsSemanticName reports whether name matches one of Mabuchii's semantic palette tokens.
func IsSemanticName(name string) bool {
	return slices.Contains(SemanticNames, strings.ToLower(strings.TrimSpace(name)))
}

// SwatchColor resolves a "#RRGGBB" hex string or semantic palette token into a TrueColor value.
func SwatchColor(raw string, pal render.Palette) vt.Color {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return vt.ColorDefault
	}
	if c := render.Hex(raw); !c.IsDefault() {
		return c
	}
	if IsSemanticName(raw) {
		return pal.SemanticColor(raw)
	}
	return vt.ColorDefault
}

// IsIconField reports whether a field represents a visual icon or glyph.
func IsIconField(name string, typ domain.PropertyType) bool {
	if typ == domain.PropIcon {
		return true
	}
	if typ != domain.PropString && typ != "" {
		return false
	}
	lower := strings.ToLower(strings.TrimSpace(name))
	return lower == "icon" || lower == "glyph" || strings.HasSuffix(name, "Icon") || strings.HasSuffix(name, "Glyph")
}

// ColorMode reports whether a field represents a color and whether it edits hex or semantic names.
func ColorMode(name string, typ domain.PropertyType, opts []string, cur string) (string, bool) {
	lower := strings.ToLower(strings.TrimSpace(name))
	isColor := lower == "color" || strings.HasSuffix(name, "Color")
	if typ == domain.PropColor {
		if isColor && cur != "" && render.Hex(cur).IsDefault() {
			return ModeSemantic, true // a palette name, such as a topic's, stays one
		}
		return ModeHex, true
	}
	isNamed := isColor || strings.HasSuffix(name, "Bg") || strings.HasSuffix(name, "Accent")
	if !isNamed {
		return "", false
	}
	if typ == domain.PropEnum || len(opts) > 0 {
		return ModeSemantic, true
	}
	if typ != domain.PropString && typ != "" {
		return "", false
	}
	if strings.HasPrefix(strings.TrimSpace(cur), "#") || strings.HasSuffix(name, "Bg") || strings.HasSuffix(name, "Accent") {
		return ModeHex, true
	}
	return ModeSemantic, true
}

// PickFor returns a visual picker request if activating this field should open one.
func PickFor(idx int, name, label string, typ domain.PropertyType, targetKind string, opts []string, val any, key string, required bool, s page.Snapshot) (Pick, bool) {
	if !Enabled(s) || (key != "enter" && key != "space" && key != "i") {
		return Pick{}, false
	}
	cur := strings.TrimSpace(domain.FormatValue(val))
	lbl := cmp.Or(label, name)
	if typ == domain.PropRef && targetKind == "theme" {
		return Pick{FieldIdx: idx, Name: name, Label: lbl, Kind: KindTheme, Current: cur, AllowEmpty: !required}, true
	}
	if IsIconField(name, typ) {
		return Pick{FieldIdx: idx, Name: name, Label: lbl, Kind: KindIcon, Current: cur}, true
	}
	if mode, ok := ColorMode(name, typ, opts, cur); ok {
		return Pick{FieldIdx: idx, Name: name, Label: lbl, Kind: KindColor, Mode: mode, Current: cur, Options: slices.Clone(opts)}, true
	}
	return Pick{}, false
}

// DrawValue draws a visual swatch or glyph preview inline inside a form row.
// Returns true when handled. With the pickers off, only a color field keeps its plain sample.
func DrawValue(sc *render.Screen, s page.Snapshot, x, y, w int, name string, typ domain.PropertyType, opts []string, val any, focused bool, rowBG vt.Color, pal render.Palette) bool {
	on := Enabled(s)
	if !on && typ != domain.PropColor {
		return false
	}
	cur := strings.TrimSpace(domain.FormatValue(val))
	if _, isColor := ColorMode(name, typ, opts, cur); isColor {
		swCol := SwatchColor(cur, pal)
		cx := x
		if !swCol.IsDefault() && w >= 4 {
			sc.SetCell(cx, y, vt.Cell{Rune: '█', FG: swCol, BG: rowBG, Width: 1})
			sc.SetCell(cx+1, y, vt.Cell{Rune: '█', FG: swCol, BG: rowBG, Width: 1})
			sc.SetCell(cx+2, y, vt.Cell{Rune: ' ', FG: pal.Text, BG: rowBG, Width: 1})
			cx += 3
		}
		text := cur
		if on {
			text = cmp.Or(cur, "(pick color)") + " ▾"
		}
		fg := pal.Text
		if cur == "" {
			fg = pal.Muted
		}
		sc.DrawTruncated(cx, y, max(0, x+w-cx), text, fg, rowBG, vt.AttrBold)
		return true
	}
	if IsIconField(name, typ) {
		if cur == "" {
			sc.DrawTruncated(x, y, w, "— (enter to pick glyph)", pal.Muted, rowBG, vt.AttrItalic)
			return true
		}
		bg, fg := pal.SurfaceHi, pal.Cyan
		if focused {
			bg, fg = pal.Accent, pal.Bg
		}
		cx := sc.DrawBadge(x, y, x+w, cur, fg, bg, true)
		sc.DrawTruncated(cx+1, y, max(0, x+w-cx-1), "▾", pal.Muted, rowBG, 0)
		return true
	}
	return false
}
