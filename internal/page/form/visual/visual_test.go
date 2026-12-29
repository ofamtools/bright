package visual

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

func TestPickForClassifiesColorThemeAndIcon(t *testing.T) {
	p, ok := PickFor(0, "color", "Color", domain.PropEnum, "", []string{"cyan", "emerald"}, "cyan", "enter", false, nil)
	if !ok || p.Kind != KindColor || p.Mode != ModeSemantic || p.Current != "cyan" {
		t.Fatalf("semantic color pick = %+v, ok=%v", p, ok)
	}

	p, ok = PickFor(1, "accent", "Accent", domain.PropColor, "", nil, "#38BDF8", "enter", false, nil)
	if !ok || p.Kind != KindColor || p.Mode != ModeHex {
		t.Fatalf("hex color pick = %+v, ok=%v", p, ok)
	}

	p, ok = PickFor(2, "themeId", "Theme", domain.PropRef, "theme", nil, "obsidian", "enter", false, nil)
	if !ok || p.Kind != KindTheme || !p.AllowEmpty {
		t.Fatalf("theme pick = %+v, ok=%v", p, ok)
	}

	p, ok = PickFor(3, "badge", "Badge", domain.PropIcon, "", nil, "◈", "enter", false, nil)
	if !ok || p.Kind != KindIcon || p.Current != "◈" {
		t.Fatalf("typed icon pick = %+v, ok=%v", p, ok)
	}

	p, ok = PickFor(4, "icon", "Icon", domain.PropString, "", nil, "★", "i", false, nil)
	if !ok || p.Kind != KindIcon {
		t.Fatalf("named icon pick = %+v, ok=%v", p, ok)
	}

	p, ok = PickFor(6, "color", "Color", domain.PropColor, "", nil, "teal", "enter", false, nil)
	if !ok || p.Mode != ModeSemantic {
		t.Fatalf("a palette name in a color field must stay one: %+v, ok=%v", p, ok)
	}
	if IsIconField("showIcon", domain.PropBool) || IsIconField("statusIcon", domain.PropEnum) {
		t.Fatal("only text fields are icons by their name")
	}

	if _, ok := PickFor(5, "title", "Title", domain.PropString, "", nil, "Hello", "enter", false, nil); ok {
		t.Fatal("plain title field must not open visual picker")
	}
}

func TestSwatchColorResolvesHexAndSemantic(t *testing.T) {
	pal := render.DefaultPalette()
	if SwatchColor("#38BDF8", pal).IsDefault() {
		t.Fatal("expected hex color to resolve")
	}
	if SwatchColor("cyan", pal).IsDefault() {
		t.Fatal("expected semantic cyan to resolve")
	}
	if !SwatchColor("not-a-color", pal).IsDefault() {
		t.Fatal("unknown color must return default")
	}
}

type pickersOff struct{ page.Snapshot }

func (pickersOff) Flag(string, bool) bool { return false }

func TestDrawValueWithThePickersOff(t *testing.T) {
	pal, sc := render.DefaultPalette(), render.NewScreen(40, 1)
	draw := func(name string, typ domain.PropertyType, val any) bool {
		return DrawValue(sc, pickersOff{}, 0, 0, 40, name, typ, nil, val, false, vt.ColorDefault, pal)
	}
	if draw("icon", domain.PropIcon, "") || draw("color", domain.PropEnum, "cyan") {
		t.Fatal("icon and enum fields must fall back to their standard widgets")
	}
	if !draw("bg", domain.PropColor, "#38BDF8") {
		t.Fatal("a color field keeps its sample")
	}
	var line strings.Builder
	for x := range 40 {
		line.WriteRune(sc.CellAt(x, 0).Rune)
	}
	if got := line.String(); !strings.Contains(got, "██ #38BDF8") || strings.Contains(got, "▾") {
		t.Fatalf("plain sample = %q", got)
	}
}
