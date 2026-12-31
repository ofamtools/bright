package config

import (
	"cmp"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/grid"

	"github.com/mattn/go-runewidth"
)

// Config table column indices.
const (
	colTitle   = 0
	colID      = 1
	colDetails = 2
	numCols    = 3
)

func (p *Page) activeScope(s page.Snapshot) string {
	switch p.scopeOverride {
	case grid.Cell, grid.Row, grid.Column:
		return p.scopeOverride
	}
	if s == nil || s.Flag("ui.config_cell_focus", true) {
		return grid.Cell
	}
	return grid.Row
}

func (p *Page) colName(t tab, ci int) string {
	switch ci {
	case colTitle:
		return cmp.Or(t.title, "title")
	case colID:
		return "id"
	default:
		if t.kind == "setting" {
			return "value"
		}
		return "details"
	}
}

func (p *Page) colHeader(t tab, ci int) string {
	switch ci {
	case colTitle:
		return strings.ToUpper(cmp.Or(t.title, "title"))
	case colID:
		return "ID"
	default:
		if t.kind == "setting" {
			return "VALUE · CATEGORY · DESCRIPTION"
		}
		return "DETAILS"
	}
}

// computeWidths calculates content-aware, expandable widths for the 3 Config table columns
// (title, id, details) within availW so titles and IDs never clip when space is available,
// and focused or manually expanded columns grow cleanly.
func (p *Page) computeWidths(s page.Snapshot, t tab, rows []domain.Record, availW int) [numCols]int {
	if availW < 24 {
		return [numCols]int{max(8, availW/3), max(8, availW/3), max(8, availW-2*max(8, availW/3))}
	}
	kind := t.kind
	autoExpand := s == nil || s.Flag("ui.table_auto_expand_col", true)

	// Measure visible content widths (bounded scan of up to 200 rows).
	maxTitle := runewidth.StringWidth(p.colHeader(t, colTitle)) + 2
	maxID := runewidth.StringWidth(p.colHeader(t, colID)) + 2
	for _, rec := range rows[:min(len(rows), 200)] {
		maxTitle = max(maxTitle, runewidth.StringWidth(rec.Title())+2)
		maxID = max(maxID, runewidth.StringWidth(rec.ID)+2)
	}

	var wTitle, wID int
	if autoExpand {
		// Content-aware defaults: never clip titles like "Antigravity · Neon (high)" when room exists!
		capTitle := min(max(36, availW*35/100), availW-24)
		capID := min(max(24, availW*25/100), availW-24)
		wTitle = grid.Clamp(maxTitle, 14, max(14, capTitle))
		wID = grid.Clamp(maxID, 12, max(12, capID))
		// Keep at least 24 cells for details/summary when available.
		if availW-wTitle-wID < 24 {
			over := 24 - (availW - wTitle - wID)
			shrinkID := min(over, max(0, wID-12))
			wID -= shrinkID
			over -= shrinkID
			shrinkTitle := min(over, max(0, wTitle-14))
			wTitle -= shrinkTitle
		}
	} else {
		// Legacy fixed widths when ui.table_auto_expand_col is turned off.
		wTitle = 21
		wID = 27
	}

	// Auto-expand focused column when truncated.
	scope := p.activeScope(s)
	if autoExpand && scope != grid.Row {
		switch p.colIdx {
		case colTitle:
			if maxTitle > wTitle {
				wTitle = min(maxTitle, max(wTitle, availW-wID-16))
			}
		case colID:
			if maxID > wID {
				wID = min(maxID, max(wID, availW-wTitle-16))
			}
		}
	}

	// Apply explicit custom width overrides (+/-).
	if cw := p.customWidths[kind]; cw != nil {
		if v := cw[colTitle]; v > 0 {
			wTitle = grid.Clamp(v, grid.MinWidth, max(grid.MinWidth, availW-20))
		}
		if v := cw[colID]; v > 0 {
			wID = grid.Clamp(v, grid.MinWidth, max(grid.MinWidth, availW-wTitle-12))
		}
	}

	// Apply manual expand toggle (E) on title or id.
	if ex := p.expandedCols[kind]; ex != nil {
		if ex[colTitle] {
			wTitle = grid.Clamp(max(maxTitle, wTitle+14), grid.MinWidth, max(grid.MinWidth, availW-18))
		}
		if ex[colID] {
			wID = grid.Clamp(max(maxID, wID+14), grid.MinWidth, max(grid.MinWidth, availW-wTitle-12))
		}
		if ex[colDetails] {
			// Give details maximum space by compacting title/id slightly.
			wTitle = min(wTitle, 18)
			wID = min(wID, 16)
		}
	}

	// Final bounds check so details always fits within availW.
	if wTitle+wID > availW-10 {
		wID = max(grid.MinWidth, availW-wTitle-10)
		if wTitle+wID > availW-10 {
			wTitle = max(grid.MinWidth, availW-wID-10)
		}
	}
	wDetails := max(grid.MinWidth, availW-wTitle-wID)
	return [numCols]int{wTitle, wID, wDetails}
}

