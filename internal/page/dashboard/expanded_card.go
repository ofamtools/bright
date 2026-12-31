package dashboard

import (
	"cmp"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
	"ofam.dev/mabuchii/internal/page/dashboard/card"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/render"
)

func (p *Page) expandedCardEnabled(s page.Snapshot) bool {
	return s == nil || s.Flag(domain.DashboardExpandedCardSetting, true)
}

func (p *Page) canExpandFocused(s page.Snapshot) bool {
	if !p.expandedCardEnabled(s) || p.edit != nil || p.view.OnGauges || p.view.OnUpdate {
		return false
	}
	if p.view.OnActiveFlows {
		_, ok := p.view.ActiveFlowAt(p.view.ActiveFlowIdx)
		return ok
	}
	row, ok := p.view.Row()
	if !ok || row.Blank || p.view.Section == board.Panes || p.inTasks() {
		return false
	}
	switch row.Record.Kind {
	case "pane", "checklist", "checklist_item":
		return false
	}
	return true
}

func (p *Page) openExpandedCard(s page.Snapshot) {
	if !p.canExpandFocused(s) {
		return
	}
	p.cardOpen = true
	p.cardScroll = 0
	p.syncExpandedScroll(s)
}

func (p *Page) closeExpandedCard() {
	p.cardOpen = false
	p.cardScroll = 0
	p.cardMaxScroll = 0
}

func (p *Page) scrollExpandedCard(delta int) {
	p.cardScroll = max(0, min(p.cardScroll+delta, p.cardMaxScroll))
}

func (p *Page) applyExpandedCardFacts(f *page.Facts, s page.Snapshot) {
	if p.cardOpen {
		f.Guards["dashCardExpanded"] = "true"
		f.Extra["nestedNav"] = "true"
		box := card.Rect(render.Rect{W: max(1, p.view.W), H: max(1, p.view.H)})
		bodyH := max(1, box.H-9)
		f.Cursor = page.Cursor{
			At:        p.cardScroll,
			Size:      max(1, p.cardMaxScroll+1),
			Chrome:    max(0, p.view.H-bodyH),
			RowHeight: 1,
		}
		return
	}
	if p.canExpandFocused(s) {
		f.Guards["dashExpandable"] = "true"
	}
}

func (p *Page) syncExpandedScroll(s page.Snapshot) {
	if !p.cardOpen {
		return
	}
	row, _, ok := p.expandedCardRow(s)
	if !ok {
		p.closeExpandedCard()
		return
	}
	box := card.Rect(render.Rect{W: max(48, p.view.W), H: max(12, p.view.H)})
	innerW := max(12, box.W-6)
	dots, _ := p.expandedDots(row, s)
	var dotFocused bool
	if s != nil {
		_, dotFocused = s.FocusedDot()
	}
	bodyH := card.BodyHeight(box, len(dots) > 0, dotFocused)
	lines := card.Lines(row, innerW, s)
	p.cardMaxScroll = max(0, len(lines)-bodyH)
	p.cardScroll = max(0, min(p.cardScroll, p.cardMaxScroll))
}

func (p *Page) expandedCardRow(s page.Snapshot) (board.Row, string, bool) {
	if p.view.OnActiveFlows {
		flow, ok := p.view.ActiveFlowAt(p.view.ActiveFlowIdx)
		if !ok {
			return board.Row{}, "", false
		}
		return card.ActiveFlowRow(flow, s), "Active Releases & Pipelines", true
	}
	row, ok := p.view.Row()
	if !ok {
		return board.Row{}, "", false
	}
	sec, _ := p.view.Focused()
	if _, full := s.(page.NounVersions); full && row.Record.ID != "" {
		if cur, ok := s.Current(row.Record.Ref()); ok {
			row.Record = cur
		}
		row.Starred = s.Starred(row.Record)
	}
	return row, cmp.Or(sec.Title, "Dashboard"), true
}

func (p *Page) expandedDots(row board.Row, s page.Snapshot) ([]domain.DotSpec, render.DotRenderOptions) {
	if len(row.Dots) > 0 {
		return p.drawView().Strip(row, s)
	}
	if _, full := s.(page.NounVersions); full && row.Record.ID != "" {
		return s.Dots(row.Record)
	}
	return nil, render.DotRenderOptions{}
}

func (p *Page) drawExpandedCard(at declarative.Place) {
	if !p.cardOpen {
		return
	}
	row, sectionLabel, ok := p.expandedCardRow(at.Snapshot)
	if !ok {
		return
	}
	dots, dotOpts := p.expandedDots(row, at.Snapshot)
	p.cardScroll, p.cardMaxScroll = card.Draw(at.Canvas, at.Rect, at.Snapshot, row, sectionLabel, dots, dotOpts, p.cardScroll)
}
