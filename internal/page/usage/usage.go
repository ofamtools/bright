// Package usage implements the Provider Usage web dashboard page with KPI metric cards,
// status/sort filters, a responsive multi-column provider card grid, and a full persistent inspector.
package usage

import (
	"cmp"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/cycles"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/searchbox"
)

const (
	paneCards, paneInspector = 0, 1
	cardHeight, kpiStripH    = 11, 4
	filterBarH, wakeInterval = 2, 30 * time.Second
)

var (
	statusFilters = []string{"all", "ok", "warning", "exhausted", "unknown"}
	sortModes     = []string{"provider", "quota", "tokens", "turns"}
)

// Page holds private interactive state for the Provider Usage web dashboard.
type Page struct {
	host, cardHost, inspHost                      *declarative.Host
	drawCard                                      domain.UsageCard
	drawCardW, drawInspW, drawInspH, drawW        int
	drawCardSel, drawCardFocus, drawStar, drawLiv bool
	drawNow                                       time.Time
	drawSearch                                    string
	starred                                       map[string]bool
	pane, cursor, cardScroll, inspScroll, inspMax int
	cols, gridW, gridH                            int
	statusFilter, sortBy, focusID                 string
	all, items                                    []domain.UsageCard
	kpis                                          domain.UsageKPIs
	wake                                          time.Time
}

// Spec registers the Usage page and its normal-mode keys; tab/backtab run via minor.trait.split.
func Spec() page.Spec {
	return page.Spec{
		New:    func() page.Page { return newPage() },
		Cycles: cycles.All(cycles.Pair(cycles.Split, "", "toggle_pane", "toggle_pane")),
	}
}

func (p *Page) WakeAt() time.Time { return p.wake }

func (p *Page) Facts(_ page.Snapshot) page.Facts {
	paneStr := "cards"
	if p.pane == paneInspector {
		paneStr = "inspector"
	}
	extra := map[string]string{"pane": paneStr, "statusFilter": p.statusFilter, "sortBy": p.sortBy}
	f := page.Facts{
		Badge: page.Badge{Text: "◔ Usage", Color: "cyan"}, NewKind: "provider_usage", ModeFor: "provider_usage", Extra: extra,
	}
	if cur, ok := p.focused(); ok {
		f.Focused, f.HasFocused = cur.Rec, true
		extra["provider"], extra["provider_usage"] = cur.Provider, cur.ID
	}
	if p.pane == paneInspector {
		f.Cursor = page.Cursor{At: p.inspScroll, Size: max(1, p.inspMax+1), RowHeight: 1, Columns: 1}
		f.SetAcross(1000)
	} else {
		f.Cursor = page.Cursor{
			At: p.cursor, Size: len(p.items), RowHeight: cardHeight,
			Columns: max(1, p.cols), Chrome: kpiStripH + filterBarH + 1, InHistory: true,
		}
		if p.cols > 0 && len(p.items) > 0 {
			f.SetAcross(p.cursor % p.cols)
		}
	}
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	p.sync(s)
	switch in := in.(type) {
	case page.Settle:
		p.layout(in.W, in.H)
		if s != nil && !s.Now().Before(p.wake) {
			p.wake = s.Now().Add(wakeInterval)
		}
	case page.Select:
		if p.pane == paneInspector {
			p.inspScroll = max(0, min(in.Index, p.inspMax))
		} else {
			p.setCursor(in.Index)
		}
	case page.Column:
		p.moveColumn(in.Step)
	case page.Window:
		if in.Step != 0 {
			p.pane = paneCards
			if in.Step > 0 {
				p.pane = paneInspector
			}
		}
	case page.Show:
		p.selectID(in.Record.ID)
	case page.Reveal:
		if !p.selectID(in.Record.ID) {
			p.statusFilter = "all"
			p.sync(s)
			p.selectID(in.Record.ID)
		}
	case page.Command:
		return p.command(in.Name, s)
	case page.Click:
		return p.click(in, s)
	case page.Wheel:
		if in.Kind == "inspector" || p.pane == paneInspector {
			p.inspScroll = max(0, min(p.inspScroll+in.Delta*2, p.inspMax))
		} else {
			p.setCursor(p.cursor + in.Delta*max(1, p.cols))
		}
	}
	return nil
}