func (p *Page) moveCell(step int, s page.Snapshot) []page.Effect {
	p.colIdx = grid.Clamp(p.colIdx+step, 0, numCols-1)
	t := tabs()[p.tab]
	ck := func(cmd, fb string) string { return page.CommandKey(s, "config", cmd, 0, fb) }
	meta := page.JoinHints(
		fmt.Sprintf("%d/%d", p.colIdx+1, numCols),
		page.Hint("edit", ck("edit_cell", "O")),
		page.Hint("expand", ck("toggle_expand_col", "E")),
		page.Hint("resize", ck("widen_col", "+"), ck("narrow_col", "-")),
	)
	return []page.Effect{page.Status{Text: fmt.Sprintf("Column: %s (%s)", p.colName(t, p.colIdx), meta)}}
}

func (p *Page) cycleScope(s page.Snapshot) []page.Effect {
	next := grid.NextScope(p.activeScope(s))
	p.scopeOverride = next
	return []page.Effect{page.Status{Text: fmt.Sprintf("Config table focus: %s (m to cycle cell/row/column)", next)}}
}

func (p *Page) toggleExpandCol(s page.Snapshot) []page.Effect {
	t := tabs()[p.tab]
	if p.expandedCols == nil {
		p.expandedCols = map[string]map[int]bool{}
	}
	if p.expandedCols[t.kind] == nil {
		p.expandedCols[t.kind] = map[int]bool{}
	}
	next := !p.expandedCols[t.kind][p.colIdx]
	p.expandedCols[t.kind][p.colIdx] = next
	name := p.colName(t, p.colIdx)
	if next {
		ck := func(cmd, fb string) string { return page.CommandKey(s, "config", cmd, 0, fb) }
		meta := page.JoinHints(
			page.Hint("collapse", ck("toggle_expand_col", "E")),
			page.Hint("resize", ck("widen_col", "+"), ck("narrow_col", "-")),
		)
		return []page.Effect{page.Status{Text: fmt.Sprintf("Expanded column %s (%s)", name, meta)}}
	}
	return []page.Effect{page.Status{Text: fmt.Sprintf("Collapsed column %s", name)}}
}

func (p *Page) adjustColWidth(s page.Snapshot, delta int) []page.Effect {
	t := tabs()[p.tab]
	if p.colIdx == colDetails {
		return p.toggleExpandCol(s)
	}
	rows := p.records(s)
	availW := max(30, p.lastW-6-4)
	widths := p.computeWidths(s, t, rows, availW)
	nextW := grid.Clamp(widths[p.colIdx]+delta, grid.MinWidth, max(grid.MinWidth, availW-16))
	if p.expandedCols[t.kind] != nil {
		delete(p.expandedCols[t.kind], p.colIdx)
	}
	if p.customWidths == nil {
		p.customWidths = map[string]map[int]int{}
	}
	if p.customWidths[t.kind] == nil {
		p.customWidths[t.kind] = map[int]int{}
	}
	p.customWidths[t.kind][p.colIdx] = nextW
	return []page.Effect{page.Status{Text: fmt.Sprintf("Column %s width: %d (= reset)", p.colName(t, p.colIdx), nextW)}}
}

