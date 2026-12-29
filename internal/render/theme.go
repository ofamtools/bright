package render

import (
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/o-term/vt"
	oscreen "ofam.dev/o-tui/screen"
)

// Palette defines all semantic UI colors; layout-identical to ofam.dev/o-tui/screen.Palette
// while layering Bright's domain.LookupStatusIndicator resolution on SemanticColor/StatusColor.
type Palette struct {
	Name        string
	Bg          vt.Color
	Surface     vt.Color
	SurfaceHi   vt.Color
	Border      vt.Color
	BorderFocus vt.Color
	Accent      vt.Color
	Focus       vt.Color
	FocusBg     vt.Color
	Text        vt.Color
	TextDim     vt.Color
	Muted       vt.Color
	Amber       vt.Color
	Orange      vt.Color
	Gold        vt.Color
	Emerald     vt.Color
	Jade        vt.Color
	Teal        vt.Color
	Lime        vt.Color
	Cyan        vt.Color
	Sky         vt.Color
	Rose        vt.Color
	Crimson     vt.Color
	Magenta     vt.Color
	Orchid      vt.Color
	Pink        vt.Color
	Blue        vt.Color
	Indigo      vt.Color
	Violet      vt.Color
	Plum        vt.Color
	Slate       vt.Color
	Zinc        vt.Color
	RunningBg   vt.Color
	NoProject   vt.Color
	Incoming    vt.Color
}

func DefaultPalette() Palette { return Palette(oscreen.DefaultPalette()) }

// PaletteFromRecord projects a store `theme` record into a live Palette.
func PaletteFromRecord(rec domain.Record) Palette {
	props := map[string]string{}
	for _, k := range []string{"bg", "surface", "accent", "focus", "focusBg", "text", "muted", "noProject", "incoming"} {
		if v := rec.StringProp(k); v != "" {
			props[k] = v
		}
	}
	return Palette(oscreen.PaletteFromMap(rec.ID, props))
}

func Hex(s string) vt.Color { return oscreen.Hex(s) }
func BlendColor(bg, fg vt.Color, pct int, fallback vt.Color) vt.Color {
	return oscreen.BlendColor(bg, fg, pct, fallback)
}

func ResolveIndicatorColor(token string, pal Palette) vt.Color {
	return pal.ResolveIndicatorColor(token)
}
func (p Palette) ResolveIndicatorColor(token string) vt.Color {
	return oscreen.Palette(p).ResolveIndicatorColor(token)
}

func StatusColor(status string, pal Palette) vt.Color { return pal.StatusColor(status) }

func (p Palette) StatusColor(status string) vt.Color {
	if spec, ok := domain.LookupStatusIndicator(status); ok {
		return p.ResolveIndicatorColor(spec.ColorToken)
	}
	return p.SemanticColor(status)
}

// SemanticColor resolves Bright domain status tokens first, then falls back to o-tui/screen.
func (p Palette) SemanticColor(name string) vt.Color {
	norm := strings.ToLower(strings.TrimSpace(name))
	if norm == "" {
		return p.TextDim
	}
	if spec, ok := domain.LookupStatusIndicator(norm); ok {
		return p.ResolveIndicatorColor(spec.ColorToken)
	}
	return oscreen.Palette(p).SemanticColor(norm)
}

func (p Palette) SpotColor(status string) (vt.Color, bool) {
	return oscreen.Palette(p).SpotColor(status)
}

// DotBlockBg gives Bright status precedence over noun colour while guaranteeing non-focus output.
func (p Palette) DotBlockBg(status, nounColor string) vt.Color {
	for _, name := range []string{status, nounColor} {
		if c := p.SemanticColor(name); c != p.TextDim && c != p.Focus && c != p.FocusBg {
			return c
		}
	}
	return oscreen.Palette(p).DotBlockBg(status, nounColor)
}