func (p *Page) moveColumn(step int) {
	if p.pane == paneInspector {
		if step < 0 {
			p.pane = paneCards
		}
		return
	}
	cols := max(1, p.cols)
	if step > 0 {
		if len(p.items) > 0 && p.cursor%cols+1 < cols && p.cursor+1 < len(p.items) {
			p.setCursor(p.cursor + 1)
		} else {
			p.pane = paneInspector
		}
	} else if step < 0 && len(p.items) > 0 && p.cursor%cols > 0 {
		p.setCursor(p.cursor - 1)
	}
}

func (p *Page) command(name string, s page.Snapshot) []page.Effect {
	switch name {
	case "toggle_pane":
		p.pane = 1 - p.pane
	case "cycle_status":
		p.statusFilter = statusFilters[(slices.Index(statusFilters, p.statusFilter)+1)%len(statusFilters)]
		p.sync(s)
	case "cycle_sort":
		p.sortBy = sortModes[(slices.Index(sortModes, p.sortBy)+1)%len(sortModes)]
		p.sync(s)
	case "refresh_one", "refresh_all":
		return p.runRecordAction(name)
	}
	return nil
}

func (p *Page) click(in page.Click, s page.Snapshot) []page.Effect {
	switch in.Kind {
	case "status":
		if slices.Contains(statusFilters, in.ID) {
			p.statusFilter = in.ID
			p.sync(s)
		}
	case "sort":
		if slices.Contains(sortModes, in.ID) {
			p.sortBy = in.ID
			p.sync(s)
		}
	case "card", "card_action":
		p.pane = paneCards
		if in.Kind == "card" {
			if !p.selectID(in.ID) && in.Index >= 0 && in.Index < len(p.items) {
				p.setCursor(in.Index)
			}
			if in.Double && len(p.items) > 0 {
				return []page.Effect{page.Open{Ref: p.items[p.cursor].Rec.Ref()}}
			}
			return nil
		}
		if act, id, ok := strings.Cut(in.ID, ":"); ok {
			p.selectID(id)
			return p.runRecordAction(act)
		}
		if in.Index >= 0 && in.Index < len(p.items) {
			p.setCursor(in.Index)
		}
		return p.runRecordAction(in.ID)
	case "action":
		return p.runRecordAction(in.ID)
	case "inspector":
		p.pane = paneInspector
	}
	return nil
}

func (p *Page) runRecordAction(act string) []page.Effect {
	cur, ok := p.focused()
	switch act {
	case "refresh_all":
		return []page.Effect{page.Run{Action: "usage.refresh"}}
	case "refresh", "refresh_one":
		if ok && cur.Provider != "" {
			return []page.Effect{page.Run{Action: "usage.refresh", Args: map[string]any{"provider": cur.Provider}}}
		}
		return []page.Effect{page.Run{Action: "usage.refresh"}}
	case "edit":
		if ok {
			return []page.Effect{page.Form{Record: cur.Rec}}
		}
	case "open":
		if ok {
			return []page.Effect{page.Open{Ref: cur.Rec.Ref()}}
		}
	case "new":
		return []page.Effect{page.Bound{Action: "record.create", Args: map[string]any{"kind": "provider_usage"}}}
	case "archive":
		if ok {
			return []page.Effect{page.Bound{Action: "record.delete", Args: map[string]any{"kind": cur.Rec.Kind, "id": cur.Rec.ID}}}
		}
	}
	return nil
}