func (p *Page) resetColWidth(s page.Snapshot) []page.Effect {
	t := tabs()[p.tab]
	if p.expandedCols[t.kind] != nil {
		delete(p.expandedCols[t.kind], p.colIdx)
	}
	if p.customWidths[t.kind] != nil {
		delete(p.customWidths[t.kind], p.colIdx)
	}
	return []page.Effect{page.Status{Text: fmt.Sprintf("Reset column %s width", p.colName(t, p.colIdx))}}
}

// editCell edits the focused cell directly via Mabuchii's universal Property pipeline.
func (p *Page) editCell(s page.Snapshot) []page.Effect {
	f := p.host.Facts(s)
	if !f.HasFocused {
		return nil
	}
	t, rec := tabs()[p.tab], f.Focused
	col := p.colName(t, p.colIdx)

	if rec.Kind == "setting" && p.colIdx == colDetails {
		spec, view := domain.SettingValueView(rec, nil)
		switch domain.ResolveControl(spec, view) {
		case domain.ControlToggle:
			next := view.Now != "on"
			return []page.Effect{
				page.Patch{Ref: rec.Ref(), Props: map[string]any{"value": next}, Status: true},
				page.Status{Text: fmt.Sprintf("Set %s = %v", cmp.Or(rec.Title(), rec.ID), next)},
			}
		case domain.ControlChoice:
			cur := view.Now
			choices := make([]page.Choice, 0, len(view.Choices))
			for _, opt := range view.Choices {
				ch := page.Choice{ID: opt, Label: opt, Badge: "enum", Color: opt}
				if opt == cur {
					ch.Badge = "current"
					ch.Color = "emerald"
				}
				choices = append(choices, ch)
			}
			p.pendingRef = rec.Ref()
			p.pendingProp = "value"
			return []page.Effect{page.Pick{
				Title:   fmt.Sprintf("Set %s", cmp.Or(rec.Title(), rec.ID)),
				Hint:    "Pick setting value",
				Choices: choices,
				Arg:     "apply_cell_pick",
			}}
		default:
			return []page.Effect{page.Reapply{
				Change: domain.ChangeSet{Ref: rec.Ref(), After: rec},
				Focus:  "value",
			}}
		}
	}

	focusField := col
	if p.colIdx == colDetails {
		switch rec.Kind {
		case "profile":
			focusField = "model"
		case "binding":
			focusField = "key"
		case "mode":
			focusField = "enabled"
		case "theme":
			focusField = "accent"
		case "schedule":
			focusField = "everySeconds"
		case "pomodoro":
			focusField = "focusMinutes"
		case "filter_mode":
			focusField = "matchType"
		case "harness":
			focusField = "model"
		default:
			focusField = "description"
		}
	}
	return []page.Effect{page.Reapply{
		Change: domain.ChangeSet{Ref: rec.Ref(), After: rec},
		Focus:  focusField,
	}}
}

func (p *Page) applyCellPick(arg string) []page.Effect {
	if p.pendingRef.IsZero() || p.pendingProp == "" {
		return nil
	}
	ref, prop := p.pendingRef, p.pendingProp
	p.pendingRef = domain.Ref{}
	p.pendingProp = ""
	return []page.Effect{
		page.Patch{Ref: ref, Props: map[string]any{prop: arg}, Status: true},
		page.Status{Text: fmt.Sprintf("Set %s.%s = %s", ref.ID, prop, arg)},
	}
}
