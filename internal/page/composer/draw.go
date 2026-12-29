package composer

import (
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-edit/textedit"
	"ofam.dev/o-term/vt"
)

// ExpandMode controls when the composer expands beyond 1 compact line.
const (
	ExpandInsert = "insert" // stay 1 line in normal mode; expand only while Typing (insert mode) (default)
	ExpandFocus  = "focus"  // stay 1 line when unfocused; expand when focused (normal or insert)
	ExpandAlways = "always" // expand whenever content spans multiple lines (still 1 line if single-line/empty)
)

// Info supplies the display labels and mode flags for drawing the composer box.
type Info struct {
	Typing       bool
	Focused      bool          // normal-mode focus (used by ExpandFocus)
	Compact      bool          // keep to 1 line of text while a reply box is open
	ExpandMode   string        // "insert" (default), "focus", or "always"
	Snapshot     page.Snapshot // optional; reads ui.multiline_compact_fields (default true)
	TaskLabel    string
	TargetLabel  string
	ProfileLabel string
	ProjectLabel string
	CwdLabel     string
}

func compactFieldsEnabled(snap page.Snapshot) bool {
	if snap == nil {
		return true
	}
	return snap.Flag("ui.multiline_compact_fields", true)
}

func visualLinesEnabled(snap page.Snapshot) bool {
	if snap == nil {
		return true
	}
	return snap.Flag("ui.readline_visual_lines", true)
}

func shouldExpand(info Info) bool {
	if info.Compact {
		return false
	}
	if !compactFieldsEnabled(info.Snapshot) {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(info.ExpandMode)) {
	case ExpandAlways:
		return true
	case ExpandFocus:
		return info.Focused || info.Typing
	default:
		return info.Typing
	}
}

// Height is the box height in terminal rows for contentW columns.
func (b *Box) Height(contentW int, compact bool) int {
	_, _, _, vis := b.layout(contentW, compact)
	return vis + 4
}

// HeightFor is the box height in terminal rows for contentW columns under info's expansion rules.
func (b *Box) HeightFor(contentW int, info Info) int {
	_, _, _, vis, _ := b.layoutFor(contentW, info)
	return vis + 4
}

func (b *Box) layout(contentW int, compact bool) (wrapped []RichLine, curRow, curCol, visLines int) {
	textW := max(contentW-4, 16)
	b.buf.SetWrapWidth(textW)
	b.buf.SetWrapMode(textedit.WrapInput)
	b.buf.SetVisualLines(true)
	wrapped, curRow, curCol = WrapRichInput(b.buf.String(), b.buf.Cursor(), textW, PillsFor(nil))
	visLines = min(6, max(1, len(wrapped)))
	if compact {
		visLines = 1
	}
	return wrapped, curRow, curCol, visLines
}

func (b *Box) layoutFor(contentW int, info Info) (wrapped []RichLine, curRow, curCol, visLines int, expanded bool) {
	textW := max(contentW-4, 16)
	b.buf.SetWrapWidth(textW)
	b.buf.SetWrapMode(textedit.WrapInput)
	b.buf.SetVisualLines(visualLinesEnabled(info.Snapshot))
	wrapped, curRow, curCol = WrapRichInput(b.buf.String(), b.buf.Cursor(), textW, PillsFor(info.Snapshot))
	expanded = shouldExpand(info)
	if !expanded {
		return wrapped, curRow, curCol, 1, false
	}
	visLines = min(6, max(1, len(wrapped)))
	return wrapped, curRow, curCol, visLines, true
}

func compactPreview(text string) (first string, extra int) {
	norm := strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	if len(lines) <= 1 {
		return norm, 0
	}
	return lines[0], len(lines) - 1
}

func drawCompactPreview(sc *render.Screen, x, y, w int, first string, extra int, fg, badgeFG, bg vt.Color, attrs vt.Attr) {
	if w <= 0 {
		return
	}
	if extra <= 0 {
		sc.DrawTruncated(x, y, w, first, fg, bg, attrs)
		return
	}
	badge := fmt.Sprintf(" (+%dL)", extra)
	badgeRunes := len([]rune(badge))
	if w <= badgeRunes {
		sc.DrawTruncated(x, y, w, strings.TrimSpace(badge), badgeFG, bg, 0)
		return
	}
	firstMax := w - badgeRunes - 1
	head := "…"
	if firstMax > 0 && first != "" {
		runes := []rune(first)
		if len(runes) > firstMax {
			head = string(runes[:firstMax]) + "…"
		} else {
			head = first + "…"
		}
	}
	nx := sc.DrawText(x, y, w-badgeRunes, head, fg, bg, attrs)
	sc.DrawText(nx, y, max(0, x+w-nx), badge, badgeFG, bg, 0)
}

