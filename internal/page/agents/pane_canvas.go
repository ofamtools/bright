package agents

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var viewRaw []byte

const (
	sidebarW             = 34
	pageSize             = 4 // panes shown at once: the others wait in the dock
	taskW                = sidebarW - 3 - render.StarGutterWidth - 2
	taskTop              = 4 // lines above the task's text in the sidebar
	settingProjectColors = "ui.project_colors"
)

var (
	textField  = declarative.Text
	flagField  = declarative.Flag
	tonedField = declarative.Toned
)

type emptySlotSpec struct {
	idx         int
	active      bool
	wholeScreen bool
	onlyActive  bool
	h           int
	live        bool
}

type dockItem struct {
	pane page.Pane
	idx  int
}

type focusListRow struct {
	pane    page.Pane
	idx     int
	item    focusStripItem
	starred bool
	active  bool
	focused bool
	counter string
	over    bool
}

type sideDockRow struct {
	item        sideDockItem
	idx         int
	selected    bool
	focused     bool
	dockFocused bool
}

type tile struct {
	row  int
	rect render.Rect
}

func (p *Page) initHosts() {
	var parts map[string]json.RawMessage
	if err := json.Unmarshal(viewRaw, &parts); err != nil {
		panic("agents view.json: " + err.Error())
	}
	noop := func(page.Intent, page.Snapshot) ([]page.Effect, bool) { return nil, true }
	p.host = declarative.New(declarative.Spec{
		View: parts["page"], Arrange: presenter.NewList, MinW: 24, MinH: 8,
		Stamp: p.stampPage, Read: p.readPage, Do: noop,
		Painters: map[string]declarative.Painter{
			"workspace": p.paintWorkspace,
			"sidebar":   p.paintSidebar,
		},
	})
	p.emptySlotHost = declarative.New(declarative.Spec{
		View: parts["empty_slot"], Arrange: presenter.NewList,
		Stamp: p.stampEmptySlot, Read: p.readEmptySlot, Do: noop,
		Painters: map[string]declarative.Painter{"empty_hit": p.paintEmptyHit},
	})
	p.sidebarHost = declarative.New(declarative.Spec{
		View: parts["sidebar"], Arrange: presenter.NewList, Margin: true,
		Stamp: p.stampSidebar, Read: p.readSidebar, Do: func(page.Intent, page.Snapshot) ([]page.Effect, bool) { return nil, false },
		Painters: map[string]declarative.Painter{
			"inline_dots":  p.paintInlineDots,
			"subagents":    p.paintSidebarSubagents,
			"artifact_hit": p.paintArtifactHit,
		},
	})
	p.sideDockHost = declarative.New(declarative.Spec{
		View: parts["side_dock"], Arrange: presenter.NewList,
		Stamp: p.stampSideDock, Read: p.readSideDock, Do: noop,
		Painters: map[string]declarative.Painter{"side_dock_hit": p.paintSideDockHit, "side_dock_subagents": p.paintSideDockSubagents},
	})
	p.focusListHost = declarative.New(declarative.Spec{
		View: parts["focus_list"], Arrange: presenter.NewList,
		Stamp: p.stampFocusList, Read: p.readFocusList, Do: noop,
		Painters: map[string]declarative.Painter{"focus_list_ind": p.paintFocusListInd, "focus_list_subagents": p.paintFocusListSubagents},
	})
	p.dockHost = declarative.New(declarative.Spec{
		View: parts["dock"], Arrange: presenter.NewList,
		Stamp: p.stampDock, Read: p.readDock, Do: noop,
		Painters: map[string]declarative.Painter{"dock_hit": p.paintDockHit, "dock_subagents": p.paintDockSubagents},
	})
}

func (p *Page) stampPage(s page.Snapshot) string {
	ver := int64(0)
	var layout string
	var panes []page.Pane
	if s != nil {
		ver = page.Version(s)
		layout = p.effectiveLayout(s)
		panes = p.workspacePanes(s)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d %d %d %t %q %t %d %t %d %q %t %q %s %d",
		ver, p.drawW, p.drawH, p.drawLive, p.task, p.zoomed,
		p.pane, p.sidebar, p.sideDockOverride, p.sideDockScope, p.sideDockFocus, p.stay, layout, len(panes))
	for _, pn := range panes {
		fmt.Fprintf(&b, "|%s:%s", pn.Record.ID, pn.Task)
	}
	return b.String()
}

