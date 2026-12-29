package panenav

import (
	"fmt"

	"github.com/mattn/go-runewidth"

	"bright/internal/render"
	"bright/internal/vt"
)

// Tab describes one view tab in the Focus stage header (e.g., Live, Overview, Artifacts, Grid).
type Tab struct {
	ID      string
	Label   string
	Dot     bool
	DotTone string
	Count   int
}

// StageHeader configures the 3-row Focus header + tab strip drawn above the stage content.
type StageHeader struct {
	PaneTitle     string
	Project       string
	ProjectColor  vt.Color
	Subtitle      string
	State         State
	Tabs          []Tab
	ActiveTab     string
	TabBarFocused bool
	FocusedTabIdx int
	StageFocused  bool
	Live          bool
	RightHint     string
}

// DrawStageHeader renders the compact Focus header and tab strip and returns the remaining body rect.
func DrawStageHeader(s *render.Screen, area render.Rect, hdr StageHeader, pal render.Palette) render.Rect {
	if area.W < 10 || area.H < 4 {
		return area
	}

	// Row 0: Focus  [pane title]  ◆ project            ● LIVE
	y0 := area.Y
	s.FillRect(render.Rect{X: area.X, Y: y0, W: area.W, H: 1}, ' ', pal.Text, pal.Bg, 0)
	statusText := StateLabel(hdr.State)
	mark, markFG := StateMark(hdr.State, pal)
	pill := " " + mark + " " + statusText + " "
	pillW := runewidth.StringWidth(pill)

	x := area.X + 1
	if hdr.StageFocused && hdr.Live && !hdr.TabBarFocused {
		s.DrawText(area.X, y0, 1, "▌", pal.Focus, pal.Bg, 0)
	}
	title := hdr.PaneTitle
	if title == "" {
		title = "No pane selected"
	}
	maxTitleW := max(8, area.W-pillW-4)
	if hdr.Project != "" {
		projText := "  ◆ " + hdr.Project
		pw := runewidth.StringWidth(projText)
		if maxTitleW > pw+10 {
			maxTitleW -= pw
			tw := min(runewidth.StringWidth(title), maxTitleW)
			s.DrawTruncated(x, y0, maxTitleW, title, pal.Text, pal.Bg, vt.AttrBold)
			x += tw
			s.DrawTruncated(x, y0, pw, projText, hdr.ProjectColor, pal.Bg, 0)
		} else {
			s.DrawTruncated(x, y0, maxTitleW, title, pal.Text, pal.Bg, vt.AttrBold)
		}
	} else {
		s.DrawTruncated(x, y0, maxTitleW, title, pal.Text, pal.Bg, vt.AttrBold)
	}

	pillX := area.X + area.W - pillW - 1
	if pillX > area.X+4 {
		s.DrawText(pillX, y0, pillW, pill, markFG, pal.SurfaceHi, vt.AttrBold)
	}

	// Row 1: Tab strip (● Live   Overview   Artifacts   Grid)
	y1 := area.Y + 1
	barBG := pal.Bg
	if hdr.TabBarFocused && hdr.Live {
		barBG = pal.FocusBg
	}
	s.FillRect(render.Rect{X: area.X, Y: y1, W: area.W, H: 1}, ' ', pal.Text, barBG, 0)
	if hdr.TabBarFocused && hdr.Live {
		s.DrawText(area.X, y1, 1, "▌", pal.Focus, barBG, 0)
	}

	tx := area.X + 1
	for i, tab := range hdr.Tabs {
		label := tab.Label
		if tab.Dot {
			label = "● " + label
		}
		if tab.Count > 0 {
			label += fmt.Sprintf(" (%d)", tab.Count)
		}
		text := " " + label + " "
		tw := runewidth.StringWidth(text)
		if tx+tw > area.X+area.W-1 {
			break
		}
		fg, bg, attr := pal.TextDim, barBG, vt.Attr(0)
		isActive := tab.ID == hdr.ActiveTab
		isFocusedTab := hdr.TabBarFocused && hdr.Live && i == hdr.FocusedTabIdx
		switch {
		case isFocusedTab:
			fg, bg, attr = pal.Bg, pal.Focus, vt.AttrBold
		case isActive:
			fg, bg, attr = pal.Bg, pal.Cyan, vt.AttrBold
		}
		s.DrawText(tx, y1, tw, text, fg, bg, attr)
		if tab.Dot && !isActive && !isFocusedTab {
			dotFG := pal.Emerald
			if tab.DotTone == "orange" {
				dotFG = pal.Orange
			}
			s.DrawText(tx+1, y1, 1, "●", dotFG, bg, 0)
		}
		s.AddHit(render.HitZone{
			Rect:  render.Rect{X: tx, Y: y1, W: tw, H: 1},
			Scope: "page",
			Kind:  "stage_tab",
			ID:    tab.ID,
			Index: i,
		})
		tx += tw + 1
	}

	// Right-aligned hint on tab row when there is room.
	if hdr.RightHint != "" {
		hw := runewidth.StringWidth(hdr.RightHint)
		hx := area.X + area.W - hw - 1
		if hx > tx+2 {
			s.DrawText(hx, y1, hw, hdr.RightHint, pal.Muted, barBG, 0)
		}
	}

	// Row 2: Subtitle / horizontal rule
	y2 := area.Y + 2
	if hdr.Subtitle != "" {
		s.DrawTruncated(area.X+1, y2, area.W-2, hdr.Subtitle, pal.Muted, pal.Bg, 0)
	} else {
		s.DrawHLine(area.X+1, y2, area.W-2, pal.Border, pal.Bg)
	}

	return render.Rect{
		X: area.X,
		Y: area.Y + 3,
		W: area.W,
		H: area.H - 3,
	}
}
