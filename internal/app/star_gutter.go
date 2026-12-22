package app

import (
	"bright/internal/domain"
	"bright/internal/render"
	"bright/internal/vt"
)

const (
	// starGutterWidth reserves a fixed 2-cell left gutter on every list row:
	// 1-char glyph ('★' when starred, ' ' when unstarred) + 1 trailing space
	// so rendered content stays strictly column-aligned across all rows.
	starGutterWidth = 2
	starGlyph       = "★"
)

// drawStarGutter renders the universal 1-char star glyph in a fixed-width gutter
// ("★ " when starred, "  " when unstarred) and returns x + starGutterWidth.
func (a *App) drawStarGutter(x, y int, starred bool, bg vt.Color, pal render.Palette) int {
	if starred {
		a.screen.DrawText(x, y, 1, starGlyph, pal.Amber, bg, vt.AttrBold)
		a.screen.DrawText(x+1, y, 1, " ", pal.Text, bg, 0)
	} else {
		a.screen.DrawText(x, y, starGutterWidth, "  ", pal.Muted, bg, 0)
	}
	return x + starGutterWidth
}

// starredTextStyle returns distinct warm highlight styling for starred items
// without colliding with exclusive pal.Focus.
func starredTextStyle(starred bool, baseFG vt.Color, baseAttr vt.Attr, pal render.Palette) (vt.Color, vt.Attr) {
	if !starred {
		return baseFG, baseAttr
	}
	return pal.Amber, baseAttr | vt.AttrBold
}

func (a *App) isTaskStarred(id string) bool {
	if id == "" {
		return false
	}
	for _, t := range a.ui.cache.tasks {
		if t.ID == id {
			return t.BoolProp("starred")
		}
	}
	return false
}

func (a *App) isRecordStarred(rec domain.Record) bool {
	if rec.BoolProp("starred") {
		return true
	}
	if rec.Kind == "pane" {
		if stored, ok := a.ui.cache.dotRecords[rec.Ref()]; ok && stored.BoolProp("starred") {
			return true
		}
	}
	return false
}
