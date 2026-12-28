package agents

import (
	"fmt"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/declarative"
	"bright/internal/render"
	"bright/internal/tui/value"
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
	tone    string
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
		glyph, tone, dotCol := "○", "muted", pal.Muted
		if hasSpec {
			glyph, tone, dotCol = spec.Glyph, spec.ColorToken, render.ResolveIndicatorColor(spec.ColorToken, pal)
		} else if status != "" {
			glyph, tone, dotCol = "●", statusTone(status), pal.SemanticColor(status)
		}
		if dotCol == pal.Focus || dotCol == pal.FocusBg {
			dotCol, tone = pal.Cyan, "cyan"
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
			tone:    tone,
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

func (p *Page) drawSideDockRect(c page.Canvas, r render.Rect, kids []domain.Record, s page.Snapshot) {
	if r.W < 12 || r.H < minSideDockH || len(kids) == 0 {
		return
	}
	dockFocused := p.sideDockFocus && c.Live && !p.sidebar
	selectedIdx := clamp(p.sideDockIdx, len(kids))
	rows := min(len(kids), r.H-1)
	winStart := max(0, selectedIdx-rows/2)
	if winStart+rows > len(kids) {
		winStart = max(0, len(kids)-rows)
	}
	winEnd := min(len(kids), winStart+rows)
	items := buildSideDockItems(kids, s, c.Palette)
	p.sideDockRows = make([]sideDockRow, 0, winEnd-winStart)
	for i := winStart; i < winEnd; i++ {
		p.sideDockRows = append(p.sideDockRows, sideDockRow{
			item: items[i], idx: i, selected: i == selectedIdx,
			focused: dockFocused && i == selectedIdx, dockFocused: dockFocused,
		})
	}
	p.sideDockCount, p.sideDockFocused, p.sideDockOverflow = len(kids), dockFocused, ""
	if winStart > 0 {
		p.sideDockOverflow += "↑"
	}
	if winEnd < len(kids) {
		p.sideDockOverflow += "↓"
	}
	sub := c
	sub.Area = r
	p.sideDockHost.Draw(sub, s)
}

func (p *Page) readSideDock(_ page.Snapshot) declarative.Reading {
	lines := make([]declarative.Line, len(p.sideDockRows))
	for i, row := range p.sideDockRows {
		r := row
		lines[i] = declarative.Line{
			Key: r.item.rec.ID,
			Values: func() []value.Field {
				tag := ""
				if r.item.tag != "" {
					tag = "  [" + r.item.tag + "]"
				}
				return []value.Field{
					flagField("rowFocused", r.focused), flagField("isSelected", r.selected),
					flagField("starred", r.item.starred), tonedField("glyph", r.item.glyph, r.item.tone),
					textField("title", r.item.title), flagField("hasTag", r.item.tag != ""), textField("tag", tag),
					flagField("hasPreview", r.item.preview != ""), textField("preview", r.item.preview),
				}
			},
		}
	}
	hint := "ctrl+w j focus · D hide"
	if p.sideDockFocused {
		hint = "j/k select · enter attach · ctrl+w k panes · D hide"
	}
	return declarative.Reading{
		Lines: lines,
		Values: func() []value.Field {
			return []value.Field{
				flagField("dockFocused", p.sideDockFocused),
				textField("headFocused", fmt.Sprintf(" SIDE PANES (%d) · FOCUSED ", p.sideDockCount)),
				textField("headPlain", fmt.Sprintf("SIDE PANES (%d)", p.sideDockCount)),
				textField("hint", hint),
				flagField("hasOverflow", p.sideDockOverflow != ""), textField("overflow", p.sideDockOverflow),
			}
		},
	}
}

func (p *Page) paintSideDockHit(at declarative.Place) {
	if at.Line < 0 || at.Line >= len(p.sideDockRows) {
		return
	}
	r := p.sideDockRows[at.Line]
	addHit(at.Canvas, at.Rect, "side_dock_pane", r.item.rec.ID, r.idx)
	if r.item.hasSpec {
		at.Canvas.Screen.RecordIndicator(render.RenderedIndicator{
			Key: r.item.spec.Key, Label: r.item.spec.Label, Glyph: r.item.glyph,
			ColorToken: r.item.spec.ColorToken, Category: r.item.spec.Category, Meaning: r.item.spec.Meaning,
			BadgeRect: render.Rect{X: at.Rect.X + 4, Y: at.Rect.Y, W: r.item.glyphW, H: 1},
			OwnerRect: at.Rect, OwnerRef: r.item.rec.Ref(), OwnerLabel: r.item.title,
		})
	}
}
