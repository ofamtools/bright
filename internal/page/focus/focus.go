// Package focus is the Focus page: unread status updates, running services and whatever else
// needs a look, with a modal that previews one item.
package focus

import (
	"slices"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
	"bright/internal/view"
)

type Page struct {
	filter       filter
	cursor       list.List
	filterBar    bool // outer container focus on the filter chip bar
	filterInside bool // inside the filter chip bar selecting a chip
	filterCursor filter
	reports      domain.ReportTurns // the turn that each report on screen is about
}

// Specs returns the page and its preview modal, which falls back to the page's focused item.
func Specs() (full, preview page.Spec) {
	p := &Page{}
	full = page.Spec{New: func() page.Page { return p }, KeysFirst: true, Keys: []page.Key{
		{Name: "f", Mode: "normal", Intent: page.Command{Name: "filter"}},
		{Name: "R", Mode: "normal", Intent: page.Command{Name: "refresh"}},
		{Name: "space", Mode: "normal", When: "focused", Intent: page.Command{Name: "preview"}},
		{Name: "enter", Mode: "normal", Intent: page.Command{Name: "open"}},
		{Name: "k", Mode: "normal", When: "atTop && containerFocus && !counting", Intent: page.Command{Name: "focus_filter_bar"}},
		{Name: "up", Mode: "normal", When: "atTop && containerFocus && !counting", Intent: page.Command{Name: "focus_filter_bar"}},
		{Name: "j", Mode: "normal", When: "inFilterBar", Intent: page.Command{Name: "leave_filter_bar"}},
		{Name: "down", Mode: "normal", When: "inFilterBar", Intent: page.Command{Name: "leave_filter_bar"}},
		{Name: "h", Mode: "normal", When: "filterInside", Intent: page.Command{Name: "filter_step", N: -1}},
		{Name: "left", Mode: "normal", When: "filterInside", Intent: page.Command{Name: "filter_step", N: -1}},
		{Name: "l", Mode: "normal", When: "filterInside", Intent: page.Command{Name: "filter_step", N: 1}},
		{Name: "right", Mode: "normal", When: "filterInside", Intent: page.Command{Name: "filter_step", N: 1}},
		{Name: "esc", Mode: "normal", When: "inFilterBar", Intent: page.Command{Name: "esc"}},
	}}
	return full, page.Spec{New: func() page.Page { return &Preview{page: p} }, Keys: previewKeys()}
}

func (p *Page) inFilterBar() bool { return p.filterBar || p.filterInside }

func (p *Page) Facts(s page.Snapshot) page.Facts {
	all := items(p.filter, s)
	at := p.cursor.At(len(all))
	vt, vb := p.cursor.ViewRange(len(all))
	extra := map[string]string{}
	f := page.Facts{
		Cursor: page.Cursor{
			At: at, Size: len(all), Chrome: 8, RowHeight: 1,
			ViewTop: vt, ViewBottom: vb, HasViewport: true, InHistory: true,
		},
		Insets:  true,
		ModeFor: "*",
	}
	if len(all) > 0 {
		f.Focused, f.HasFocused = all[at].record, true
		if !p.inFilterBar() {
			extra["focused"] = "true"
			if f.Focused.Kind == "summary_report" {
				turn, about := p.reports.Newest(s.Epoch(), f.Focused, s.Records("turn"))
				f.View = view.ReportTitleView(s, turn, about)
			}
		}
	}
	if p.inFilterBar() {
		extra["inFilterBar"] = "true"
		extra["hubFocus"] = "true"
		if p.filterInside {
			extra["filterInside"] = "true"
		} else {
			extra["filterBar"] = "true"
		}
	} else {
		if at == 0 {
			extra["atTop"] = "true"
		}
		if settingBool(s, "ui.dot_container_focus", true) {
			extra["containerFocus"] = "true"
		}
	}
	if len(extra) > 0 {
		f.Extra = extra
	}
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Select:
		p.filterBar, p.filterInside = false, false
		p.cursor.Select(in.Index, len(items(p.filter, s)))
	case page.Click:
		switch in.Kind {
		case "tab":
			if in.Index >= 0 && in.Index < len(filterNames) {
				p.filter = filter(in.Index)
				p.filterCursor = p.filter
				p.filterBar, p.filterInside = false, false
				p.cursor.Reset()
				return []page.Effect{page.Status{Text: "Focus filter -> " + p.filter.name()}}
			}
		case "region":
			if in.ID == "filter" {
				p.filterBar, p.filterInside = true, false
				p.filterCursor = p.filter
			} else {
				p.filterBar, p.filterInside = false, false
			}
		case "row", "section":
			p.filterBar, p.filterInside = false, false
			p.cursor.Select(in.Index, len(items(p.filter, s)))
		}
	case page.JumpRoot:
		p.filterBar, p.filterInside = false, false
		all := items(p.filter, s)
		if len(all) > 0 {
			next := list.JumpRootIndex(p.cursor.At(len(all)), len(all), in.Delta, func(i int) bool {
				return i == 0 || all[i].section != all[i-1].section
			})
			p.cursor.Select(next, len(all))
		}
	case page.Show:
		p.filterBar, p.filterInside = false, false
		all := items(p.filter, s)
		if i := slices.IndexFunc(all, func(it item) bool { return it.record.Ref() == in.Record.Ref() }); i >= 0 {
			p.cursor.Select(i, len(all))
		}
	case page.Settle:
		p.settle(in, s)
	case page.Command:
		return p.command(in, s)
	}
	return nil
}

