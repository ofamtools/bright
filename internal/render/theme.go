package render

import (
	"strconv"
	"strings"

	"bright/internal/domain"
	"ofam.dev/o-term/vt"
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
	Orange      vt.Color // Urgent input/attention status (distinct from Amber)
	Gold        vt.Color // Unread/waiting signal (distinct from Amber)
	Emerald     vt.Color
	Jade        vt.Color // Deep jade green (readable on dark and light themes)
	Teal        vt.Color // Merged/answered status (distinct from Emerald & Cyan)
	Lime        vt.Color // Active/approved status (distinct from Emerald)
	Cyan        vt.Color
	Sky         vt.Color // Crisp sky azure (readable on dark and light themes)
	Rose        vt.Color
	Crimson     vt.Color // Failed/error status (distinct from Rose)
	Magenta     vt.Color // Review/gate status (distinct from Focus & Violet)
	Orchid      vt.Color // Vivid orchid (distinct from Focus & Magenta)
	Pink        vt.Color // Semantic magenta/pink for PRs/themes (distinct from Focus)
	Blue        vt.Color
	Indigo      vt.Color // Planned/todo/draft status (distinct from Blue & Violet)
	Violet      vt.Color
	Plum        vt.Color // Rich plum purple (readable on dark and light themes)
	Slate       vt.Color // Parked/idle status (distinct from TextDim & Muted)
	Zinc        vt.Color // Cancelled/exited/closed status (distinct from Slate)
	RunningBg   vt.Color
	NoProject   vt.Color // Strong orange warning (#FF5C1A) used only for unassigned records
	Incoming    vt.Color // What the next update brings, and nothing else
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
		Orange:      Hex("#FB923C"),
		Gold:        Hex("#FACC15"),
		Emerald:     Hex("#34D399"),
		Jade:        Hex("#10B981"),
		Teal:        Hex("#2DD4BF"),
		Lime:        Hex("#A3E635"),
		Cyan:        Hex("#38BDF8"),
		Sky:         Hex("#0EA5E9"),
		Rose:        Hex("#FB7185"),
		Crimson:     Hex("#F43F5E"),
		Magenta:     Hex("#E879F9"),
		Orchid:      Hex("#D946EF"),
		Pink:        Hex("#C084FC"),
		Blue:        Hex("#60A5FA"),
		Indigo:      Hex("#818CF8"),
		Violet:      Hex("#A78BFA"),
		Plum:        Hex("#A855F7"),
		Slate:       Hex("#7C8EA6"),
		Zinc:        Hex("#71717A"),
		RunningBg:   Hex("#231D15"),
		NoProject:   Hex("#FF5C1A"),
		Incoming:    Hex("#C084FC"),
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
	if c, ok := parseHex(rec.StringProp("noProject")); ok {
		p.NoProject = c
	}
	if c, ok := parseHex(rec.StringProp("incoming")); ok {
		p.Incoming = c
	}
	p.Incoming = p.guardNonFocus(p.Incoming)
	return p
}

// ResolveIndicatorColor maps a semantic color token name to a Palette RGB color.
// It NEVER returns pal.Focus or pal.FocusBg so keyboard focus always owns an exclusive hue.
func ResolveIndicatorColor(token string, pal Palette) vt.Color {
	return pal.ResolveIndicatorColor(token)
}

// ResolveIndicatorColor maps a semantic color token name to a Palette RGB color.
func (p Palette) ResolveIndicatorColor(token string) vt.Color {
	c := p.tokenColor(token)
	return p.guardNonFocus(c)
}

// StatusColor resolves a domain status name to its unique semantic Palette color.
// It NEVER returns pal.Focus or pal.FocusBg.
func StatusColor(status string, pal Palette) vt.Color {
	return pal.StatusColor(status)
}

// StatusColor resolves a domain status name to its unique semantic Palette color.
func (p Palette) StatusColor(status string) vt.Color {
	if spec, ok := domain.LookupStatusIndicator(status); ok {
		return p.ResolveIndicatorColor(spec.ColorToken)
	}
	return p.SemanticColor(status)
}

