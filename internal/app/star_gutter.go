package app

import (
	"cmp"
	"slices"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

const (
	// starGutterWidth reserves a fixed 2-cell left gutter on every list row:
	// 1-char glyph ('★' when starred, ' ' when unstarred) + 1 trailing space
	// so rendered content stays strictly column-aligned across all rows.
	starGutterWidth = render.StarGutterWidth
	starGlyph       = render.StarGlyph
)

// drawStarGutter renders the universal 1-char star glyph in a fixed-width gutter
// ("★ " when starred, "  " when unstarred) and returns x + starGutterWidth.
func (c *chrome) drawStarGutter(x, y int, starred bool, bg vt.Color, pal render.Palette) int {
	return c.screen.DrawStarGutter(x, y, starred, bg, pal)
}

// starredTextStyle returns distinct warm highlight styling for starred items
// without colliding with exclusive pal.Focus.
func starredTextStyle(starred bool, baseFG vt.Color, baseAttr vt.Attr, pal render.Palette) (vt.Color, vt.Attr) {
	return render.StarredText(starred, baseFG, baseAttr, pal)
}

func (u *uiState) isRecordStarred(rec domain.Record) bool {
	if rec.BoolProp("starred") {
		return true
	}
	if rec.Kind == "pane" {
		if stored, ok := u.loaded(rec.Ref()); ok && stored.BoolProp("starred") {
			return true
		}
	}
	return false
}

// recordPinStarTier orders pinned records first, then starred records, then regular records.
func recordPinStarTier(rec domain.Record) int {
	if rec.BoolProp("pinned") {
		return 0
	}
	if rec.BoolProp("starred") {
		return 1
	}
	return 2
}

// sortPinnedStarredFirst stably floats pinned records, then starred records,
// ahead of regular records while preserving relative order within each tier.
func sortPinnedStarredFirst(recs []domain.Record) {
	slices.SortStableFunc(recs, func(a, b domain.Record) int {
		return cmp.Compare(recordPinStarTier(a), recordPinStarTier(b))
	})
}

// pickerLabelForRecord prefixes pinned or starred records with the universal star glyph
// ("★ ") for scannable display inside picker lists.
func pickerLabelForRecord(rec domain.Record) string {
	title := rec.Title()
	if rec.BoolProp("pinned") || rec.BoolProp("starred") {
		return starGlyph + " " + title
	}
	return title
}
