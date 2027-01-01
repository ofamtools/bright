package agents

import (
	"cmp"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/value"

	"github.com/mattn/go-runewidth"
)

const (
	settingSideDock   = "ui.agents_side_dock"
	settingDockScope  = "ui.agents_dock_scope"
	dockScopeAll      = "all_active"
	dockScopeChildren = "side_panes"
	maxSideDockRows   = 4
	minSideDockH      = 2 // 1 header row + at least 1 dock pane row
)

// sideDockItem is a pure visual projection of one pane row in the Agents dock.
type sideDockItem struct {
	rec                domain.Record
	title, glyph, tone string
	tag, preview       string
	glyphW             int
	spec               domain.IndicatorSpec
	hasSpec, starred   bool
}

// ToggleSideDock toggles the Agents dock visibility.
func ToggleSideDock() page.Command { return page.Command{Name: "toggle_side_dock"} }

// ToggleSideDockScope switches the Agents dock between all active panes and side panes.
func ToggleSideDockScope() page.Command { return page.Command{Name: "toggle_side_dock_scope"} }

// SideDock focuses the Agents dock when panes are visible in it.
func SideDock() page.Command { return page.Command{Name: "side_dock"} }

func childPanes(s page.Snapshot, paneID string) []domain.Record {
	if f, ok := s.(page.PaneFamily); ok && paneID != "" {
		return f.ChildPanes(paneID)
	}
	return nil
}

func safeRecentLines(s page.Snapshot, paneID string, n int) (lines []string) {
	if s == nil || paneID == "" || n <= 0 {
		return nil
	}
	defer func() { _ = recover() }()
	return s.RecentLines(paneID, n)
}

func safeRecord(s page.Snapshot, ref domain.Ref) (rec domain.Record, ok bool) {
	if s == nil || ref.IsZero() {
		return domain.Record{}, false
	}
	defer func() { _ = recover() }()
	return s.Record(ref)
}

func isPendingOrArchivedRecord(rec domain.Record, s page.Snapshot) bool {
	if rec.BoolProp("pendingArchive") || rec.BoolProp("archived") {
		return true
	}
	stored, ok := safeRecord(s, rec.Ref())
	return ok && (stored.BoolProp("pendingArchive") || stored.BoolProp("archived"))
}

func isPendingOrArchivedPane(pane page.Pane, s page.Snapshot) bool {
	return isPendingOrArchivedRecord(pane.Record, s)
}

func (p *Page) sideDockVisible(s page.Snapshot) bool {
	if p.sideDockOverride != 0 {
		return p.sideDockOverride > 0
	}
	return s == nil || s.Flag(settingSideDock, true)
}

func normalizeDockScope(raw string) string {
	if v := strings.ToLower(strings.TrimSpace(raw)); v == dockScopeChildren || v == "children" || v == "side" {
		return dockScopeChildren
	}
	return dockScopeAll
}

func (p *Page) dockScope(s page.Snapshot) string {
	if p.sideDockScope != "" {
		return normalizeDockScope(p.sideDockScope)
	}
	if rec, ok := safeRecord(s, domain.Ref{Kind: "setting", ID: settingDockScope}); ok && rec.StringProp("value") != "" {
		return normalizeDockScope(rec.StringProp("value"))
	}
	if s != nil {
		for rec := range s.Records("setting") {
			if rec.ID == settingDockScope {
				return normalizeDockScope(rec.StringProp("value"))
			}
		}
	}
	return dockScopeAll
}

func isActiveDockPane(rec domain.Record, s page.Snapshot) bool {
	if rec.ID == "" || isPendingOrArchivedRecord(rec, s) {
		return false
	}
	status := strings.ToLower(strings.TrimSpace(rec.StringProp("runStatus")))
	if status == "exited" || status == "" && !rec.BoolProp("alive") {
		return false
	}
	v, hasAlive := rec.Prop("alive")
	return (!hasAlive || domain.Truthy(v)) && page.NewActivePanes(s).Shows(rec)
}

func (p *Page) sideDockPanes(parentPaneID string, s page.Snapshot) []domain.Record {
	var out []domain.Record
	seen := map[string]bool{parentPaneID: parentPaneID != ""}
	add := func(rec domain.Record) {
		if !seen[rec.ID] && isActiveDockPane(rec, s) {
			seen[rec.ID], out = true, append(out, rec)
		}
	}
	if p.dockScope(s) == dockScopeAll && s != nil {
		_, scoped := page.ActiveScope(s)
		for _, pane := range s.Workspace("") {
			if !scoped || page.ScopeMatches(s, paneRecordForScope(pane)) {
				add(pane.Record)
			}
		}
	}
	for _, rec := range childPanes(s, parentPaneID) {
		add(rec)
	}
	return out
}

func (p *Page) activeSideDockPanes(s page.Snapshot) []domain.Record {
	if panes := p.workspacePanes(s); len(panes) > 0 && !p.onEmptySlot(len(panes), p.effectiveLayout(s)) {
		return p.sideDockPanes(panes[clamp(p.pane, len(panes))].Record.ID, s)
	}
	return nil
}

