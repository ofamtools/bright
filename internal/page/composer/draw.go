package composer

import (
	"fmt"

	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
)

// Info supplies the display labels and mode flags for drawing the composer box.
type Info struct {
	Typing       bool
	Compact      bool // keep to 1 line of text while a reply box is open
	TaskLabel    string
	TargetLabel  string
	ProfileLabel string
}

// Height is the box height in terminal rows for contentW columns.
func (b *Box) Height(contentW int, compact bool) int {
	_, _, _, vis := b.layout(contentW, compact)
	return vis + 4
}

func (b *Box) layout(contentW int, compact bool) (wrapped []string, curRow, curCol, visLines int) {
	textW := max(contentW-4, 16)
	wrapped, curRow, curCol = render.WrapInput(b.buf.String(), b.buf.Cursor(), textW)
	visLines = min(6, max(1, len(wrapped)))
	if compact {
		visLines = 1
	}
	return wrapped, curRow, curCol, visLines
}

// Draw paints the composer at the top of c.Area and returns the rows it used.
func (b *Box) Draw(c page.Canvas, info Info) int {
	r, pal := c.Area, c.Palette
	compText := b.buf.String()
	textW := max(r.W-4, 16)
	wrapped, curRow, curCol, visLines := b.layout(r.W, info.Compact)

	compH := visLines + 4 // border top + header row + visLines + pills row + border bottom
	compRect := render.Rect{X: r.X, Y: r.Y, W: r.W, H: compH}
	borderCol := pal.Border
	modeBadgeBG := pal.SurfaceHi
	modeBadgeFG := pal.Cyan
	modeLabel := "NORMAL"
	if info.Typing {
		borderCol = pal.Focus
		modeBadgeBG = pal.Focus
		modeBadgeFG = pal.Bg
		modeLabel = "INSERT · FOCUSED"
	}
	c.Screen.DrawBox(compRect, borderCol, pal.Surface, true)
	hx := c.Screen.DrawBadge(r.X+2, r.Y+1, r.X+r.W-2, modeLabel, modeBadgeFG, modeBadgeBG, true) + 1
	hintText := "enter send · alt+enter newline · ctrl+p history · ctrl+_ undo"
	if compText != "" {
		hintText = fmt.Sprintf("%d chars · draft auto-saved · %s", len([]rune(compText)), hintText)
	}
	c.Screen.DrawTruncated(hx, r.Y+1, r.X+r.W-2-hx, hintText, pal.Muted, pal.Surface, 0)

	scrollRow := 0
	if curRow >= visLines {
		scrollRow = curRow - visLines + 1
	}
	if compText == "" {
		c.Screen.DrawTruncated(r.X+2, r.Y+2, textW, "compose prompt (auto-includes task & subtasks) — i insert · enter sends", pal.Muted, pal.Surface, vt.AttrItalic)
		if info.Typing {
			c.Screen.SetCursor(r.X+2, r.Y+2, true)
		}
	} else {
		for row := 0; row < visLines; row++ {
			idx := scrollRow + row
			if idx >= len(wrapped) {
				break
			}
			c.Screen.DrawTruncated(r.X+2, r.Y+2+row, textW, wrapped[idx], pal.Text, pal.Surface, 0)
		}
		if info.Typing {
			screenRow := r.Y + 2 + (curRow - scrollRow)
			screenCol := r.X + 2 + min(curCol, textW-1)
			c.Screen.SetCursor(screenCol, screenRow, true)
		}
	}

	pillsY := r.Y + 2 + visLines
	taskPill := info.TaskLabel
	if taskPill == "" {
		taskPill = "none"
	}
	if len(taskPill) > 22 {
		taskPill = taskPill[:21] + "…"
	}
	tgt := "New pane"
	tgtBG := pal.Cyan
	if b.target != "" {
		tgt = info.TargetLabel
		if len(tgt) > 16 {
			tgt = tgt[:15] + "…"
		}
		tgt = "↩ " + tgt
		tgtBG = pal.Emerald
	}
	px := r.X + 2
	px = c.Screen.DrawText(px, pillsY, 8, "p Task ", pal.Amber, pal.Surface, vt.AttrBold)
	px = c.Screen.DrawBadge(px, pillsY, r.X+r.W-2, taskPill, pal.Bg, pal.Amber, true) + 1
	px = c.Screen.DrawText(px, pillsY, 10, "t Target ", pal.Cyan, pal.Surface, vt.AttrBold)
	px = c.Screen.DrawBadge(px, pillsY, r.X+r.W-2, tgt, pal.Bg, tgtBG, true) + 1
	px = c.Screen.DrawText(px, pillsY, 11, "m Profile ", pal.Violet, pal.Surface, vt.AttrBold)
	c.Screen.DrawBadge(px, pillsY, r.X+r.W-2, info.ProfileLabel, pal.Bg, pal.Violet, true)
	return compH
}