func (p *Page) stampEmptySlot(s page.Snapshot) string {
	ver := int64(0)
	if s != nil {
		ver = page.Version(s, "setting")
	}
	return fmt.Sprintf("%d %s %t %t", ver, p.emptySlot.stamp(), p.sidebar, p.sideDockFocus)
}

func (p *Page) stampSidebar(s page.Snapshot) string {
	ver := int64(0)
	if s != nil {
		ver = page.Version(s)
	}
	return fmt.Sprintf("%d %s %s %d %d %t %d %d",
		ver, p.sidebarPane.Record.ID, p.sidebarPane.Task, p.sidebarH, p.lastH, p.sidebar, p.pane,
		dotstrip.SubagentRows(p.sidebarPane.Record, s))
}

func (p *Page) stampSideDock(s page.Snapshot) string {
	ver := int64(0)
	if s != nil {
		ver = page.Version(s, "binding", "setting")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d|%d|%t|%s|%s|%d", ver, p.sideDockCount, p.sideDockFocused, p.sideDockOverflow, p.sideDockScopeMode, len(p.sideDockRows))
	for _, r := range p.sideDockRows {
		fmt.Fprintf(&b, "|%s:%t:%t:%t:%s:%s:%s:%s", r.item.rec.ID, r.selected, r.focused, r.item.starred, r.item.glyph, r.item.title, r.item.tag, r.item.preview)
	}
	return b.String()
}

func (p *Page) stampFocusList(s page.Snapshot) string {
	ver := int64(0)
	if s != nil {
		ver = page.Version(s, "task")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d|%d", ver, len(p.focusListRows))
	for _, r := range p.focusListRows {
		fmt.Fprintf(&b, "|%d:%s:%s:%t:%t:%t:%s:%s:%s:%s:%t",
			r.idx, r.pane.Record.ID, r.pane.Task, r.active, r.focused, r.starred,
			r.item.glyph, r.item.name, r.item.status, r.counter, r.over)
	}
	return b.String()
}

func (p *Page) stampDock(s page.Snapshot) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d", len(p.dockItems))
	for _, it := range p.dockItems {
		fmt.Fprintf(&b, "|%d:%s:%s:%s:%s:%d",
			it.idx, it.pane.Record.ID, it.pane.Record.StringProp("runStatus"),
			domain.WaitingMark(it.pane.Record), title(it.pane), dotstrip.SubagentRows(it.pane.Record, s))
	}
	return b.String()
}

func addHit(c page.Canvas, r render.Rect, kind, id string, index int) {
	c.Screen.AddHit(render.HitZone{Rect: r, Scope: "page", Kind: kind, ID: id, Index: index})
}

// split divides the width into the terminals and the sidebar, which has no width when there
// is no room for it. It is false when the area is too small to draw.
func (p *Page) split(w, h int) (terminals, side int, ok bool) {
	if w >= 90 && !p.zoomed {
		side = sidebarW
	}
	return w - side, side, w >= 24 && h >= 8
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	defer p.previews.Finish(s)
	p.drawW, p.drawH, p.drawLive = c.Area.W, c.Area.H, c.Live
	if nestedNavEnabled(s) {
		p.drawNested(c, s)
		return
	}
	if _, _, ok := p.split(c.Area.W, c.Area.H); !ok {
		return
	}
	p.host.Draw(c, s)
}

func (p *Page) readPage(s page.Snapshot) declarative.Reading {
	panes := p.workspacePanes(s)
	_, side, _ := p.split(p.drawW, p.drawH)
	wsBadge := " ALL PANES "
	if p.task != "" {
		wsBadge = " PANES OF ◆ " + s.TaskTitle(p.task) + " "
	}
	sc, hasScope := page.ActiveScope(s)
	scopeBadge, scopeTone := "", "violet"
	if hasScope {
		icon := cmp.Or(sc.Icon, domain.DefaultScopeIcon)
		lbl := cmp.Or(render.Truncate(sc.Title, 20), sc.ID)
		scopeBadge = " " + icon + " " + lbl + " "
		if sc.Color != "" && sc.Color != "focus" && sc.Color != "focusBg" {
			scopeTone = strings.ToLower(strings.TrimSpace(sc.Color))
		}
	}
	onlyActive := page.NewActivePanes(s).Only()
	activeBadge := ""
	if onlyActive {
		activeBadge = " ONLY ACTIVE · " + page.ActivePanesWindow(s) + " (F a) "
	}
	kids := p.activeSideDockPanes(s)
	dockHidden := len(kids) > 0 && !p.sideDockVisible(s)
	dockHiddenBadge := ""
	if dockHidden {
		dockHiddenBadge = fmt.Sprintf(" DOCK HIDDEN (%d · D) ", len(kids))
	}
	emptySidebar := len(panes) == 0
	if !emptySidebar {
		_, active, _, _ := p.tiled(len(panes), s)
		emptySidebar = active >= len(panes)
	}
	return declarative.Reading{
		Values: func() []value.Field {
			return []value.Field{
				textField("wsBadge", wsBadge),
				flagField("hasScope", hasScope),
				textField("scopeBadge", scopeBadge),
				textField("scopeTone", scopeTone),
				flagField("onlyActive", onlyActive),
				textField("activeBadge", activeBadge),
				flagField("zoomed", p.zoomed),
				flagField("dockHidden", dockHidden),
				textField("dockHiddenBadge", dockHiddenBadge),
				flagField("showSidebar", side > 0),
				flagField("emptySidebar", emptySidebar),
			}
		},
	}
}

func (p *Page) paintWorkspace(at declarative.Place) {
	c, s, body := at.Canvas, at.Snapshot, at.Rect
	panes := p.workspacePanes(s)
	if len(panes) == 0 {
		p.drawEmptySlotRect(c, body, 0, true, true, page.NewActivePanes(s).Only(), s)
		return
	}
	layout, active, start, end := p.tiled(len(panes), s)
	stripMode := focusStripMode(s)
	showFocusStrip := p.shouldDrawFocusStrip(stripMode, layout, len(panes), body.H)
	if showFocusStrip {
		per := 1 + subagentRows(panes, s)
		stripH := focusStripHeight(stripMode, len(panes), body.H, per)
		stripRect := render.Rect{X: body.X, Y: body.Y, W: body.W, H: stripH}
		if stripMode == focusStripModeList {
			p.drawFocusListRect(c, stripRect, panes, active, s)
		} else {
			p.drawFocusDotsStrip(c, stripRect, panes, active, s)
		}
		body.Y += stripH
		body.H -= stripH
	}
	if end-start < len(panes) && !showFocusStrip {
		dockH := 1 + subagentRows(panes, s)
		body.H -= dockH
		p.drawDockRect(c, render.Rect{X: body.X, Y: body.Y + body.H, W: body.W, H: dockH}, panes, start, end, s)
	}
	var sideDockKids []domain.Record
	if active < len(panes) && p.sideDockVisible(s) {
		sideDockKids = p.sideDockPanes(panes[active].Record.ID, s)
	}
	per := 1 + dotstrip.SubagentRows(first(sideDockKids), s)
	if dockH := sideDockHeight(len(sideDockKids), body.H, per); dockH > 0 {
		body.H -= dockH
		p.drawSideDockRect(c, render.Rect{X: body.X, Y: body.Y + body.H, W: body.W, H: dockH}, sideDockKids, s)
	}
	count := end - start
	tileCount := count
	if p.hasEmptySlot(len(panes), layout) && end == len(panes) && count < pageSize {
		tileCount++
	}
	for _, t := range tiles(body, tileCount, active-start, layout) {
		idx := start + t.row
		if idx >= len(panes) {
			p.drawEmptySlotRect(c, t.rect, idx, idx == active, false, false, s)
			continue
		}
		p.drawPane(c, t.rect, panes[idx], idx, idx == active, s)
	}
}

func first(recs []domain.Record) domain.Record {
	if len(recs) == 0 {
		return domain.Record{}
	}
	return recs[0]
}

func (p *Page) drawEmptySlotRect(c page.Canvas, r render.Rect, slotIdx int, active, wholeScreen, onlyActive bool, s page.Snapshot) {
	p.emptySlot = emptySlotSpec{
		idx: slotIdx, active: active, wholeScreen: wholeScreen,
		onlyActive: onlyActive, h: r.H, live: c.Live,
	}
	sub := c
	sub.Area = r
	p.emptySlotHost.Draw(sub, s)
}

func (p *Page) readEmptySlot(s page.Snapshot) declarative.Reading {
	return p.emptySlot.reading(!nestedNavEnabled(s) && p.sidebar, p.sideDockFocus)
}

func (sp emptySlotSpec) slotIdx() int { return sp.idx }

func (sp emptySlotSpec) stamp() string {
	return fmt.Sprintf("%d %t %t %t %d %t", sp.idx, sp.active, sp.wholeScreen, sp.onlyActive, sp.h, sp.live)
}

func (sp emptySlotSpec) reading(sidebar, sideDockFocus bool) declarative.Reading {
	focused := sp.active && sp.live && !sidebar && !sideDockFocus
	titleText := "+ New Terminal"
	if sp.wholeScreen {
		titleText = "+ New Terminal (no panes here)"
	}
	var rows []struct{ kind, text string }
	if sp.h >= 4 {
		innerH := sp.h - 3 // rows below header, above bottom border
		cyRel := max(3, sp.h/2-1) - 2
		for range cyRel {
			rows = append(rows, struct{ kind, text string }{})
		}
		if focused {
			rows = append(rows, struct{ kind, text string }{"bold", "↵ Enter   Start a new terminal and attach"})
			if cyRel+2 < innerH {
				rows = append(rows, struct{ kind, text string }{}, struct{ kind, text string }{"muted", "n / s     Choose agent harness (claude · codex · agy · omp · shell)"})
			}
			if sp.wholeScreen && cyRel+3 < innerH {
				rows = append(rows, struct{ kind, text string }{"muted", "W         Show panes of a task"})
			}
		} else {
			rows = append(rows, struct{ kind, text string }{"italic", "Empty slot — move here and press Enter to open a terminal"})
			if cyRel+1 < innerH {
				rows = append(rows, struct{ kind, text string }{"muted", "or press  n / s  to spawn an agent"})
			}
		}
		if sp.wholeScreen && sp.onlyActive {
			target := sp.h - 5 // body.Y + body.H - 3 relative to row r.Y + 2
			for len(rows) < target {
				rows = append(rows, struct{ kind, text string }{})
			}
			if target >= 0 && target < innerH {
				if len(rows) == target {
					rows = append(rows, struct{ kind, text string }{"amber", "No pane is active now. F a shows all panes again."})
				} else {
					rows[target] = struct{ kind, text string }{"amber", "No pane is active now. F a shows all panes again."}
				}
			}
		}
	}
	lines := make([]declarative.Line, len(rows))
	for i, row := range rows {
		r := row
		lines[i] = declarative.Line{
			Key: strconv.Itoa(i),
			Values: func() []value.Field {
				return []value.Field{textField("kind", r.kind), textField("text", r.text)}
			},
		}
	}
	return declarative.Reading{
		Lines: lines,
		Values: func() []value.Field {
			return []value.Field{
				flagField("focused", focused),
				flagField("hasInner", sp.h >= 4),
				textField("title", titleText),
			}
		},
	}
}

func (p *Page) paintEmptyHit(at declarative.Place) {
	addHit(at.Canvas, at.Rect, "empty_slot", "", p.emptySlot.slotIdx())
}

func (p *Page) paintSidebar(at declarative.Place) {
	panes := p.workspacePanes(at.Snapshot)
	if len(panes) == 0 {
		return
	}
	_, active, _, _ := p.tiled(len(panes), at.Snapshot)
	if active >= len(panes) {
		return
	}
	p.sidebarPane = panes[active]
	p.sidebarH = at.Rect.H
	sub := at.Canvas
	sub.Area = at.Rect
	p.sidebarHost.Draw(sub, at.Snapshot)
}

// subagentRows is the height that the line of subagents adds to a row for one of the panes.
func subagentRows(panes []page.Pane, s page.Snapshot) int {
	for _, pane := range panes {
		if dotstrip.SubagentRows(pane.Record, s) > 0 {
			return 1
		}
	}
	return 0
}

func (p *Page) readSidebar(s page.Snapshot) declarative.Reading {
	pane := p.sidebarPane
	if pane.Record.ID == "" {
		if panes := p.workspacePanes(s); len(panes) > 0 && !p.onEmptySlot(len(panes), p.effectiveLayout(s)) {
			pane = panes[clamp(p.pane, len(panes))]
		}
	}
	arts := p.paneArtifacts(pane, s)
	p.sidebarArts = arts
	h := cmp.Or(p.sidebarH, max(8, p.lastH-1))

	lines := make([]declarative.Line, len(arts))
	for i, rec := range arts {
		r := rec
		lines[i] = declarative.Line{
			Key:    r.Ref().String(),
			Record: r,
			Values: func() []value.Field {
				icon, color := s.Style(r.Kind)
				return []value.Field{
					flagField("starred", s.Starred(r)),
					tonedField("icon", icon, cmp.Or(color, "cyan")),
					textField("title", r.Title()),
				}
			},
		}
	}
	return declarative.Reading{
		Lines: lines,
		Values: func() []value.Field {
			out := []value.Field{
				flagField("sidebarFocused", p.sidebar),
				flagField("hasSubagents", dotstrip.SubagentRows(pane.Record, s) > 0),
				flagField("hasTask", pane.Task != ""),
				textField("artHeading", fmt.Sprintf("CAPTURED ARTIFACTS (%d)", len(arts))),
			}
			if pane.Task == "" {
				return out
			}
			starred, subtasks := false, 0
			for t := range s.Records("task") {
				if t.ID == pane.Task {
					starred = s.Starred(t)
				}
				if t.StringProp("parentId") == pane.Task {
					subtasks++
				}
			}
			tLines, cut := taskLines(pane.Task, h, s)
			out = append(out, flagField("taskStarred", starred))
			for i := 0; i < len(tLines) && i < 8; i++ {
				txt := tLines[i]
				if cut && i == len(tLines)-1 {
					txt += "…"
				}
				out = append(out, flagField(fmt.Sprintf("hasT%d", i), true), textField(fmt.Sprintf("t%d", i), txt))
			}
			if len(tLines) > 8 {
				rest := strings.Join(tLines[8:], "\n")
				if cut {
					rest += "…"
				}
				out = append(out, flagField("hasTRest", true), textField("tRest", rest))
			}
			if taskTop+len(tLines) < h-3 {
				subLabel := page.JoinHints(
					fmt.Sprintf("%d subtask(s)", subtasks),
					page.Hint("reassign", page.ActionKeyIn(s, "pane.assign_task", "minor.pane", "A")),
				)
				out = append(out, flagField("hasSubtasks", true), textField("subtasks", subLabel))
			}
			return out
		},
	}
}

func (p *Page) paintInlineDots(at declarative.Place) {
	dotstrip.DrawRecord(at.Canvas.Screen, at.Rect.X, at.Rect.Y, at.Rect.W, 1, p.sidebarPane.Record, at.Canvas.Palette.Surface, at.Canvas.Palette, at.Snapshot)
}

func (p *Page) paintSidebarSubagents(at declarative.Place) {
	dotstrip.DrawSubagents(at.Canvas.Screen, at.Rect.X, at.Rect.Y, at.Rect.W, p.sidebarPane.Record, at.Canvas.Palette.Surface, at.Canvas.Palette, at.Snapshot)
}

// paintDockSubagents puts the marks of a pane of the dock line below its name.
func (p *Page) paintDockSubagents(at declarative.Place) {
	if at.Line < 0 || at.Line >= len(p.dockItems) {
		return
	}
	rec := p.dockItems[at.Line].pane.Record
	x := at.Rect.X + 2 + render.StringWidth(domain.WaitingMark(rec)) // past the dot and the mark of one that waits
	dotstrip.DrawSubagents(at.Canvas.Screen, x, at.Rect.Y, at.Rect.X+at.Rect.W-x, rec, at.Canvas.Palette.Surface, at.Canvas.Palette, at.Snapshot)
}

func (p *Page) paintArtifactHit(at declarative.Place) {
	if at.Line < 0 || at.Line >= len(p.sidebarArts) {
		return
	}
	addHit(at.Canvas, at.Rect, "artifact", p.sidebarArts[at.Line].ID, at.Line)
}

func (p *Page) drawDockRect(c page.Canvas, r render.Rect, panes []page.Pane, start, end int, s page.Snapshot) {
	p.dockItems = p.dockItems[:0]
	for i, pane := range panes {
		if i < start || i >= end {
			p.dockItems = append(p.dockItems, dockItem{pane: pane, idx: i})
		}
	}
	sub := c
	sub.Area = r
	p.dockHost.Draw(sub, s)
}

func (p *Page) readDock(s page.Snapshot) declarative.Reading {
	lines := make([]declarative.Line, len(p.dockItems))
	for i, it := range p.dockItems {
		item := it
		lines[i] = declarative.Line{
			Key: item.pane.Record.ID,
			Values: func() []value.Field {
				status := item.pane.Record.StringProp("runStatus")
				return []value.Field{
					tonedField("dot", "●", statusTone(status)),
					textField("label", domain.WaitingMark(item.pane.Record)+title(item.pane)+"  "),
					flagField("hasSubagents", dotstrip.SubagentRows(item.pane.Record, s) > 0),
				}
			},
		}
	}
	return declarative.Reading{Lines: lines}
}

func (p *Page) paintDockHit(at declarative.Place) {
	if at.Line < 0 || at.Line >= len(p.dockItems) || at.Rect.W <= 0 {
		return
	}
	it := p.dockItems[at.Line]
	addHit(at.Canvas, at.Rect, "pane_slot", it.pane.Record.ID, it.idx)
}

func statusTone(status string) string {
	if spec, ok := domain.LookupStatusIndicator(status); ok && spec.ColorToken != "" {
		return spec.ColorToken
	}
	if status == "" {
		return "muted"
	}
	return strings.ToLower(strings.TrimSpace(status))
}

func title(pane page.Pane) string { return strings.TrimSpace(pane.Record.StringProp("title")) }

// tiled is how n panes are laid out: which one is active, and which ones have a place.
func (p *Page) tiled(n int, s page.Snapshot) (layout string, active, start, end int) {
	layout = p.effectiveLayout(s)
	active, end = clamp(p.pane, p.slotCount(n, layout)), n
	if p.zoomed {
		layout, active = "focus", clamp(p.pane, n)
	}
	if n > pageSize && layout != "focus" {
		start = active - active%pageSize
		end = min(start+pageSize, n)
	}
	return layout, active, start, end
}

// InSight are the panes that have a place on the screen.
func (p *Page) InSight(s page.Snapshot) []domain.Record {
	if nestedNavEnabled(s) && p.shell.Tab() != "grid" {
		if _, _, sel, ok := p.resolveNested(p.nestedList(s, render.DefaultPalette()), p.workspacePanes(s)); ok {
			return []domain.Record{sel.Record}
		}
		return nil
	}
	panes := p.workspacePanes(s)
	if len(panes) == 0 {
		return nil
	}
	layout, active, start, end := p.tiled(len(panes), s)
	if layout == "focus" && active < end {
		start, end = active, active+1
	}
	out := make([]domain.Record, 0, end-start)
	for _, pane := range panes[start:end] {
		out = append(out, pane.Record)
	}
	return out
}

func tiles(r render.Rect, count, active int, layout string) []tile {
	if count <= 0 {
		return nil
	}
	if count == 1 || layout == "focus" {
		return []tile{{active, r}}
	}
	out := make([]tile, 0, count)
	switch layout {
	case "columns":
		w := r.W / count
		for i := range count {
			tw := w
			if i == count-1 {
				tw = r.W - i*w
			}
			out = append(out, tile{i, render.Rect{X: r.X + i*w, Y: r.Y, W: tw, H: r.H}})
		}
	case "stack":
		left := r.W * 55 / 100
		out = append(out, tile{active, render.Rect{X: r.X, Y: r.Y, W: left, H: r.H}})
		h := r.H / (count - 1)
		for i := range count {
			if i == active {
				continue
			}
			y, th := (len(out)-1)*h, h
			if len(out) == count-1 {
				th = r.H - y
			}
			out = append(out, tile{i, render.Rect{X: r.X + left, Y: r.Y + y, W: r.W - left, H: th}})
		}
	default:
		const cols = 2
		rows := (count + cols - 1) / cols
		w, h := r.W/cols, r.H/rows
		for i := range count {
			col, row := i%cols, i/cols
			tw, th := w, h
			if col == cols-1 {
				tw = r.W - col*w
			}
			if row == rows-1 {
				th = r.H - row*h
			}
			out = append(out, tile{i, render.Rect{X: r.X + col*w, Y: r.Y + row*h, W: tw, H: th}})
		}
	}
	return out
}

func projectMarkOf(s page.Snapshot, pane page.Pane, pal render.Palette) page.ProjectMark {
	mark := page.ProjectMark{Title: "NO PROJECT", Color: pal.NoProject}
	if s == nil {
		return mark
	}
	mark = s.ProjectMark(pane.Record)
	if !mark.Assigned && pane.Task != "" && strings.TrimSpace(pane.Record.StringProp("taskId")) == "" {
		if taskMark := s.ProjectMark(domain.Record{Kind: "task", ID: pane.Task}); taskMark.Assigned {
			taskMark.Inherited = true
			mark = taskMark
		}
	}
	if mark.Color.IsDefault() {
		mark.Color = pal.NoProject
	}
	if mark.Title == "" && !mark.Assigned {
		mark.Title = "NO PROJECT"
	}
	return mark
}

func (p *Page) drawPane(c page.Canvas, r render.Rect, pane page.Pane, paneIdx int, active bool, s page.Snapshot) {
	addHit(c, r, "pane_slot", pane.Record.ID, paneIdx)
	pal := c.Palette
	focused := active && c.Live && !p.sidebar && !p.sideDockFocus
	useProjColors := s != nil && s.Flag(settingProjectColors, true)

	border, headerBG, headerFG, barFG := pal.Border, pal.Surface, pal.Text, pal.Focus
	var mark page.ProjectMark
	if useProjColors {
		mark = projectMarkOf(s, pane, pal)
		border, barFG = mark.Color, mark.Color
		if focused {
			headerBG, headerFG = mark.Color, pal.Bg
		} else {
			headerBG, headerFG = render.BlendColor(pal.Bg, mark.Color, 18, pal.Surface), mark.Color
		}
	} else if focused {
		border, headerBG = pal.Focus, pal.FocusBg
	}

	bodyBG := pal.Bg
	if pane.Waiting.Themed {
		border, bodyBG = pane.Waiting.Mark, pane.Waiting.Bg
	}
	if focused && (useProjColors || pane.Edge.Shown()) {
		c.Screen.DrawHeavyBox(r, border, bodyBG, true)
	} else {
		c.Screen.DrawBox(r, border, bodyBG, true)
	}
	c.Screen.DrawEdge(r, pane.Edge)
	drawWaiting(c, r, pane.Waiting, s)
	if focused {
		for y := r.Y + 1; y < r.Y+r.H-1; y++ {
			c.Screen.SetCell(r.X, y, vt.Cell{Rune: '▌', FG: barFG, BG: bodyBG, Width: 1})
		}
	}

	x, y, maxX := r.X+2, r.Y+1, r.X+r.W-2
	nameX := r.X + 3 // where the name starts, and with it the line below it
	if maxX > x {
		status := pane.Record.StringProp("runStatus")
		c.Screen.FillRect(render.Rect{X: r.X + 1, Y: y, W: r.W - 2, H: 1}, ' ', headerFG, headerBG, 0)
		glyphFG, badgeFG, badgeBG := pal.SemanticColor(status), pal.Bg, pal.SemanticColor(status)
		stageFG, stageBG, scrollFG, scrollBG, taskFG := pal.Bg, pal.Cyan, pal.Bg, pal.Amber, pal.Amber
		if useProjColors && focused {
			glyphFG, badgeFG, badgeBG, stageFG, stageBG, scrollFG, scrollBG, taskFG = pal.Bg, pal.SemanticColor(status), pal.Bg, pal.Cyan, pal.Bg, pal.Amber, pal.Bg, pal.Bg
		}
		leftMaxX := maxX
		if useProjColors {
			headerW := maxX - x
			projLabel := mark.Title
			minW := render.StringWidth(projLabel)
			if mark.Assigned {
				projLabel, minW = "◈ "+mark.Title, 6
			}
			if headerW >= 22 {
				if projW := min(render.StringWidth(projLabel), min(24, headerW/2)); projW >= minW {
					rightX := maxX - projW
					c.Screen.DrawTruncated(rightX, y, projW, projLabel, headerFG, headerBG, vt.AttrBold)
					leftMaxX = rightX - 1
				}
			}
		}
		x = c.Screen.DrawTruncated(x, y, min(2, max(0, leftMaxX-x)), "▸", glyphFG, headerBG, vt.AttrBold)
		nameX = x
		x = c.Screen.DrawTruncated(x, y, min(24, max(0, leftMaxX-x)), title(pane), headerFG, headerBG, vt.AttrBold) + 1
		if (status != "" || !useProjColors) && x < leftMaxX {
			x = c.Screen.DrawBadge(x, y, leftMaxX, status, badgeFG, badgeBG, true) + 1
		}
		if sl, ok := p.pipelineSlotFor(pane.Record.ID, s); ok && x < leftMaxX-8 {
			x = c.Screen.DrawBadge(x, y, leftMaxX, "STAGE "+sl.StageLabel(), stageFG, stageBG, true) + 1
		}
		if pane.Scrolled > 0 && x < leftMaxX-6 {
			x = c.Screen.DrawBadge(x, y, leftMaxX, fmt.Sprintf("SCROLL -%d/%d", pane.Scrolled, max(pane.Scrolled, pane.History)), scrollFG, scrollBG, true) + 1
		}
		if p.isNoiseFree(pane.Record.ID, s) && x < leftMaxX-7 {
			x = c.Screen.DrawTruncated(x, y, leftMaxX-x, "· clean", headerFG, headerBG, vt.AttrItalic) + 1
		}
		if pane.Task != "" && x < leftMaxX-8 {
			leftMaxX = page.DrawRightDots(c.Screen, x+10, leftMaxX, y, pane.Record, headerBG, pal, s)
			c.Screen.DrawTruncated(x, y, max(0, leftMaxX-x), "◆ "+s.TaskTitle(pane.Task), taskFG, headerBG, 0)
		} else {
			page.DrawRightDots(c.Screen, x+2, leftMaxX, y, pane.Record, headerBG, pal, s)
		}
		c.Screen.MarkRecord(pane.Record, render.Rect{X: r.X + 1, Y: y, W: r.W - 2, H: 1})
	}
	// The line of subagents has its place below the name, also while there are none, so that
	// the terminal keeps its size when one starts.
	top := 2
	if r.H >= 6 {
		top += dotstrip.DrawSubagents(c.Screen, nameX, r.Y+2, r.X+r.W-2-nameX, pane.Record, bodyBG, pal, s)
	}
	if inner := (render.Rect{X: r.X + 1, Y: r.Y + top, W: r.W - 2, H: r.H - top - 1}); inner.W >= 4 && inner.H >= 2 {
		if p.isNoiseFree(pane.Record.ID, s) {
			p.drawNoiseFree(c, inner, pane, paneIdx, focused, s)
		} else {
			c.Terminal(page.Terminal{Pane: pane.Record.ID, Area: inner, Focused: focused})
		}
	}
}

func drawWaiting(c page.Canvas, r render.Rect, w page.Waiting, s page.Snapshot) {
	if w.Count == 0 || r.W < 20 {
		return
	}
	pal := c.Palette
	count := fmt.Sprintf(" ✉ %d waiting ", w.Count)
	countW := render.StringWidth(count)
	c.Screen.DrawTruncated(r.X+r.W-2-countW, r.Y, countW, count, pal.Bg, w.Mark, vt.AttrBold)
	now := time.Now()
	if s != nil {
		now = s.Now()
	}
	age := " " + domain.ShortAge(now.Sub(w.Newest.CreatedAt)) + " "
	ageW := render.StringWidth(age)
	bg := pal.Bg
	if w.Themed {
		bg = w.Bg
	}
	y, x, maxX := r.Y+r.H-1, r.X+2, r.X+r.W-2-ageW
	from := render.Truncate(domain.FirstLine(w.Newest.StringProp("from")), max(8, r.W/3))
	line := fmt.Sprintf(" ✉ from %s: “%s” ", from, domain.HideSecrets(domain.FirstLine(w.Newest.StringProp("text"))))
	if note := w.Newest.StringProp("note"); note != "" {
		line = fmt.Sprintf(" ✉ %s · %s", note, strings.TrimPrefix(line, " ✉ "))
	}
	c.Screen.DrawTruncated(x, y, maxX-x-1, line, w.Mark, bg, 0)
	c.Screen.DrawTruncated(maxX, y, ageW, age, pal.Muted, bg, 0)
}

// taskLines wraps the task's text for a sidebar of height h.
func taskLines(id string, h int, s page.Snapshot) (lines []string, cut bool) {
	if id == "" {
		return nil, false
	}
	text := id
	for t := range s.Records("task") {
		if t.ID == id && t.TaskBody() != "" {
			text = t.TaskBody()
			break
		}
	}
	lines, _, _ = render.WrapCells(text, 0, taskW)
	if limit := max(2, (h-10)/2); len(lines) > limit {
		lines, cut = lines[:limit], true
	}
	if room := max(0, h-5-taskTop); len(lines) > room {
		lines, cut = lines[:room], false
	}
	return lines, cut
}
