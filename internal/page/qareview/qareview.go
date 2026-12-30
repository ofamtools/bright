// Package qareview provides an interactive QA Review page with a left nav of
// screens and UI/UX experiences to test, launch directly, and approve or reject.
package qareview

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/cycles"
	"ofam.dev/mabuchii/internal/page/list"
)

const recordKind = "qa_review"

var categoryOrder = []struct {
	id    string
	label string
	tone  string
}{
	{id: "forms", label: "Launch & Forms", tone: "violet"},
	{id: "navigation", label: "Left Nav & Chrome", tone: "cyan"},
	{id: "pickers", label: "Status Pickers", tone: "sky"},
	{id: "cards", label: "Cards & By Pane", tone: "emerald"},
	{id: "modals", label: "Modals & Overlays", tone: "amber"},
	{id: "pipelines", label: "Pipelines & Releases", tone: "orange"},
	{id: "general", label: "General", tone: "muted"},
}

var statusFilters = []struct {
	id    string
	label string
	tone  string
}{
	{id: "", label: "All", tone: "cyan"},
	{id: domain.QAReviewPending, label: "Pending", tone: "amber"},
	{id: domain.QAReviewApproved, label: "Approved", tone: "emerald"},
	{id: domain.QAReviewRejected, label: "Rejected", tone: "rose"},
	{id: domain.QAReviewNeedsChanges, label: "Changes", tone: "orange"},
}

// Page holds cursor, filter, and scroll state for the QA Review screen.
type Page struct {
	rows         list.List
	statusFilter string
	selectedID   string
	detailScroll int
	w, h         int
	focusSide    bool
}

// Spec registers the QA Review page and its normal-mode actions.
func Spec() page.Spec {
	key := func(name string, cmd string) page.Key {
		return page.Key{Name: name, Mode: "normal", EndsCount: true, Intent: page.Command{Name: cmd}}
	}
	return page.Spec{
		New:    func() page.Page { return &Page{} },
		Cycles: cycles.All(cycles.Stepping(cycles.View, "cycle_filter")),
		Keys: []page.Key{
			key("enter", "open_screen"),
			key("o", "open_screen"),
			key("a", "approve"),
			key("x", "reject"),
			key("c", "needs_changes"),
			key("r", "reset"),
			key("e", "edit"),
			key("n", "create"),
			key("d", "delete"),
			key("tab", "cycle_filter"),
			key("J", "scroll_down"),
			key("K", "scroll_up"),
		},
	}
}

func (p *Page) items(s page.Snapshot) []domain.Record {
	if s == nil {
		return nil
	}
	q := strings.TrimSpace(s.Search())
	var raw []domain.Record
	if q != "" {
		raw = slices.Clone(s.Find(recordKind, q))
	} else {
		for rec := range s.Records(recordKind) {
			if rec.BoolProp("archived") {
				continue
			}
			raw = append(raw, rec)
		}
	}
	if p.statusFilter != "" {
		raw = slices.DeleteFunc(raw, func(r domain.Record) bool {
			return normalizeStatus(r.StringProp("status")) != p.statusFilter
		})
	}
	slices.SortStableFunc(raw, compareQARecords)
	return raw
}

func (p *Page) allActive(s page.Snapshot) []domain.Record {
	if s == nil {
		return nil
	}
	var out []domain.Record
	for rec := range s.Records(recordKind) {
		if rec.BoolProp("archived") {
			continue
		}
		out = append(out, rec)
	}
	slices.SortStableFunc(out, compareQARecords)
	return out
}

func compareQARecords(a, b domain.Record) int {
	ca, cb := categoryRank(a.StringProp("category")), categoryRank(b.StringProp("category"))
	return cmp.Or(
		cmp.Compare(ca, cb),
		cmp.Compare(a.IntProp("order"), b.IntProp("order")),
		cmp.Compare(a.Title(), b.Title()),
		cmp.Compare(a.ID, b.ID),
	)
}

func categoryRank(cat string) int {
	c := strings.ToLower(strings.TrimSpace(cat))
	for i, spec := range categoryOrder {
		if spec.id == c {
			return i
		}
	}
	return len(categoryOrder)
}

func categoryLabel(cat string) (string, string) {
	c := strings.ToLower(strings.TrimSpace(cat))
	for _, spec := range categoryOrder {
		if spec.id == c {
			return spec.label, spec.tone
		}
	}
	return "General", "muted"
}

func normalizeStatus(st string) string {
	switch strings.ToLower(strings.TrimSpace(st)) {
	case domain.QAReviewApproved:
		return domain.QAReviewApproved
	case domain.QAReviewRejected:
		return domain.QAReviewRejected
	case domain.QAReviewNeedsChanges:
		return domain.QAReviewNeedsChanges
	default:
		return domain.QAReviewPending
	}
}

func statusMeta(st string) (icon, label, tone string) {
	switch normalizeStatus(st) {
	case domain.QAReviewApproved:
		return "✔", "APPROVED", "emerald"
	case domain.QAReviewRejected:
		return "✖", "REJECTED", "rose"
	case domain.QAReviewNeedsChanges:
		return "⚠", "NEEDS CHANGES", "orange"
	default:
		return "○", "PENDING", "amber"
	}
}

