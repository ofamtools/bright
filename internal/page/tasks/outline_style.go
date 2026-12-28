package tasks

import (
	"cmp"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/dotstrip"
	"bright/internal/render"
	"bright/internal/vt"
)

// tasksDoneStrikethroughEnabled reports whether done tasks render with subtle
// italic + strikethrough styling instead of dimmed text (opt-out via
// `ui.tasks_done_strikethrough`).
func tasksDoneStrikethroughEnabled(s page.Snapshot) bool {
	return s.Flag("ui.tasks_done_strikethrough", true)
}

// tasksFocusPlainTitleEnabled reports whether the focused task's title/body text
// temporarily reverts to plain, easy-to-read text while the rest of the row
// retains its status and theme styling (opt-out via `ui.tasks_focus_plain_title`).
func tasksFocusPlainTitleEnabled(s page.Snapshot) bool {
	if s == nil {
		return true
	}
	return s.Flag("ui.tasks_focus_plain_title", true)
}

// isTaskUnstyled reports whether t explicitly opts out of done/status text styling.
func isTaskUnstyled(t domain.Record) bool {
	return t.BoolProp("unstyled")
}

// resolveTaskTitleStyle applies unstyled-task and focused-plain-title overrides
// to the task title/body text only, leaving row chrome, glyphs, and badges intact.
func resolveTaskTitleStyle(unstyled, selected, editing, focusPlain bool, titleFG vt.Color, titleAttr vt.Attr, pal render.Palette) (vt.Color, vt.Attr) {
	if unstyled || (selected && !editing && focusPlain) {
		return nonFocusGutterColor(pal.Text, pal), 0
	}
	return titleFG, titleAttr
}

// applyDoneTaskStyle applies readable muted italic + strikethrough styling to
// done task text without harsh AttrDim, keeping pal.Focus and project colors untouched.
func applyDoneTaskStyle(status string, strikeOn bool, titleFG vt.Color, titleAttr vt.Attr, pal render.Palette) (vt.Color, vt.Attr) {
	if !strikeOn || !strings.EqualFold(strings.TrimSpace(status), "done") {
		return titleFG, titleAttr
	}
	return nonFocusGutterColor(pal.Muted, pal), (titleAttr &^ (vt.AttrDim | vt.AttrBold)) | vt.AttrItalic | vt.AttrStrike
}

func tagColor(tagName string, pal render.Palette, s page.Snapshot) vt.Color {
	return pal.SemanticColor(tagTone(tagName, s))
}

func tagTone(tagName string, s page.Snapshot) string {
	want := strings.ToLower(domain.NormalizeTagName(tagName))
	for tg := range s.Records("tag") {
		if strings.ToLower(tg.StringProp("name")) == want {
			return colorName(cmp.Or(tg.StringProp("color"), "pink"))
		}
	}
	return "pink"
}

func drawTagChips(scr *render.Screen, x, y, maxX int, tags []string, pal render.Palette, s page.Snapshot) {
	for _, tg := range tags {
		if x >= maxX-5 {
			break
		}
		x = scr.DrawBadge(x, y, maxX, "#"+tg, pal.Bg, tagColor(tg, pal, s), true) + 1
	}
}

func drawOutlineBadges(scr *render.Screen, bx, ry int, ownerRect render.Rect, t domain.Record, badges []outlineBadge, bg vt.Color) {
	for _, b := range badges {
		var attr vt.Attr
		if b.bold {
			attr = vt.AttrBold
		}
		startX := bx
		w := len([]rune(b.text))
		endX := scr.DrawText(bx, ry, w, b.text, b.col, bg, attr)
		if b.indicatorKey != "" && endX > startX {
			scr.RecordIndicator(render.RenderedIndicator{
				Key:        b.indicatorKey,
				Label:      b.indicatorLabel,
				Glyph:      b.glyph,
				ColorToken: b.colorTok,
				Category:   "gutter",
				Meaning:    b.meaning,
				BadgeRect:  render.Rect{X: startX, Y: ry, W: endX - startX, H: 1},
				OwnerRect:  ownerRect,
				OwnerRef:   t.Ref(),
				OwnerLabel: t.Title(),
			})
		}
		bx = endX + 1
	}
}

func inlineDotRows(rec domain.Record, s page.Snapshot) int {
	return dotstrip.RecordRows(rec, s)
}

func drawInlineDots(scr *render.Screen, x, y, w, rows int, rec domain.Record, bg vt.Color, pal render.Palette, s page.Snapshot) {
	dotstrip.DrawRecord(scr, x, y, w, rows, rec, bg, pal, s)
}
