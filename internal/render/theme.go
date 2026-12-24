package render

import (
	"strconv"
	"strings"

	"bright/internal/domain"
	"bright/internal/vt"
)

// Palette holds resolved 24-bit TrueColor semantic tokens for the active theme.
// Immutable value object passed to pure view renderers.
// Focus and FocusBg are RESERVED EXCLUSIVELY for active keyboard focus — no noun,
// status, or badge ever uses them.
type Palette struct {
	Name        string
	Bg          vt.Color
	Surface     vt.Color
	SurfaceHi   vt.Color
	Border      vt.Color
	BorderFocus vt.Color
	Accent      vt.Color
	Focus       vt.Color // Exclusive focus accent (#FF2E97) — nothing else uses this color!
	FocusBg     vt.Color // Exclusive focus row fill (#361433) — unmistakable contrast!
	Text        vt.Color
	TextDim     vt.Color
	Muted       vt.Color
	Amber       vt.Color
	Emerald     vt.Color
	Cyan        vt.Color
	Rose        vt.Color
	Pink        vt.Color // Semantic magenta/pink for PRs/themes (distinct from Focus)
	Blue        vt.Color
	Violet      vt.Color
	RunningBg   vt.Color
}

// DefaultPalette returns the Obsidian Violet palette with an exclusive, high-contrast Focus color.
func DefaultPalette() Palette {
	return Palette{
		Name:        "obsidian",
		Bg:          Hex("#11111B"),
		Surface:     Hex("#181825"),
		SurfaceHi:   Hex("#222236"),
		Border:      Hex("#2A2A3E"),
		BorderFocus: Hex("#FF2E97"),
		Accent:      Hex("#A78BFA"),
		Focus:       Hex("#FF2E97"),
		FocusBg:     Hex("#361433"),
		Text:        Hex("#E2E8F0"),
		TextDim:     Hex("#94A3B8"),
		Muted:       Hex("#64748B"),
		Amber:       Hex("#F59E0B"),
		Emerald:     Hex("#34D399"),
		Cyan:        Hex("#38BDF8"),
		Rose:        Hex("#FB7185"),
		Pink:        Hex("#C084FC"),
		Blue:        Hex("#60A5FA"),
		Violet:      Hex("#A78BFA"),
		RunningBg:   Hex("#231D15"),
	}
}

// PaletteFromRecord projects a store `theme` record into a live Palette.
func PaletteFromRecord(rec domain.Record) Palette {
	p := DefaultPalette()
	if rec.ID != "" {
		p.Name = rec.ID
	}
	if c, ok := parseHex(rec.StringProp("bg")); ok {
		p.Bg = c
	}
	if c, ok := parseHex(rec.StringProp("surface")); ok {
		p.Surface = c
	}
	if c, ok := parseHex(rec.StringProp("accent")); ok {
		p.Accent = c
	}
	if c, ok := parseHex(rec.StringProp("focus")); ok {
		p.Focus = c
		p.BorderFocus = c
	}
	if c, ok := parseHex(rec.StringProp("focusBg")); ok {
		p.FocusBg = c
	}
	if c, ok := parseHex(rec.StringProp("text")); ok {
		p.Text = c
	}
	if c, ok := parseHex(rec.StringProp("muted")); ok {
		p.Muted = c
	}
	return p
}

// SemanticColor resolves a noun/status color name into a Palette token.
// It NEVER returns Focus or FocusBg so keyboard focus always owns an exclusive hue.
func (p Palette) SemanticColor(name string) vt.Color {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "amber", "yellow", "orange", "working", "running", "needs_input", "review", "p0":
		return p.Amber
	case "emerald", "green", "done", "passed", "passing", "approved", "ready":
		return p.Emerald
	case "cyan", "teal", "answered", "in_progress", "fetched":
		return p.Cyan
	case "rose", "red", "failed", "failing", "blocked", "exited":
		return p.Rose
	case "blue", "queued", "open", "p1":
		return p.Blue
	case "magenta", "pink":
		return p.Pink
	case "violet", "purple", "accent":
		return p.Violet
	default:
		return p.TextDim
	}
}

// SpotColor is the colour of a status drawn as a spot: a square in a lane strip, or the
// word beside one. It is false for a status that has no colour of its own, such as planned.
func (p Palette) SpotColor(status string) (vt.Color, bool) {
	switch status {
	case "passed", "done", "merged":
		return p.Emerald, true
	case "running", "working", "active", "waiting":
		return p.Amber, true
	case "review", "gate_api":
		return p.Cyan, true
	case "blocked", "failed", "cancelled":
		return p.Rose, true
	}
	return p.Muted, false
}

// Hex parses a "#RRGGBB" hex string into a vt.Color.
func Hex(s string) vt.Color {
	if c, ok := parseHex(s); ok {
		return c
	}
	return vt.ColorDefault
}

func parseHex(s string) (vt.Color, bool) {
	s = strings.TrimSpace(strings.TrimPrefix(s, "#"))
	if len(s) != 6 {
		return vt.ColorDefault, false
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return vt.ColorDefault, false
	}
	return vt.RGB(uint8((v>>16)&0xFF), uint8((v>>8)&0xFF), uint8(v&0xFF)), true
}

// DotBlockBg gives status precedence over noun colour. A custom theme
// may assign the focus colours to any of our usual semantic tokens.
func (p Palette) DotBlockBg(status, nounColor string) vt.Color {
	for _, name := range []string{status, nounColor} {
		if c := p.SemanticColor(name); c != p.TextDim && c != p.Focus && c != p.FocusBg {
			return c
		}
	}
	for _, c := range []vt.Color{p.SurfaceHi, p.Surface, p.Border, vt.ColorDefault, vt.Indexed(0)} {
		if c != p.Focus && c != p.FocusBg {
			return c
		}
	}
	return vt.Indexed(8)
}
