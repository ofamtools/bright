package relgraph

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/mattn/go-runewidth"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

const maxGraphBodyRows = 4

// Height returns the exact vertical rows consumed by the relationship graph card at width w.
func (p *Panel) Height(w int) int {
	if !p.Has() {
		return 0
	}
	rows, _ := p.layoutRows(p.visibleNodes(), max(24, w))
	bodyH := max(1, min(maxGraphBodyRows, len(rows)))
	return 4 + bodyH + 1 // top border + header + body + footer + bottom border + 1 gap
}

// Draw paints the traversable relationship pill/dot graph card inside area and returns rows used.
func (p *Panel) Draw(scr *render.Screen, area render.Rect, pal render.Palette, live bool) int {
	if !p.Has() || area.W < 16 || area.H < 4 {
		return 0
	}
	p.lastWidth = area.W
	vis := p.visibleNodes()
	starts, lens := p.layoutRows(vis, area.W)
	bodyH := max(1, min(maxGraphBodyRows, len(starts)))
	cardH := min(area.H, 4+bodyH)
	borderFG := pal.Border
	if p.Active() && live {
		borderFG = pal.Focus
	}
	cardRect := render.Rect{X: area.X, Y: area.Y, W: area.W, H: cardH}
	scr.DrawCardBoxHitClipped(cardRect, area, borderFG, pal.Surface, "page", "rel_card", "graph", 0)

	innerX, innerW := area.X+2, area.W-4
	if innerW < 8 {
		return min(area.H, cardH+1)
	}
	innerRight := innerX + innerW

	// Header row: title + inline mode/scope chips.
	headY := area.Y + 1
	title := fmt.Sprintf("◈ Relationships (%d direct", p.directCount)
	if p.indirectCount > 0 {
		title += fmt.Sprintf(" · %d 2-hop", p.indirectCount)
	}
	title += ")"
	tx := scr.DrawTruncated(innerX, headY, innerW, title, pal.Cyan, pal.Surface, vt.AttrBold) + 2

	modeLabel := "▤ Pills"
	if p.Mode() == ModeDots {
		modeLabel = "● Dots"
	}
	if tx+runewidth.StringWidth(modeLabel)+4 < innerRight {
		tx = scr.DrawFilterChipHitZone(tx, headY, innerRight, modeLabel, true, pal, "page", "rel_mode", p.Mode(), 0) + 1
	}
	if p.indirectCount > 0 {
		for _, sc := range []struct{ id, lbl string }{{ScopeAll, "All"}, {ScopeDirect, "Direct"}, {ScopeTwoHop, "2-Hop"}} {
			if tx+runewidth.StringWidth(sc.lbl)+4 > innerRight {
				break
			}
			tx = scr.DrawFilterChipHitZone(tx, headY, innerRight, sc.lbl, p.Scope() == sc.id, pal, "page", "rel_scope", sc.id, 0) + 1
		}
	}

	// Body rows: wrapped pills or compact dots.
	bodyY, maxRows := area.Y+2, cardH-3
	if len(vis) == 0 {
		scr.DrawTruncated(innerX, bodyY, innerW, "No related records in this filter.", pal.Muted, pal.Surface, vt.AttrItalic)
	} else {
		focusRow := 0
		if p.Active() {
			for r, st := range starts {
				if p.nodeIdx >= st && p.nodeIdx < st+lens[r] {
					focusRow = r
					break
				}
			}
		}
		firstRow := 0
		if focusRow >= maxRows {
			firstRow = focusRow - maxRows + 1
		}
		for r := firstRow; r < len(starts) && r-firstRow < maxRows; r++ {
			ry, cx := bodyY+(r-firstRow), innerX
			for idx := starts[r]; idx < starts[r]+lens[r]; idx++ {
				node := vis[idx]
				focused := p.Active() && live && idx == p.nodeIdx
				fg, bg, bold := pal.SemanticColor(node.Color()), pal.SurfaceHi, false
				if focused {
					fg, bg, bold = pal.Bg, pal.Focus, true
				}
				cx = scr.DrawBadgeHitZone(cx, ry, innerRight, p.nodeBadgeLabel(node, innerW), fg, bg, bold, "page", "rel_node", node.Record().Ref().String(), idx) + 1
				if cx >= innerRight {
					break
				}
			}
		}
	}

	// Footer row: live inline preview of focused neighbor.
	footY := area.Y + cardH - 2
	if footY > headY && len(vis) > 0 {
		idx := 0
		if p.Active() && p.nodeIdx >= 0 && p.nodeIdx < len(vis) {
			idx = p.nodeIdx
		}
		node := vis[idx]
		parts := []string{"↳ " + node.PillText()}
		if node.Edge() != "" {
			dir := "→"
			if node.Direction() == "in" {
				dir = "←"
			}
			parts = append(parts, dir+" "+node.Edge())
		}
		if st := cmp.Or(strings.TrimSpace(node.Record().StringProp("status")), strings.TrimSpace(node.Record().StringProp("runStatus"))); st != "" {
			parts = append(parts, st)
		}
		if node.Hop() == 2 && node.ViaLabel() != "" {
			parts = append(parts, "via "+node.ViaLabel())
		}
		fg := pal.TextDim
		if p.Active() && live {
			fg = pal.Text
		}
		scr.DrawTruncated(innerX, footY, innerW, strings.Join(parts, " · "), fg, pal.Surface, 0)
	}
	return min(area.H, cardH+1)
}

func (p *Panel) nodeBadgeLabel(n Node, innerW int) string {
	if p.Mode() == ModeDots {
		return strings.TrimSpace(n.Icon())
	}
	maxPill := min(34, max(16, (innerW-2)/2))
	return render.Truncate(n.PillText(), maxPill)
}

func (p *Panel) layoutRows(vis []Node, cardW int) (starts, lens []int) {
	innerW := max(12, cardW-4)
	if len(vis) == 0 {
		return nil, nil
	}
	rowStart, curW := 0, 0
	for i, n := range vis {
		badgeW := runewidth.StringWidth(p.nodeBadgeLabel(n, innerW)) + 2
		gap := 0
		if i > rowStart {
			gap = 1
		}
		if i > rowStart && curW+gap+badgeW > innerW {
			starts, lens = append(starts, rowStart), append(lens, i-rowStart)
			rowStart, curW = i, badgeW
			continue
		}
		curW += gap + badgeW
	}
	return append(starts, rowStart), append(lens, len(vis)-rowStart)
}