// Draw paints the composer at the top of c.Area and returns the rows it used.
func (b *Box) Draw(c page.Canvas, info Info) int {
	r, pal := c.Area, c.Palette
	compText := b.buf.String()
	textW := max(r.W-4, 16)
	wrapped, curRow, curCol, visLines, expanded := b.layoutFor(r.W, info)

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
	hintText := "enter send · shift+enter newline · ctrl+p history · ctrl+_ undo"
	if compText != "" {
		hintText = fmt.Sprintf("%d chars · draft auto-saved · %s", len([]rune(compText)), hintText)
	}
	c.Screen.DrawTruncated(hx, r.Y+1, r.X+r.W-2-hx, hintText, pal.Muted, pal.Surface, 0)

	pills := PillsFor(info.Snapshot)
	scrollRow := 0
	if curRow >= visLines {
		scrollRow = curRow - visLines + 1
	}
	if compText == "" {
		c.Screen.DrawTruncated(r.X+2, r.Y+2, textW, "compose prompt (auto-includes task & subtasks) — i insert · enter sends", pal.Muted, pal.Surface, vt.AttrItalic)
		if info.Typing {
			c.Screen.SetCursor(r.X+2, r.Y+2, true)
		}
	} else if !expanded {
		DrawCompactRichLine(c.Screen, r.X+2, r.Y+2, textW, compText, pal.Text, pal.Muted, pal.Surface, 0, pal, pills)
		if info.Typing {
			c.Screen.SetCursor(r.X+2+min(curCol, textW-1), r.Y+2, true)
		}
	} else {
		for row := 0; row < visLines; row++ {
			idx := scrollRow + row
			if idx >= len(wrapped) {
				break
			}
			if !info.Typing && row == visLines-1 && len(wrapped) > scrollRow+visLines {
				DrawCompactRichOverflow(c.Screen, r.X+2, r.Y+2+row, textW, wrapped[idx], len(wrapped)-(scrollRow+visLines), pal.Text, pal.Muted, pal.Surface, 0, pal)
				continue
			}
			DrawRichLine(c.Screen, r.X+2, r.Y+2+row, textW, wrapped[idx], pal.Text, pal.Surface, 0, pal)
		}
		if info.Typing {
			screenRow := r.Y + 2 + (curRow - scrollRow)
			screenCol := r.X + 2 + min(curCol, textW-1)
			c.Screen.SetCursor(screenCol, screenRow, true)
		}
	}

	pillsY := r.Y + 2 + visLines
	taskPill := truncatePill(info.TaskLabel, "none", 16)
	tgt, tgtBG := "New pane", pal.Cyan
	if b.target != "" {
		tgt = "↩ " + truncatePill(info.TargetLabel, b.target, 14)
		tgtBG = pal.Emerald
	}
	profPill := truncatePill(info.ProfileLabel, "default", 16)
	projPill := truncatePill(info.ProjectLabel, "auto", 16)
	cwdPill := truncatePill(info.CwdLabel, "auto", 18)

	type pillItem struct {
		label string
		value string
		color vt.Color
	}
	items := []pillItem{
		{label: "K Task ", value: taskPill, color: pal.Amber},
		{label: "t p Target ", value: tgt, color: tgtBG},
		{label: "m Profile ", value: profPill, color: pal.Violet},
		{label: "t @ Project ", value: projPill, color: pal.Blue},
		{label: "t w Dir ", value: cwdPill, color: pal.Teal},
	}
	px, maxX := r.X+2, r.X+r.W-2
	for _, it := range items {
		if px >= maxX-2 {
			break
		}
		px = c.Screen.DrawText(px, pillsY, max(0, maxX-px), it.label, it.color, pal.Surface, vt.AttrBold)
		if px >= maxX {
			break
		}
		px = c.Screen.DrawBadge(px, pillsY, maxX, it.value, pal.Bg, it.color, true) + 1
	}
	return compH
}

func truncatePill(s, fallback string, limit int) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return fallback
	}
	return render.Truncate(s, limit)
}
