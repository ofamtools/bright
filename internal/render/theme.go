package render

import (
	"strconv"
	"strings"

	"bright/internal/domain"
	"bright/internal/vt"
)

// Palette holds resolved 24-bit TrueColor semantic tokens for the active theme.
// Immutable value object passed to pure view renderers.
type Palette struct {
	Name        string
	Bg          vt.Color
	Surface     vt.Color
	SurfaceHi   vt.Color
	Border      vt.Color
	BorderFocus vt.Color
	Accent      vt.Color
	Focus       vt.Color
	Text        vt.Color
	TextDim     vt.Color
	Muted       vt.Color
	Amber       vt.Color
	Emerald     vt.Color
	Cyan        vt.Color
	Rose        vt.Color
	Blue        vt.Color
	Violet      vt.Color
	RunningBg   vt.Color
}

// DefaultPalette returns the Obsidian Violet palette inspired by example.png / e2.png.
func DefaultPalette() Palette {
	return Palette{
		Name:        "obsidian",
		Bg:          Hex("#11111B"),
		Surface:     Hex("#181825"),
		SurfaceHi:   Hex("#222236"),
		Border:      Hex("#2A2A3E"),
		BorderFocus: Hex("#EC4899"),
		Accent:      Hex("#A78BFA"),
		Focus:       Hex("#EC4899"),
		Text:        Hex("#E2E8F0"),
		TextDim:     Hex("#94A3B8"),
		Muted:       Hex("#64748B"),
		Amber:       Hex("#F59E0B"),
		Emerald:     Hex("#34D399"),
		Cyan:        Hex("#38BDF8"),
		Rose:        Hex("#FB7185"),
		Blue:        Hex("#60A5FA"),
		Violet:      Hex("#C084FC"),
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
	if c, ok := parseHex(rec.StringProp("text")); ok {
		p.Text = c
	}
	if c, ok := parseHex(rec.StringProp("muted")); ok {
		p.Muted = c
	}
	return p
}

// SemanticColor resolves a noun/status color name into a Palette token.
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
	case "magenta", "pink", "focus":
		return p.Focus
	case "violet", "purple", "accent":
		return p.Accent
	default:
		return p.TextDim
	}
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