func (p *Page) command(in page.Command, s page.Snapshot) []page.Effect {
	switch in.Name {
	case "filter":
		p.filter = p.filter.next()
		p.filterCursor = p.filter
		p.cursor.Reset()
		return []page.Effect{page.Status{Text: "Focus filter -> " + p.filter.name()}}
	case "focus_filter_bar":
		p.filterBar = true
		p.filterInside = false
		p.filterCursor = p.filter
		return []page.Effect{page.Status{Text: "Filter bar · enter browse · j/esc leave"}}
	case "leave_filter_bar":
		p.filterBar = false
		p.filterInside = false
		return nil
	case "filter_step":
		if !p.filterInside {
			return nil
		}
		n := len(filterNames)
		p.filterCursor = filter((int(p.filterCursor) + in.N%n + n) % n)
		return []page.Effect{page.Status{Text: "Filter chip -> " + p.filterCursor.name() + " (enter apply · esc back)"}}
	case "esc":
		if p.filterInside {
			p.filterInside = false
			p.filterBar = true
			return []page.Effect{page.Status{Text: "Filter bar · enter browse · esc leave"}}
		}
		if p.filterBar {
			p.filterBar = false
			return []page.Effect{page.Status{Text: "Returned to Focus list"}}
		}
	case "refresh":
		return []page.Effect{page.Run{Action: "summary.refresh"}}
	case "preview":
		return []page.Effect{page.OpenModal{Kind: "summary", Record: p.focused(s)}}
	case "open":
		if p.filterBar && !p.filterInside {
			p.filterInside = true
			p.filterCursor = p.filter
			return []page.Effect{page.Status{Text: "Filter bar inside · h/l pick · enter apply · esc back"}}
		}
		if p.filterInside {
			p.filter = p.filterCursor
			p.filterInside = false
			p.filterBar = false
			p.cursor.Reset()
			return []page.Effect{page.Status{Text: "Focus filter -> " + p.filter.name()}}
		}
		return []page.Effect{page.Follow{Record: p.focused(s)}}
	}
	return nil
}

func (p *Page) focused(s page.Snapshot) domain.Record { return p.Facts(s).Focused }

func (p *Page) settle(in page.Settle, s page.Snapshot) {
	if in.W < minW || in.H < minH {
		return
	}
	all := items(p.filter, s)
	p.cursor.ScrollHeights(len(all), max(1, in.H-listTop-listBottom), func(row int, first bool) int {
		return height(all, row, first)
	})
}

// filter is the row of the filter strip that is on. The zero value shows everything.
type filter int

const (
	showAll filter = iota
	showUnread
	showRead
	showServices
	showIgnored
)

var filterNames = []string{"all", "unread", "read", "services", "ignored"}

func (f filter) name() string { return filterNames[f] }
func (f filter) next() filter { return (f + 1) % filter(len(filterNames)) }

// keeps tells whether a summary report passes the filter.
func (f filter) keeps(read, ignored bool) bool {
	switch f {
	case showIgnored:
		return ignored
	case showUnread:
		return !ignored && !read
	case showRead:
		return !ignored && read
	case showServices:
		return false
	}
	return !ignored
}

// servicesOf are the running services of one pane.
func servicesOf(pane string, s page.Snapshot) []domain.Record {
	if pane == "" {
		return nil
	}
	return slices.DeleteFunc(domain.RunningServices(s.Records("service")), func(r domain.Record) bool {
		return r.StringProp("paneId") != pane
	})
}
