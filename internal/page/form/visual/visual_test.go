package visual

import (
	"testing"

	"bright/internal/domain"
	"bright/internal/render"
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
