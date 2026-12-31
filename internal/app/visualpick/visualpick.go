// Package visualpick wires Mabuchii's visual field pickers (color swatch grid,
// 2-pane live theme preview, and categorized glyph table) into the app shell.
package visualpick

import (
	"fmt"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/colorpick"
	"ofam.dev/mabuchii/internal/page/form"
	"ofam.dev/mabuchii/internal/page/form/visual"
	"ofam.dev/mabuchii/internal/page/glyphs"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/page/themepick"
)

// Setting is the opt-out boolean setting ID for visual field pickers.
const Setting = visual.Setting

// ThemeSpec constructs the 2-pane live theme picker spec.
func ThemeSpec(themes []domain.Record, current string, allowEmpty, insert bool) page.Spec {
	return themepick.Spec(themepick.Ask{
		Title:      "Pick Color Theme",
		Themes:     themes,
		Current:    current,
		AllowEmpty: allowEmpty,
		Insert:     insert,
	})
}

// Spec constructs the appropriate visual picker spec for a form.PickVisual result.
func Spec(ask form.PickVisual, themes []domain.Record) page.Spec {
	switch ask.Kind {
	case visual.KindTheme:
		return themepick.Spec(themepick.Ask{
			Title:      "Pick Theme · " + ask.Label,
			Themes:     themes,
			Current:    ask.Current,
			AllowEmpty: ask.AllowEmpty,
		})
	case visual.KindIcon:
		return glyphs.Spec(glyphs.Ask{
			Title:   "Pick Icon · " + ask.Label,
			Current: ask.Current,
		})
	default:
		return colorpick.Spec(colorpick.Ask{
			Title:   ask.Label,
			Current: ask.Current,
			HexMode: ask.Mode == visual.ModeHex,
			Options: ask.Options,
		})
	}
}

// Picked extracts the selected value from any visual picker result.
func Picked(answer any) (string, bool) {
	switch res := answer.(type) {
	case colorpick.Picked:
		return res.Value, true
	case themepick.Picked:
		return res.ID, true
	case glyphs.Picked:
		return res.Glyph, true
	}
	return "", false
}

// FallbackThemeItems builds plain list items when ui.visual_pickers is disabled.
func FallbackThemeItems(themes []domain.Record, cur string) []picker.Item {
	items := make([]picker.Item, 0, len(themes))
	for _, th := range themes {
		badge, col := "theme", "magenta"
		if th.ID == cur {
			badge, col = "active", "emerald"
		}
		items = append(items, picker.Item{
			ID:     th.ID,
			Label:  th.Title(),
			Badge:  badge,
			Detail: fmt.Sprintf("bg=%s accent=%s focus=%s", th.StringProp("bg"), th.StringProp("accent"), th.StringProp("focus")),
			Color:  col,
		})
	}
	return items
}
