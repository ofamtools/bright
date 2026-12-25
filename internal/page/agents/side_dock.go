package agents

import (
	"fmt"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

const (
	settingSideDock = "ui.agents_side_dock"
	maxSideDockRows = 4
	minSideDockH    = 2 // 1 header row + at least 1 child pane row
)

// sideDockItem is a pure visual projection of one companion child pane in the Side-Pane Dock.
type sideDockItem struct {
	rec     domain.Record
	title   string
	status  string
	glyph   string
	glyphW  int
	dotCol  vt.Color
	spec    domain.IndicatorSpec
	hasSpec bool
	tag     string
	preview string
	starred bool
}

// ToggleSideDock toggles the Side-Pane Dock visibility on the Agents page.
func ToggleSideDock() page.Command { return page.Command{Name: "toggle_side_dock"} }

// SideDock focuses the Side-Pane Dock when companion child panes are visible.
func SideDock() page.Command { return page.Command{Name: "side_dock"} }

// safeChildPanes reads child panes from s without panicking on test stubs that embed a nil Snapshot.
func safeChildPanes(s page.Snapshot, paneID string) (kids []domain.Record) {
	if s == nil || paneID == "" {
		return nil
	}
	defer func() {
		if recover() != nil {
			kids = nil
		}
	}()
	return s.ChildPanes(paneID)
}

// safeRecentLines reads recent terminal lines from s without panicking on partial test stubs.
func safeRecentLines(s page.Snapshot, paneID string, n int) (lines []string) {
	if s == nil || paneID == "" || n <= 0 {
		return nil
	}
	defer func() {
		if recover() != nil {
			lines = nil
		}
	}()
	return s.RecentLines(paneID, n)
}

// safeRecord reads a stored record from s without panicking on partial test stubs.
func safeRecord(s page.Snapshot, ref domain.Ref) (rec domain.Record, ok bool) {
	if s == nil || ref.IsZero() {
		return domain.Record{}, false
	}
	defer func() {
		if recover() != nil {
			rec, ok = domain.Record{}, false
		}
	}()
	return s.Record(ref)
}

func isPendingOrArchivedPane(pane page.Pane, s page.Snapshot) bool {
	if pane.Record.BoolProp("pendingArchive") || pane.Record.BoolProp("archived") {
		return true
	}
	if rec, ok := safeRecord(s, pane.Record.Ref()); ok {
		return rec.BoolProp("pendingArchive") || rec.BoolProp("archived")
	}
	return false
}

func (p *Page) sideDockVisible(s page.Snapshot) bool {
	switch p.sideDockOverride {
	case 1:
		return true
	case -1:
		return false
	default:
		if s == nil {
			return true
		}
		return s.Flag(settingSideDock, true)
	}
}

func (p *Page) sideDockPanes(parentPaneID string, s page.Snapshot) []domain.Record {
	raw := safeChildPanes(s, parentPaneID)
	if len(raw) == 0 {
		return nil
	}
	out := make([]domain.Record, 0, len(raw))
	for _, rec := range raw {
		if rec.ID == "" || rec.ID == parentPaneID || rec.BoolProp("archived") || rec.BoolProp("pendingArchive") {
			continue
		}
		out = append(out, rec)
	}
	return out
}

func (p *Page) activeSideDockPanes(s page.Snapshot) []domain.Record {
	panes := p.workspacePanes(s)
	layout := p.effectiveLayout(s)
	if len(panes) == 0 || p.onEmptySlot(len(panes), layout) {
		return nil
	}
	active := panes[clamp(p.pane, len(panes))]
	return p.sideDockPanes(active.Record.ID, s)
}

func sideDockHeight(kidCount, bodyH int) int {
	if kidCount <= 0 || bodyH < minPaneBoxHeight+minSideDockH {
		return 0
	}
	avail := bodyH - minPaneBoxHeight
	rows := min(kidCount, maxSideDockRows, avail-1)
	if rows <= 0 {
		return 0
	}
	return 1 + rows
}

func companionPaneTag(rec domain.Record) string {
	harness := strings.TrimSpace(rec.StringProp("harness"))
	cmd := strings.TrimSpace(rec.StringProp("command"))
	if strings.HasPrefix(cmd, "sh -c ") {
		cmd = strings.TrimSpace(strings.TrimPrefix(cmd, "sh -c "))
	}
	if cmd != "" {
		fields := strings.Fields(cmd)
		if len(fields) > 0 {
			cmd = fields[0]
			if slash := strings.LastIndex(cmd, "/"); slash >= 0 && slash < len(cmd)-1 {
				cmd = cmd[slash+1:]
			}
		}
	}
	switch {
	case harness != "" && cmd != "" && !strings.EqualFold(harness, cmd):
		return harness + "·" + cmd
	case cmd != "":
		return cmd
	case harness != "":
		return harness
	default:
		return "pane"
	}
}

func buildSideDockItems(kids []domain.Record, s page.Snapshot, pal render.Palette) []sideDockItem {
	items := make([]sideDockItem, len(kids))
	for i, kid := range kids {
		status := strings.TrimSpace(kid.StringProp("runStatus"))
		spec, hasSpec := domain.LookupStatusIndicator(status)
		glyph := "○"
		dotCol := pal.Muted
		if hasSpec {
			glyph = spec.Glyph
			dotCol = render.ResolveIndicatorColor(spec.ColorToken, pal)
		} else if status != "" {
			glyph = "●"
			dotCol = pal.SemanticColor(status)
		}
		if dotCol == pal.Focus || dotCol == pal.FocusBg {
			dotCol = pal.Cyan
		}
		name := strings.TrimSpace(kid.StringProp("title"))
		if name == "" {
			name = kid.ID
		}
		preview := ""
		if lines := safeRecentLines(s, kid.ID, 1); len(lines) > 0 {
			preview = strings.TrimSpace(lines[len(lines)-1])
		}
		items[i] = sideDockItem{
			rec:     kid,
			title:   domain.WaitingMark(kid) + name,
			status:  status,
			glyph:   glyph,
			glyphW:  max(1, runewidth.StringWidth(glyph)),
			dotCol:  dotCol,
			spec:    spec,
			hasSpec: hasSpec,
			tag:     companionPaneTag(kid),
			preview: preview,
			starred: s != nil && s.Starred(kid),
		}
	}
	return items
}

func (p *Page) drawSideDock(c page.Canvas, r render.Rect, kids []domain.Record, s page.Snapshot) {
	if r.W < 12 || r.H < minSideDockH || len(kids) == 0 {
		return
	}
	pal := c.Palette
	c.Screen.AddHit(render.HitZone{
		Rect:  r,
		Scope: "page",
		Kind:  "region",
		ID:    "side_dock",
	})
	c.Screen.FillRect(r, ' ', pal.Text, pal.Surface, 0)

	dockFocused := p.sideDockFocus && c.Live && !p.sidebar
	selectedIdx := clamp(p.sideDockIdx, len(kids))
	rows := min(len(kids), r.H-1)
	winStart := max(0, selectedIdx-rows/2)
	if winStart+rows > len(kids) {
		winStart = max(0, len(kids)-rows)
	}
	winEnd := min(len(kids), winStart+rows)

	// Header row
	hy := r.Y
	hx := r.X + 1
	maxX := r.X + r.W - 1
	if dockFocused {
		c.Screen.SetCell(r.X, hy, vt.Cell{Rune: '▌', FG: pal.Focus, BG: pal.Surface, Width: 1})
		hx = c.Screen.DrawBadge(r.X+2, hy, maxX, fmt.Sprintf("SIDE PANES (%d) · FOCUSED", len(kids)), pal.Bg, pal.Focus, true) + 2
	} else {
		hx = c.Screen.DrawText(r.X+2, hy, maxX-(r.X+2), fmt.Sprintf("SIDE PANES (%d)", len(kids)), pal.Cyan, pal.Surface, vt.AttrBold) + 2
	}

	overflow := ""
	if winStart > 0 {
		overflow += "↑"
	}
	if winEnd < len(kids) {
		overflow += "↓"
	}
	rightLimit := maxX
	if overflow != "" {
		ow := runewidth.StringWidth(overflow)
		if rightLimit-ow > hx+4 {
			c.Screen.DrawText(rightLimit-ow, hy, ow, overflow, pal.Cyan, pal.Surface, vt.AttrBold)
			rightLimit -= ow + 2
		}
	}
	if rightLimit > hx+6 {
		hint := "ctrl+w j focus · D hide"
		if dockFocused {
			hint = "j/k select · enter attach · ctrl+w k panes · D hide"
		}
		c.Screen.DrawTruncated(hx, hy, rightLimit-hx, hint, pal.Muted, pal.Surface, 0)
	}

	// Child pane rows
	items := buildSideDockItems(kids, s, pal)
	for rowIdx := 0; rowIdx < winEnd-winStart; rowIdx++ {
		i := winStart + rowIdx
		y := r.Y + 1 + rowIdx
		it := items[i]
		isSelected := i == selectedIdx
		rowFocused := dockFocused && isSelected

		bg := pal.Surface
		switch {
		case rowFocused:
			bg = pal.FocusBg
		case it.starred:
			bg = pal.SurfaceHi
		}
		c.Screen.FillRect(render.Rect{X: r.X, Y: y, W: r.W, H: 1}, ' ', pal.Text, bg, 0)
		if rowFocused {
			c.Screen.SetCell(r.X, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		}

		x := c.Screen.DrawStarGutter(r.X+2, y, it.starred, bg, pal)
		dotX := x
		if x < maxX {
			x = c.Screen.DrawText(x, y, maxX-x, it.glyph, it.dotCol, bg, vt.AttrBold)
			if x < maxX {
				x = c.Screen.DrawText(x, y, 1, " ", pal.Text, bg, 0)
			}
		}
		if it.hasSpec && dotX < maxX {
			c.Screen.RecordIndicator(render.RenderedIndicator{
				Key:        it.spec.Key,
				Label:      it.spec.Label,
				Glyph:      it.glyph,
				ColorToken: it.spec.ColorToken,
				Category:   it.spec.Category,
				Meaning:    it.spec.Meaning,
				BadgeRect:  render.Rect{X: dotX, Y: y, W: it.glyphW, H: 1},
				OwnerRect:  render.Rect{X: r.X, Y: y, W: r.W, H: 1},
				OwnerRef:   it.rec.Ref(),
				OwnerLabel: it.title,
			})
		}

		titleFG, titleAttr := render.StarredText(it.starred, pal.Text, 0, pal)
		if rowFocused {
			titleFG, titleAttr = pal.Focus, vt.AttrBold
		} else if isSelected {
			titleFG, titleAttr = pal.Text, vt.AttrBold
		}

		titleMax := min(24, maxX-x)
		if titleMax > 0 {
			x = c.Screen.DrawTruncated(x, y, titleMax, it.title, titleFG, bg, titleAttr)
		}

		if it.tag != "" && x+4 < maxX {
			tagText := "  [" + it.tag + "]"
			tagFG := pal.Cyan
			if rowFocused {
				tagFG = pal.TextDim
			}
			x = c.Screen.DrawTruncated(x, y, min(18, maxX-x), tagText, tagFG, bg, 0)
		}

		if it.preview != "" && x+6 < maxX {
			x = c.Screen.DrawText(x, y, min(3, maxX-x), " │ ", pal.Border, bg, 0)
			if x < maxX {
				c.Screen.DrawTruncated(x, y, maxX-x, it.preview, pal.Muted, bg, 0)
			}
		}

		c.Screen.AddHit(render.HitZone{
			Rect:  render.Rect{X: r.X, Y: y, W: r.W, H: 1},
			Scope: "page",
			Kind:  "side_dock_pane",
			ID:    it.rec.ID,
			Index: i,
		})
	}
}