func (p *Page) current(s page.Snapshot) (domain.Record, []domain.Record, int, bool) {
	recs := p.items(s)
	if len(recs) == 0 {
		return domain.Record{}, nil, -1, false
	}
	if p.selectedID != "" {
		if idx := slices.IndexFunc(recs, func(r domain.Record) bool { return r.ID == p.selectedID }); idx >= 0 {
			p.rows.Select(idx, len(recs))
			return recs[idx], recs, idx, true
		}
	}
	idx := p.rows.At(len(recs))
	p.selectedID = recs[idx].ID
	return recs[idx], recs, idx, true
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	rec, recs, idx, ok := p.current(s)
	f := page.Facts{
		Badge:      page.Badge{Text: "☑ QA Review", Color: "emerald"},
		ModeFor:    recordKind,
		Focused:    rec,
		HasFocused: ok,
		Cursor:     page.Cursor{At: max(0, idx), Size: len(recs), ViewTop: p.rows.Top(), ViewBottom: min(max(0, len(recs)-1), p.rows.Top()+max(1, p.h-8))},
		Extra:      map[string]string{"statusFilter": p.statusFilter},
	}
	if p.focusSide {
		f.Extra["side"] = "nav"
	}
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Settle:
		p.w, p.h = in.W, in.H
		recs := p.items(s)
		p.rows.Settle(len(recs), max(1, p.h-10))
		return nil

	case page.Select:
		recs := p.items(s)
		if len(recs) == 0 {
			return nil
		}
		p.rows.Select(in.Index, len(recs))
		idx := p.rows.At(len(recs))
		p.selectedID = recs[idx].ID
		p.detailScroll = 0
		return nil

	case page.Show:
		if in.Record.Kind == recordKind && in.Record.ID != "" {
			p.selectedID = in.Record.ID
			p.detailScroll = 0
		}
		return nil

	case page.Reveal:
		if in.Record.Kind == recordKind && in.Record.ID != "" {
			p.statusFilter = ""
			p.selectedID = in.Record.ID
			p.detailScroll = 0
		}
		return nil

	case page.SideNavSelect:
		p.selectSideNav(in)
		return nil

	case page.Wheel:
		p.detailScroll = max(0, p.detailScroll+in.Delta)
		return nil

	case page.Click:
		return p.handleClick(in, s)

	case page.Command:
		return p.handleCommand(in.Name, s)
	}
	return nil
}

func (p *Page) handleClick(in page.Click, s page.Snapshot) []page.Effect {
	switch in.Kind {
	case "qa_filter":
		p.statusFilter = in.ID
		p.detailScroll = 0
		return nil
	case "qa_item":
		p.selectedID = in.ID
		p.detailScroll = 0
		if in.Double {
			return p.handleCommand("open_screen", s)
		}
		return nil
	case "qa_action":
		return p.handleCommand(in.ID, s)
	}
	return nil
}

func (p *Page) handleCommand(name string, s page.Snapshot) []page.Effect {
	switch name {
	case "cycle_filter":
		idx := slices.IndexFunc(statusFilters, func(f struct{ id, label, tone string }) bool {
			return f.id == p.statusFilter
		})
		next := statusFilters[(idx+1)%len(statusFilters)]
		p.statusFilter = next.id
		p.detailScroll = 0
		return nil
	case "scroll_down":
		p.detailScroll += 3
		return nil
	case "scroll_up":
		p.detailScroll = max(0, p.detailScroll-3)
		return nil
	case "create":
		return []page.Effect{page.Run{Action: "record.create", Args: map[string]any{"kind": recordKind}}}
	}

	rec, _, _, ok := p.current(s)
	if !ok {
		return nil
	}
	switch name {
	case "open_screen":
		return p.openTargetScreen(rec)
	case "approve":
		return p.setStatus(rec, domain.QAReviewApproved, "Approved: "+rec.Title())
	case "reject":
		return p.setStatus(rec, domain.QAReviewRejected, "Rejected: "+rec.Title())
	case "needs_changes":
		return p.setStatus(rec, domain.QAReviewNeedsChanges, "Marked needs changes: "+rec.Title())
	case "reset":
		return p.setStatus(rec, domain.QAReviewPending, "Reset to pending: "+rec.Title())
	case "edit":
		return []page.Effect{page.Run{Action: "record.edit", Args: map[string]any{"kind": rec.Kind, "id": rec.ID}}}
	case "delete":
		return []page.Effect{page.Patch{Ref: rec.Ref(), Props: map[string]any{"archived": true}}}
	}
	return nil
}

func (p *Page) setStatus(rec domain.Record, st, msg string) []page.Effect {
	return []page.Effect{
		page.Patch{
			Ref: rec.Ref(),
			Props: map[string]any{
				"status":     st,
				"reviewedAt": time.Now().UTC().Format(time.RFC3339),
			},
		},
		page.Status{Text: msg},
	}
}

func (p *Page) openTargetScreen(rec domain.Record) []page.Effect {
	actionID := strings.TrimSpace(rec.StringProp("actionId"))
	if actionID == "" {
		return []page.Effect{page.Status{Text: "No actionId configured on this QA item — press e to edit", IsErr: true}}
	}
	var args map[string]any
	if raw, ok := rec.Props["actionArgs"].(map[string]any); ok && len(raw) > 0 {
		args = raw
	} else if txt := strings.TrimSpace(rec.StringProp("actionArgs")); txt != "" && strings.HasPrefix(txt, "{") {
		_ = json.Unmarshal([]byte(txt), &args)
	}
	return []page.Effect{page.Run{Action: actionID, Args: args}}
}

func (p *Page) Keep(_ page.Snapshot) any {
	return map[string]any{
		"statusFilter": p.statusFilter,
		"selectedId":   p.selectedID,
		"scroll":       p.detailScroll,
	}
}

func (p *Page) Resume(raw json.RawMessage, _ page.Snapshot) {
	var k struct {
		StatusFilter string `json:"statusFilter"`
		SelectedID   string `json:"selectedId"`
		Scroll       int    `json:"scroll"`
	}
	if !page.ReadKept(raw, &k) {
		return
	}
	p.statusFilter = k.StatusFilter
	p.selectedID = k.SelectedID
	p.detailScroll = max(0, k.Scroll)
}
