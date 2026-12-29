package colorpick

import (
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// Swatch is one selectable color entry in the visual color picker.
type Swatch struct {
	Name  string
	Hex   string
	Group string
}

var semanticSwatches = []Swatch{
	{"cyan", "#38BDF8", "Palette"}, {"sky", "#0EA5E9", "Palette"}, {"blue", "#60A5FA", "Palette"},
	{"indigo", "#818CF8", "Palette"}, {"violet", "#A78BFA", "Palette"}, {"plum", "#A855F7", "Palette"},
	{"magenta", "#E879F9", "Palette"}, {"orchid", "#D946EF", "Palette"}, {"pink", "#C084FC", "Palette"},
	{"rose", "#FB7185", "Palette"}, {"crimson", "#F43F5E", "Palette"}, {"orange", "#FB923C", "Palette"},
	{"amber", "#F59E0B", "Palette"}, {"gold", "#FACC15", "Palette"}, {"lime", "#A3E635", "Palette"},
	{"emerald", "#34D399", "Palette"}, {"jade", "#10B981", "Palette"}, {"teal", "#2DD4BF", "Palette"},
	{"slate", "#7C8EA6", "Palette"}, {"zinc", "#71717A", "Palette"}, {"muted", "#64748B", "Palette"},
}

var extraHexSwatches = []Swatch{
	{"obsidian", "#11111B", "Surfaces"}, {"charcoal", "#181825", "Surfaces"}, {"graphite", "#222236", "Surfaces"},
	{"midnight", "#0B1120", "Surfaces"}, {"navy", "#131C31", "Surfaces"}, {"pine", "#0B1312", "Surfaces"},
	{"forest", "#121E1C", "Surfaces"}, {"espresso", "#1D1A0C", "Surfaces"}, {"plum-bg", "#361433", "Surfaces"},
	{"snow", "#F8FAFC", "Light"}, {"ice", "#E2E8F0", "Light"}, {"mint-ice", "#ECFDF5", "Light"},
	{"cream", "#F5F1DC", "Light"}, {"silver", "#94A3B8", "Light"},
	{"hot-pink", "#FF2E97", "Accents"}, {"flame", "#FF5C1A", "Accents"}, {"coral", "#FF6B6B", "Accents"},
	{"electric", "#00D4FF", "Accents"}, {"acid", "#C6F63D", "Accents"},
}

func buildSwatches(ask Ask) []Swatch {
	out := slices.Clone(semanticSwatches)
	if ask.HexMode {
		out = append(out, extraHexSwatches...)
		if norm, ok := NormalizeHex(ask.Current); ok {
			if !slices.ContainsFunc(out, func(s Swatch) bool { return strings.EqualFold(s.Hex, norm) }) {
				out = append([]Swatch{{Name: "current", Hex: norm, Group: "Current"}}, out...)
			}
		}
		return out
	}
	for _, opt := range ask.Options {
		opt = strings.TrimSpace(opt)
		if opt == "" {
			continue
		}
		if !slices.ContainsFunc(out, func(s Swatch) bool { return strings.EqualFold(s.Name, opt) }) {
			out = append(out, Swatch{Name: opt, Hex: hexOfColor(render.DefaultPalette().SemanticColor(opt)), Group: "Options"})
		}
	}
	return out
}

// NormalizeHex parses "#RGB" or "#RRGGBB" (with or without leading '#') into uppercase "#RRGGBB".
func NormalizeHex(raw string) (string, bool) {
	s := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), "#"))
	if len(s) == 3 {
		s = string([]byte{s[0], s[0], s[1], s[1], s[2], s[2]})
	}
	if len(s) != 6 {
		return "", false
	}
	if render.Hex("#" + s).IsDefault() {
		return "", false
	}
	return "#" + strings.ToUpper(s), true
}

func hexOfColor(c vt.Color) string {
	if !c.IsRGB() {
		return "#94A3B8"
	}
	r, g, b := c.Components()
	return fmt.Sprintf("#%02X%02X%02X", r, g, b)
}

func swatchColor(sw Swatch, hexMode bool, pal render.Palette) vt.Color {
	if hexMode {
		if c := render.Hex(sw.Hex); !c.IsDefault() {
			return c
		}
	}
	if c := pal.SemanticColor(sw.Name); c != pal.TextDim {
		return c
	}
	if c := render.Hex(sw.Hex); !c.IsDefault() {
		return c
	}
	return pal.TextDim
}

func contrastFG(bg vt.Color, pal render.Palette) vt.Color {
	if !bg.IsRGB() {
		return pal.Text
	}
	r, g, b := bg.Components()
	if (299*int(r)+587*int(g)+114*int(b))/1000 >= 140 {
		return render.Hex("#0B1120")
	}
	return render.Hex("#F8FAFC")
}