// sideDockHeight is the height of the dock, where each pane takes per lines.
func sideDockHeight(kidCount, bodyH, per int) int {
	if rows := min(kidCount, maxSideDockRows, (bodyH-minPaneBoxHeight-1)/per); kidCount > 0 && bodyH >= minPaneBoxHeight+1+per && rows > 0 {
		return 1 + rows*per
	}
	return 0
}

func companionPaneTag(rec domain.Record) string {
	harness := strings.TrimSpace(rec.StringProp("harness"))
	cmd := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(rec.StringProp("command")), "sh -c "))
	if fields := strings.Fields(cmd); len(fields) > 0 {
		cmd = fields[0]
		if slash := strings.LastIndex(cmd, "/"); slash >= 0 && slash < len(cmd)-1 {
			cmd = cmd[slash+1:]
		}
	}
	if harness != "" && cmd != "" && !strings.EqualFold(harness, cmd) {
		return harness + "·" + cmd
	}
	return cmp.Or(cmd, harness, "pane")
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
			tone = "cyan"
		}
		preview := ""
		if lines := safeRecentLines(s, kid.ID, 1); len(lines) > 0 {
			preview = strings.TrimSpace(lines[len(lines)-1])
		}
		items[i] = sideDockItem{
			rec: kid, title: domain.WaitingMark(kid) + cmp.Or(strings.TrimSpace(kid.StringProp("title")), kid.ID),
			glyph: glyph, glyphW: max(1, runewidth.StringWidth(glyph)), tone: tone, spec: spec, hasSpec: hasSpec,
			tag: companionPaneTag(kid), preview: preview, starred: s != nil && s.Starred(kid),
		}
	}
	return items
}

func (p *Page) drawSideDockRect(c page.Canvas, r render.Rect, kids []domain.Record, s page.Snapshot) {
	if r.W < 12 || r.H < minSideDockH || len(kids) == 0 {
		return
	}
	per := 1 + dotstrip.SubagentRows(kids[0], s)
	dockFocused, selectedIdx, rows := p.sideDockFocus && c.Live && !p.sidebar, clamp(p.sideDockIdx, len(kids)), min(len(kids), (r.H-1)/per)
	winStart := max(0, min(selectedIdx-rows/2, len(kids)-rows))
	winEnd, items := min(len(kids), winStart+rows), buildSideDockItems(kids, s, c.Palette)
	p.sideDockRows = make([]sideDockRow, 0, winEnd-winStart)
	for i := winStart; i < winEnd; i++ {
		p.sideDockRows = append(p.sideDockRows, sideDockRow{item: items[i], idx: i, selected: i == selectedIdx, focused: dockFocused && i == selectedIdx, dockFocused: dockFocused})
	}
	p.sideDockCount, p.sideDockFocused, p.sideDockOverflow, p.sideDockScopeMode = len(kids), dockFocused, "", p.dockScope(s)
	if winStart > 0 {
		p.sideDockOverflow += "↑"
	}
	if winEnd < len(kids) {
		p.sideDockOverflow += "↓"
	}
	c.Area = r
	p.sideDockHost.Draw(c, s)
}

func (p *Page) readSideDock(s page.Snapshot) declarative.Reading {
	lines := make([]declarative.Line, len(p.sideDockRows))
	for i, r := range p.sideDockRows {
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
					flagField("hasSubagents", dotstrip.SubagentRows(r.item.rec, s) > 0),
				}
			},
		}
	}
	scopeKey := page.CommandKey(s, "agents", "toggle_side_dock_scope", 0, defaultAgentsDockScopeKey)
	hideKey := page.CommandKey(s, "agents", "toggle_side_dock", 0, "D")
	label := "ACTIVE PANES"
	hint := page.JoinHints(
		page.Hint("focus", page.WinKey("j")),
		page.Hint("scope", scopeKey),
		page.Hint("hide", hideKey),
	)
	if p.sideDockScopeMode == dockScopeChildren {
		label = "SIDE PANES"
	}
	if p.sideDockFocused {
		hint = page.JoinHints(
			page.Hint("select", page.MotionKey(s, "line", 1, "j"), page.MotionKey(s, "line", -1, "k")),
			page.Hint("attach", "enter"),
			page.Hint("scope", scopeKey),
			page.Hint("panes", page.WinKey("k")),
			page.Hint("hide", hideKey),
		)
	}
	return declarative.Reading{
		Lines: lines,
		Values: func() []value.Field {
			return []value.Field{
				flagField("dockFocused", p.sideDockFocused),
				textField("headFocused", fmt.Sprintf(" %s (%d) · FOCUSED ", label, p.sideDockCount)),
				textField("headPlain", fmt.Sprintf("%s (%d)", label, p.sideDockCount)),
				textField("hint", hint), flagField("hasOverflow", p.sideDockOverflow != ""), textField("overflow", p.sideDockOverflow),
			}
		},
	}
}

func (p *Page) paintSideDockSubagents(at declarative.Place) {
	if at.Line < 0 || at.Line >= len(p.sideDockRows) {
		return
	}
	r := p.sideDockRows[at.Line]
	x := at.Rect.X + 3 + r.item.glyphW + 1 // the canvas starts after the focus bar
	dotstrip.DrawSubagents(at.Canvas.Screen, x, at.Rect.Y, at.Rect.X+at.Rect.W-x, r.item.rec, at.Back, at.Canvas.Palette, at.Snapshot)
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
