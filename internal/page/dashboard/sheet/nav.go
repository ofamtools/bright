package sheet

import (
	"slices"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
)

// Sections are the visible lists, once there is a board. When VisibleSections or SectionOrder is
// configured on View, it resolves against domain.ResolveDashboardSections so visibility changes
// apply immediately.
func (v View) Sections() []board.Section {
	if v.Board == nil {
		return nil
	}
	if v.VisibleSections == "" && v.SectionOrder == "" {
		return v.Board.Sections
	}
	byID := make(map[string]board.Section, len(v.Board.Sections))
	var noise *board.Section
	for i := range v.Board.Sections {
		sec := v.Board.Sections[i]
		if sec.ID == board.Noise {
			s := sec
			noise = &s
			continue
		}
		byID[sec.ID] = sec
	}
	order := domain.ResolveDashboardSections(v.VisibleSections, v.SectionOrder)
	out := make([]board.Section, 0, len(order)+1)
	for _, id := range order {
		if sec, ok := byID[id]; ok {
			out = append(out, sec)
		}
	}
	if noise != nil {
		out = append(out, *noise)
	}
	if len(out) == 0 {
		return v.Board.Sections
	}
	return out
}

// SectionOf is where a list is among them.
func (v View) SectionOf(id string) (int, bool) {
	at := slices.IndexFunc(v.Sections(), func(s board.Section) bool { return s.ID == id })
	return at, at >= 0
}

// Focused is the list with the cursor.
func (v View) Focused() (board.Section, bool) {
	secs := v.Sections()
	at := slices.IndexFunc(secs, func(s board.Section) bool { return s.ID == v.Section })
	if at < 0 {
		return board.Section{}, false
	}
	return secs[at], true
}

// OnStrip is whether keyboard focus is currently on one of the top strips above the card grid.
func (v View) OnStrip() bool { return v.OnGauges || v.OnUpdate || v.OnActiveFlows || v.OnComposer }

// Row is the row with the cursor.
func (v View) Row() (board.Row, bool) {
	sec, ok := v.Focused()
	at := v.Places[v.Section].Row
	if !ok || v.OnStrip() || at < 0 || at >= len(sec.Rows) {
		return board.Row{}, false
	}
	return sec.Rows[at], true
}

// GaugeAt is one gauge.
func (v View) GaugeAt(i int) (board.Gauge, bool) {
	if v.Board == nil || i < 0 || i >= len(v.Board.Gauges) {
		return board.Gauge{}, false
	}
	return v.Board.Gauges[i], true
}

// Column is the one that the cursor is in. The gauges lie over all columns and count as the first.
func (v View) Column() int {
	if c, ok := v.FocusedCard(); ok {
		return c.Col
	}
	return 0
}

// FocusedCard is the laid-out card for the focused section.
func (v View) FocusedCard() (Card, bool) {
	for _, c := range v.Cards {
		if v.cardID(c) == v.Section {
			return c, true
		}
	}
	return Card{}, false
}

func (v View) cardID(c Card) string {
	secs := v.Sections()
	if c.Section < 0 || c.Section >= len(secs) {
		return ""
	}
	return secs[c.Section].ID
}

// Stops are the places of one column from top to bottom, so that a step down never leaves it.
func (v View) Stops(col int) (out []Stop, at int) {
	if v.Board == nil {
		return nil, 0
	}
	out = append(out, Stop{Section: StopGauge, Bottom: v.gaugeRows()})
	hasUpdate := v.HasUpdateButton()
	shown, _ := v.ShownActiveFlows()
	if hasUpdate || len(shown) > 0 {
		base := v.gaugeRows()
		h := v.activeFlowsRows()
		rowOffset := 0
		if hasUpdate {
			if v.OnUpdate {
				at = len(out)
			}
			updRows := v.updateStripRows(len(shown) > 0)
			rowY := base + 2
			next := Stop{Section: StopUpdate, Row: 0, Top: base, Bottom: rowY + updRows}
			if len(shown) == 0 {
				next.Bottom = base + h
			}
			out = append(out, next)
			rowOffset = updRows
		}
		if len(shown) > 0 {
			focused := min(v.ActiveFlowIdx, len(shown)-1)
			for i := range shown {
				if v.OnActiveFlows && i == focused {
					at = len(out)
				}
				rowY := base + 2 + rowOffset + i
				next := Stop{Section: StopActiveFlow, Row: i, Top: rowY, Bottom: rowY + 1}
				if !hasUpdate && i == 0 {
					next.Top = base
				}
				if i == len(shown)-1 {
					next.Bottom = base + h
				}
				out = append(out, next)
			}
		}
	}
	if v.ShowComposer {
		if r := v.composerBox(v.sheetArea().W); r.H > 0 {
			if v.OnComposer {
				at = len(out)
			}
			out = append(out, Stop{Section: StopComposer, Row: 0, Top: r.Y, Bottom: r.Y + r.H})
		}
	}
	secs := v.Sections()
	for _, c := range v.Cards {
		if c.Col != col || c.Section < 0 || c.Section >= len(secs) {
			continue
		}
		rows := len(secs[c.Section].Rows)
		for i := range max(1, rows) {
			if !v.OnStrip() && v.cardID(c) == v.Section && i == min(v.Places[v.Section].Row, max(0, rows-1)) {
				at = len(out)
			}
			next := Stop{Section: c.Section, Row: i, Top: c.Y + c.Rows[i].Y}
			next.Bottom = next.Top + c.Rows[i].Step
			if i == 0 {
				next.Top = c.Y
			}
			if i == max(1, rows)-1 {
				next.Bottom = c.Y + c.H
			}
			out = append(out, next)
		}
	}
	return out, at
}

// FilterOf is the filter that the owner chose last, which the rows follow a moment later.
func (v View) FilterOf(sec board.Section) string {
	if f := v.Places[sec.ID].Filter; f != "" {
		return f
	}
	return sec.Filter
}