func (p Palette) tokenColor(token string) vt.Color {
	switch strings.ToLower(strings.TrimSpace(token)) {
	case "amber", "yellow":
		return p.Amber
	case "orange":
		return p.Orange
	case "gold":
		return p.Gold
	case "emerald", "green":
		return p.Emerald
	case "jade":
		return p.Jade
	case "teal":
		return p.Teal
	case "lime":
		return p.Lime
	case "cyan":
		return p.Cyan
	case "sky":
		return p.Sky
	case "rose":
		return p.Rose
	case "crimson", "red":
		return p.Crimson
	case "magenta":
		return p.Magenta
	case "orchid":
		return p.Orchid
	case "pink":
		return p.Pink
	case "blue":
		return p.Blue
	case "indigo":
		return p.Indigo
	case "violet", "purple", "accent":
		return p.Violet
	case "plum":
		return p.Plum
	case "slate":
		return p.Slate
	case "zinc":
		return p.Zinc
	case "muted":
		return p.Muted
	default:
		if strings.HasPrefix(strings.TrimSpace(token), "#") { // a record can have its own color
			if c, ok := parseHex(token); ok {
				return c
			}
		}
		return p.TextDim
	}
}

func (p Palette) guardNonFocus(c vt.Color) vt.Color {
	if c == vt.ColorDefault || (c != p.Focus && c != p.FocusBg) {
		return c
	}
	for _, fallback := range []vt.Color{p.Cyan, p.Amber, p.Emerald, p.Blue, p.Violet, p.TextDim, p.SurfaceHi} {
		if fallback != vt.ColorDefault && fallback != p.Focus && fallback != p.FocusBg {
			return fallback
		}
	}
	return vt.Indexed(8)
}

// SemanticColor resolves a noun/status color name, or a "#RRGGBB" value, into a color.
// It NEVER returns Focus or FocusBg so keyboard focus always owns an exclusive hue.
func (p Palette) SemanticColor(name string) vt.Color {
	norm := strings.ToLower(strings.TrimSpace(name))
	if norm == "" {
		return p.TextDim
	}
	if spec, ok := domain.LookupStatusIndicator(norm); ok {
		return p.ResolveIndicatorColor(spec.ColorToken)
	}
	switch norm {
	case "fetched":
		return p.guardNonFocus(p.Cyan)
	}
	return p.ResolveIndicatorColor(norm)
}

// SpotColor is the colour of a status drawn as a spot: a square in a lane strip, or the
// word beside one. It is false for a status that has no colour of its own, such as planned.
func (p Palette) SpotColor(status string) (vt.Color, bool) {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "passed", "done":
		return p.guardNonFocus(p.Emerald), true
	case "merged":
		return p.guardNonFocus(p.Teal), true
	case "running", "working", "waiting":
		return p.guardNonFocus(p.Amber), true
	case "active":
		return p.guardNonFocus(p.Lime), true
	case "review":
		return p.guardNonFocus(p.Cyan), true
	case "gate_api":
		return p.guardNonFocus(p.Magenta), true
	case "needs_input":
		return p.guardNonFocus(p.Orange), true
	case "in_progress":
		return p.guardNonFocus(p.Blue), true
	case "queued":
		return p.guardNonFocus(p.Gold), true
	case "open":
		return p.guardNonFocus(p.Blue), true
	case "blocked":
		return p.guardNonFocus(p.Rose), true
	case "failed", "failing", "error":
		return p.guardNonFocus(p.Crimson), true
	case "parked", "paused":
		return p.guardNonFocus(p.Slate), true
	case "cancelled", "canceled":
		return p.guardNonFocus(p.Zinc), true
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

// BlendColor mixes pct% of fg onto bg when both are RGB colors, or returns fallback otherwise.
func BlendColor(bg, fg vt.Color, pct int, fallback vt.Color) vt.Color {
	if !bg.IsRGB() || !fg.IsRGB() {
		return fallback
	}
	pct = max(0, min(100, pct))
	br, bgc, bb := bg.Components()
	fr, fgc, fb := fg.Components()
	mix := func(a, b uint8) uint8 {
		return uint8((int(a)*(100-pct) + int(b)*pct) / 100)
	}
	return vt.RGB(mix(br, fr), mix(bgc, fgc), mix(bb, fb))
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
