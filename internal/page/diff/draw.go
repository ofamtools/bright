package diff

import (
	"fmt"

	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

const (
	linesPerItem = 4 // of a field: its name, the old value, the new one and a space
	chrome       = 7 // lines above and below the fields
)

// Draw shows each field's old and new value.
func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	screen, r, pal := c.Screen, c.Area, c.Palette
	if r.W < 24 || r.H < 10 {
		return
	}
	cs := p.change

	padX := r.X + 4
	contentW := r.W - 8
	if contentW > 104 {
		padX = r.X + (r.W-104)/2
		contentW = 104
	}
	y := r.Y + 1

	recTitle := title(cs, s)
	crumb := fmt.Sprintf("← esc / backspace back  ·  show › %s › change set #%d", recTitle, cs.Seq)
	screen.DrawTruncated(padX, y, contentW, crumb, pal.Muted, pal.Bg, vt.AttrItalic)
	y++

	// Header: DIFF · Change Set #<seq> · <ref> (<record title>) · <timestamp> · <N> field change(s) [+ UNDONE]
	tsStr := render.Clock(cs.Timestamp)
	head := fmt.Sprintf("DIFF · Change Set #%d · %s (%s) · %s · %d field change(s)",
		cs.Seq, cs.Ref.String(), recTitle, tsStr, len(cs.Changes))
	hx := screen.DrawTruncated(padX, y, max(12, contentW-12), head, pal.Text, pal.Bg, vt.AttrBold) + 1
	if cs.Undone {
		screen.DrawBadge(hx, y, padX+contentW, "UNDONE", pal.Bg, pal.Muted, true)
	}
	y++

	// Action hints in header
	hints := "u/enter undo field · e edit old value & apply · E edit all old values · U undo change set · esc back"
	screen.DrawTruncated(padX, y, contentW, hints, pal.Cyan, pal.Bg, 0)
	y++
	screen.DrawHLine(padX, y, contentW, pal.Border, pal.Bg)
	y++

	footerY := r.Y + r.H - 2
	if len(cs.Changes) == 0 {
		screen.DrawText(padX, y, contentW, "No property changes recorded in this change set.", pal.Muted, pal.Bg, vt.AttrItalic)
	} else {
		curIdx := p.fields.At(len(cs.Changes))

		availLines := max(linesPerItem, footerY-y)
		visItems := max(1, availLines/linesPerItem)
		start := 0
		if curIdx >= visItems {
			start = curIdx - visItems + 1
		}
		rendered := 0
		for i := start; i < len(cs.Changes); i++ {
			if y+3 > footerY {
				break
			}
			fc := cs.Changes[i]
			selected := c.Live && i == curIdx
			rowBG := pal.Bg
			if selected {
				rowBG = pal.FocusBg
			}

			// Line 1: Field name (bold) + change badge
			screen.FillRect(render.Rect{X: padX - 1, Y: y, W: contentW + 2, H: 3}, ' ', pal.Text, rowBG, 0)
			if selected {
				for dy := 0; dy < 3; dy++ {
					screen.SetCell(padX-1, y+dy, vt.Cell{Rune: '▌', FG: pal.Focus, BG: rowBG, Width: 1})
				}
			}
			fx := screen.DrawTruncated(padX+1, y, max(12, contentW-16), fc.Field, pal.Text, rowBG, vt.AttrBold) + 2
			badgeText, badgeCol := "CHANGED", pal.Amber
			if fc.Added {
				badgeText, badgeCol = "ADDED", pal.Emerald
			} else if fc.Removed {
				badgeText, badgeCol = "REMOVED", pal.Rose
			}
			screen.DrawBadge(fx, y, padX+contentW, badgeText, pal.Bg, badgeCol, true)
			y++

			// Line 2: - old: <Before> in pal.Rose
			oldLine := "- old: " + shown(fc.Before)
			screen.DrawTruncated(padX+2, y, contentW-3, oldLine, pal.Rose, rowBG, 0)
			y++

			// Line 3: + new: <After> in pal.Emerald
			newLine := "+ new: " + shown(fc.After)
			screen.DrawTruncated(padX+2, y, contentW-3, newLine, pal.Emerald, rowBG, 0)
			y++

			// Spacer line
			if y < footerY {
				y++
			}
			rendered++
		}
		screen.DrawScrollBadge(padX+contentW, r.Y+1, start, rendered, len(cs.Changes), pal, pal.Bg)
	}

	// Footer with clear action hints
	if footerY > r.Y+3 {
		screen.DrawHLine(padX, footerY, contentW, pal.Border, pal.Bg)
		foot := "j/k select field · u/enter undo this field · e edit old & apply · E edit all old · U undo set · esc/backspace back"
		screen.DrawTruncated(padX, footerY+1, contentW, foot, pal.Muted, pal.Bg, 0)
	}
}