func (p *Page) sync(s page.Snapshot) {
	if s == nil {
		return
	}
	p.all = p.all[:0]
	if p.starred == nil {
		p.starred = map[string]bool{}
	} else {
		clear(p.starred)
	}
	for rec := range s.Records("provider_usage") {
		if !rec.BoolProp("archived") {
			p.all = append(p.all, domain.ParseUsageCard(rec))
			if s.Starred(rec) {
				p.starred[rec.ID] = true
			}
		}
	}
	p.kpis = domain.ComputeUsageKPIs(p.all)
	filtered := make([]domain.UsageCard, 0, len(p.all))
	for _, c := range p.all {
		if (p.statusFilter == "all" || c.Status == p.statusFilter) &&
			searchbox.Shared(s, c.Title, c.Provider, c.Account, c.Plan, c.Status, c.Source, c.Notes, c.Buckets) {
			filtered = append(filtered, c)
		}
	}
	slices.SortFunc(filtered, func(a, b domain.UsageCard) int {
		rank := cmp.Compare(domain.UsageProviderRank(a.Provider), domain.UsageProviderRank(b.Provider))
		switch p.sortBy {
		case "quota":
			return cmp.Or(cmp.Compare(b.MaxQuotaPct(), a.MaxQuotaPct()), rank, cmp.Compare(a.ID, b.ID))
		case "tokens":
			return cmp.Or(cmp.Compare(b.Tokens, a.Tokens), rank, cmp.Compare(a.ID, b.ID))
		case "turns":
			return cmp.Or(cmp.Compare(b.Turns, a.Turns), cmp.Compare(b.TurnsToday, a.TurnsToday), rank)
		default:
			return cmp.Or(rank, cmp.Compare(a.Title, b.Title), cmp.Compare(a.ID, b.ID))
		}
	})
	p.items = filtered
	if idx := slices.IndexFunc(p.items, func(c domain.UsageCard) bool { return p.focusID != "" && c.ID == p.focusID }); idx >= 0 {
		p.cursor = idx
		p.ensureVisible()
		return
	}
	p.setCursor(p.cursor)
}

func (p *Page) layout(w, h int) {
	bodyH := max(6, h-kpiStripH-filterBarH-1)
	if w >= 100 {
		p.gridW, p.gridH = max(24, w-max(40, w*42/100)-1), bodyH
	} else {
		p.gridW, p.gridH = max(24, w), max(cardHeight, bodyH*52/100)
	}
	p.cols = 1
	if p.gridW >= 96 {
		p.cols = 3
	} else if p.gridW >= 58 {
		p.cols = 2
	}
	p.ensureVisible()
}

func (p *Page) setCursor(idx int) {
	if len(p.items) == 0 {
		p.cursor, p.cardScroll, p.focusID = 0, 0, ""
		return
	}
	next := max(0, min(idx, len(p.items)-1))
	if next != p.cursor || p.focusID != p.items[next].ID {
		p.inspScroll = 0
	}
	p.cursor, p.focusID = next, p.items[next].ID
	p.ensureVisible()
}

func (p *Page) selectID(id string) bool {
	if idx := slices.IndexFunc(p.items, func(c domain.UsageCard) bool { return id != "" && c.ID == id }); idx >= 0 {
		p.setCursor(idx)
		return true
	}
	return false
}

func (p *Page) ensureVisible() {
	if len(p.items) == 0 || p.cols <= 0 {
		p.cardScroll = 0
		return
	}
	row, visRows := p.cursor/p.cols, max(1, p.gridH/cardHeight)
	if row < p.cardScroll {
		p.cardScroll = row
	} else if row >= p.cardScroll+visRows {
		p.cardScroll = row - visRows + 1
	}
}

func (p *Page) focused() (domain.UsageCard, bool) {
	if p.cursor >= 0 && p.cursor < len(p.items) {
		return p.items[p.cursor], true
	}
	return domain.UsageCard{}, false
}

func (p *Page) Keep(_ page.Snapshot) any {
	return map[string]string{"status": p.statusFilter, "sort": p.sortBy, "focus": p.focusID, "pane": strconv.Itoa(p.pane)}
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k struct{ Status, Sort, Focus, Pane string }
	if !page.ReadKept(raw, &k) {
		return
	}
	if slices.Contains(statusFilters, k.Status) {
		p.statusFilter = k.Status
	}
	if slices.Contains(sortModes, k.Sort) {
		p.sortBy = k.Sort
	}
	p.focusID = k.Focus
	if k.Pane == "1" {
		p.pane = paneInspector
	}
	p.sync(s)
}
