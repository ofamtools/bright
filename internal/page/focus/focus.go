// Package focus is the Focus page: unread status updates, running services and whatever else
// needs a look, with a modal that previews one item. How it looks is in view.json.
package focus

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/mattn/go-runewidth"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var viewJSON []byte

const (
	minW, minH = 20, 10
	maxContent = 112
	listTop    = 5 // lines above the list
	listBottom = 4 // lines below it
	headings   = 4 // lines of a row with its headings
)

type cursorTop int

func (t cursorTop) Top() int { return int(t) }

type Page struct {
	host           *declarative.Host
	filter         filter
	cursor         cursorTop
	filterBar      bool // outer container focus on the filter chip bar
	filterInside   bool // inside the filter chip bar selecting a chip
	filterCursor   filter
	welcomeCard    int  // selected quick-start card (0..3) when workspace is empty
	workspaceEmpty bool // true when the workspace has no Focus items to show
	reports        domain.ReportTurns
	matches        []item
	visible        []item
	criteria       string
	sourceStamp    string
	prompts        recentPrompts
	settings       page.SettingsRead
	countsDate     string
	unreadCount    int
	serviceCount   int
	todayCount     int
	decisionCount  int
	size           int
	pageAt         int
	current        page.Snapshot
	width          int
	height         int
	inset          page.Inset
	ruler          *render.Screen
}

var welcomeCardIDs = []string{"project", "agent", "task", "demo"}

// Specs returns the page and its preview modal, which falls back to the page's focused item.
func Specs() (full, preview page.Spec) {
	p := newPage()
	key := func(name, when, cmd string, n int) page.Key {
		return page.Key{Name: name, Mode: "normal", When: when, Intent: page.Command{Name: cmd, N: n}}
	}
	full = page.Spec{New: func() page.Page { return p }, KeysFirst: true, Keys: []page.Key{
		key("<", "paged", "pager", -1), key(">", "paged", "pager", 1), key("=", "paged", "pager", 0),
		key("f", "", "filter", 0), key("R", "", "refresh", 0), key("space", "focused", "preview", 0), key("enter", "", "open", 0),
		key("k", "atTop && containerFocus && !counting", "focus_filter_bar", 0), key("up", "atTop && containerFocus && !counting", "focus_filter_bar", 0),
		key("j", "inFilterBar", "leave_filter_bar", 0), key("down", "inFilterBar", "leave_filter_bar", 0),
		key("h", "filterInside", "filter_step", -1), key("left", "filterInside", "filter_step", -1),
		key("l", "filterInside", "filter_step", 1), key("right", "filterInside", "filter_step", 1),
		key("h", "welcome", "welcome_step", -1), key("left", "welcome", "welcome_step", -1),
		key("l", "welcome", "welcome_step", 1), key("right", "welcome", "welcome_step", 1),
		key("j", "welcome", "welcome_row", 1), key("down", "welcome", "welcome_row", 1),
		key("k", "welcome && welcomeBottom", "welcome_row", -1), key("up", "welcome && welcomeBottom", "welcome_row", -1),
		key("esc", "inFilterBar", "esc", 0),
	}}
	return full, page.Spec{New: func() page.Page { return &Preview{page: p} }, Keys: previewKeys()}
}

func newPage() *Page {
	p := &Page{}
	p.ensure()
	return p
}

func (p *Page) ensure() {
	if p.ruler == nil {
		p.ruler = render.NewScreen(1, 1)
	}
	if p.host != nil {
		return
	}
	p.host = declarative.New(declarative.Spec{
		View: viewJSON, Arrange: presenter.NewList,
		HeadingLines: 3, Gap: 0, Sticky: true, MinW: minW, MinH: minH, Chrome: 8, Stays: true,
		Stamp: p.stamp, Read: p.read, Do: p.do,
		Painters: map[string]declarative.Painter{"dots": p.drawDots, "inset": p.drawInset},
	})
}

func (p *Page) stamp(s page.Snapshot) string {
	if s == nil {
		return ""
	}
	p.current = s
	p.refreshMatches(s)
	insetRef := p.inset.Target()
	insetH := 0
	if !insetRef.IsZero() {
		insetRoom := max(1, p.height-listTop-listBottom-headings)
		insetH = p.inset.Height(insetRef, p.contentW(), insetRoom)
	}
	// The presenter owns selection. Only inset geometry changes the lines.
	return fmt.Sprintf("%s|%s|%d|%d|%d|%d|%q:%d", p.sourceStamp, p.titlesStamp(s), p.pageAt, p.size, p.width, p.height, insetRef.String(), insetH)
}

func (p *Page) inFilterBar() bool { return p.filterBar || p.filterInside }
func (p *Page) contentW() int     { return max(12, min(maxContent, p.width-8)) }

func (p *Page) Facts(s page.Snapshot) page.Facts {
	p.ensure()
	p.host.Refresh(s)
	f := p.host.Facts(s)
	p.cursor = cursorTop(f.Cursor.ViewTop)
	f.Insets, f.ModeFor = true, "*"
	extra := map[string]string{}
	if p.pageCount() > 1 {
		extra["paged"] = "true"
	}
	if f.HasFocused && !p.inFilterBar() {
		extra["focused"] = "true"
		if f.Focused.Kind == "summary_report" {
			turn, about := p.reports.Newest(page.Version(s, "turn"), f.Focused, s.Records("turn"))
			f.View = view.ReportTitleView(s, turn, about)
		}
	}
	if p.inFilterBar() {
		extra["inFilterBar"], extra["hubFocus"] = "true", "true"
		if p.filterInside {
			extra["filterInside"] = "true"
		} else {
			extra["filterBar"] = "true"
		}
	} else {
		if p.workspaceEmpty {
			extra["welcome"] = "true"
			if p.welcomeCard >= 2 {
				extra["welcomeBottom"] = "true"
			} else {
				extra["atTop"] = "true"
			}
		} else if f.Cursor.At == 0 {
			extra["atTop"] = "true"
		}
		if settingBool(s, "ui.dot_container_focus", true) {
			extra["containerFocus"] = "true"
		}
	}
	if len(extra) > 0 {
		f.Extra = extra
	}
	if p.workspaceEmpty && !p.inFilterBar() {
		f.SetAcross(p.welcomeCard % 2)
	}
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	p.ensure()
	out := p.host.Do(in, s)
	p.cursor = cursorTop(p.host.Facts(s).Cursor.ViewTop)
	return out
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	p.ensure()
	p.width, p.height, p.inset = c.Area.W, c.Area.H, c.Inset
	p.host.Refresh(s)
	p.host.Draw(c, s)
	p.inset = page.Inset{} // it moves the rows of this picture only, and not where the list stands
	p.cursor = cursorTop(p.host.Facts(s).Cursor.ViewTop)
}

func (p *Page) Keep(s page.Snapshot) any {
	p.ensure()
	p.host.Refresh(s)
	return p.host.Keep(s, declarative.Text("filter", p.filter.name()), value.Field{Name: "page", Value: value.IntOf(p.pageAt)})
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	p.ensure()
	var k struct {
		Filter string `json:"filter"`
		Page   int    `json:"page"`
	}
	if page.ReadKept(raw, &k) {
		p.filter = filter(max(0, slices.Index(filterNames, k.Filter)))
		p.filterCursor = p.filter
		p.criteria, p.pageAt = "", k.Page
	}
	p.host.Resume(raw, s)
	p.cursor = cursorTop(p.host.Facts(s).Cursor.ViewTop)
}

func (p *Page) do(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	switch in := in.(type) {
	case page.Settle:
		p.width, p.height = in.W, in.H
	case page.Select, page.JumpRoot:
		p.filterBar, p.filterInside = false, false
	case page.Wheel:
		return nil, true
	case page.Click:
		switch in.Kind {
		case "tab":
			idx := slices.Index(filterNames, in.ID)
			if idx < 0 {
				idx = in.Index
			}
			if idx >= 0 && idx < len(filterNames) {
				p.filter, p.filterCursor, p.filterBar, p.filterInside = filter(idx), filter(idx), false, false
				p.host.Reset()
				return []page.Effect{page.Status{Text: "Focus filter -> " + p.filter.name()}}, true
			}
			return nil, true
		case "region":
			p.filterBar, p.filterInside = in.ID == "filter", false
			if p.filterBar {
				p.filterCursor = p.filter
			}
			return nil, true
		case "action":
			p.filterBar, p.filterInside = false, false
			switch in.ID {
			case "previous":
				return p.pager(page.Command{N: -1}), true
			case "next":
				return p.pager(page.Command{N: 1}), true
			case "pager":
				return p.pager(page.Command{}), true
			}
			if in.ID == "show_all" {
				p.filter, p.filterCursor = showAll, showAll
				p.host.Reset()
				return []page.Effect{page.Status{Text: "Focus filter -> " + p.filter.name()}}, true
			}
			if idx := slices.Index(welcomeCardIDs, in.ID); idx >= 0 {
				p.welcomeCard = idx
				return p.activateWelcome(idx), true
			}
			return nil, true
		case "row", "section":
			p.filterBar, p.filterInside = false, false
			if in.Double {
				p.host.Do(page.Select{Index: in.Index}, s)
				return nil, true
			}
		default:
			return nil, true
		}
	case page.Show:
		p.filterBar, p.filterInside = false, false
		if idx := slices.IndexFunc(p.matches, func(it item) bool { return it.record.Ref() == in.Record.Ref() }); idx >= 0 {
			key := rowKey(p.matches[idx])
			p.turnTo(idx / p.size)
			p.host.Refresh(s)
			p.host.Focus(key)
		}
		return nil, true
	case page.Command:
		return p.command(in, s), true
	}
	return nil, false
}

func (p *Page) command(in page.Command, s page.Snapshot) []page.Effect {
	say := func(t string) []page.Effect { return []page.Effect{page.Status{Text: t}} }
	switch in.Name {
	case "pager":
		return p.pager(in)
	case "filter":
		p.filter = p.filter.next()
		p.filterCursor = p.filter
		p.host.Reset()
		return say("Focus filter -> " + p.filter.name())
	case "focus_filter_bar":
		p.filterBar, p.filterInside, p.filterCursor = true, false, p.filter
		return say("Filter bar · enter browse · j/esc leave")
	case "leave_filter_bar":
		p.filterBar, p.filterInside = false, false
	case "filter_step":
		if !p.filterInside {
			return nil
		}
		n := len(filterNames)
		p.filterCursor = filter((int(p.filterCursor) + in.N%n + n) % n)
		return say("Filter chip -> " + p.filterCursor.name() + " (enter apply · esc back)")
	case "welcome_step":
		if !p.workspaceEmpty || p.inFilterBar() {
			return nil
		}
		if col := p.welcomeCard % 2; in.N < 0 && col > 0 {
			p.welcomeCard--
		} else if in.N > 0 && col < 1 {
			p.welcomeCard++
		}
		return nil
	case "welcome_row":
		if !p.workspaceEmpty || p.inFilterBar() {
			return nil
		}
		if in.N > 0 && p.welcomeCard < 2 {
			p.welcomeCard += 2
		} else if in.N < 0 && p.welcomeCard >= 2 {
			p.welcomeCard -= 2
		}
		return nil
	case "esc":
		if p.filterInside {
			p.filterInside, p.filterBar = false, true
			return say("Filter bar · enter browse · esc leave")
		}
		if p.filterBar {
			p.filterBar = false
			return say("Returned to Focus list")
		}
	case "refresh":
		return []page.Effect{page.Run{Action: "summary.refresh"}}
	case "preview":
		return []page.Effect{page.OpenModal{Kind: "summary", Record: p.Facts(s).Focused}}
	case "open":
		if p.filterBar && !p.filterInside {
			p.filterInside, p.filterCursor = true, p.filter
			return say("Filter bar inside · h/l pick · enter apply · esc back")
		}
		if p.filterInside {
			p.filter, p.filterInside, p.filterBar = p.filterCursor, false, false
			p.host.Reset()
			return say("Focus filter -> " + p.filter.name())
		}
		if p.workspaceEmpty {
			return p.activateWelcome(p.welcomeCard)
		}
		return []page.Effect{page.Follow{Record: p.Facts(s).Focused}}
	}
	return nil
}

func (p *Page) activateWelcome(idx int) []page.Effect {
	switch idx {
	case 0:
		return []page.Effect{page.Bound{Action: "project.create"}}
	case 1:
		return []page.Effect{page.Bound{Action: "pane.spawn"}}
	case 2:
		return []page.Effect{page.Bound{Action: "task.create"}}
	case 3:
		return []page.Effect{page.Status{Text: "Run `mabu --demo` for a populated demo workspace, or `mabu setup sync` to opt in to agent skills and hooks"}}
	}
	return nil
}

func rowKey(it item) string { return it.section + "/" + it.record.Ref().String() }

func greeting(hour int) string {
	if hour < 12 {
		return "Good morning"
	}
	if hour < 17 {
		return "Good afternoon"
	}
	return "Good evening"
}

func sectionTone(section string) string {
	switch {
	case section == input:
		return "amber"
	case section == services:
		return "emerald"
	case strings.HasPrefix(section, reports):
		return "cyan"
	}
	return "blue"
}

func rowKindOf(section string) string {
	switch {
	case section == services:
		return "service"
	case section == input:
		return "question"
	case section == prompts:
		return "prompt"
	case section == tasks:
		return "task"
	case section == panes:
		return "pane"
	case strings.HasPrefix(section, reports):
		return "report"
	}
	return "artifact"
}

func (p *Page) read(s page.Snapshot) declarative.Reading {
	start := p.pageAt * p.size
	p.visible = p.matches[start : start+min(p.size, len(p.matches)-start)]
	all := p.visible
	insetRoom := max(1, p.height-listTop-listBottom-headings)
	out := declarative.Reading{Values: func() []value.Field { return p.pageValues(all, p.current) }}
	for idx, it := range all {
		i, cur := idx, it
		st := startsTask(all, i, i == 0)
		ih := p.inset.Height(cur.record.Ref(), p.contentW(), insetRoom)
		h := 1 + ih
		if st {
			h++
		}
		out.Lines = append(out.Lines, declarative.Line{
			Key: rowKey(cur), Section: cur.section, Heading: true, Height: h, Record: cur.record,
			Values: func() []value.Field { return p.rowValues(cur, st, ih, p.current) },
		})
	}
	return out
}

func (p *Page) pageValues(all []item, s page.Snapshot) []value.Field {
	now := s.Now()
	date := now.Local().Format(domain.DateISO)
	if p.countsDate != date {
		p.countsDate = date
		p.unreadCount = unread(s)
		p.serviceCount = len(domain.RunningServices(s.Records("service")))
		p.decisionCount = 0
		for q := range page.Asks(s) {
			if domain.NeedsAnswer(q) {
				p.decisionCount++
			}
		}
		taskList := slices.Collect(s.Records("task"))
		p.todayCount = len(page.TodayTasks(s, date).Rows(taskList, taskList))
	}
	hint := "f filter · space preview · enter open · U read · D don't care · R refresh · g y Today · g s Sched"
	if p.filterInside {
		hint = "h/l pick · enter apply · esc back"
	} else if p.filterBar {
		hint = "FILTER BAR · enter browse · j/esc leave"
	}
	var words []declarative.Word
	for num, label := range s.Pages() {
		words = append(words,
			declarative.Word{Text: runewidth.Truncate("g"+num+" ", 4, ""), Tone: "accent", Bold: true, Cut: true},
			declarative.Word{Text: runewidth.Truncate(label+"  ", 12, ""), Tone: "dim", Cut: true},
		)
	}
	totalLines := 0
	for i := range all {
		totalLines += height(all, i, i == 0)
	}
	return []value.Field{
		declarative.Text("greeting", greeting(now.Hour())+" · Status Updates"),
		declarative.Text("subtitle", fmt.Sprintf("Mabuchii · %s · %d unread reports · %d running services · %d Today tasks · %d decisions",
			now.Format("Monday, 2 January"), p.unreadCount, p.serviceCount, p.todayCount, p.decisionCount)),
		declarative.Flag("paged", p.pageCount() > 1), declarative.Text("indicator", p.indicator()),
		declarative.Flag("welcome", p.workspaceEmpty),
		declarative.Text("welcomeCard", welcomeCardIDs[p.welcomeCard]),
		declarative.Flag("inFilterBar", p.inFilterBar()), declarative.Flag("filterInside", p.filterInside),
		declarative.Text("activeFilter", p.filter.name()), declarative.Text("fcur", p.filterCursor.name()),
		declarative.Text("tabAll", " All "), declarative.Text("tabUnread", fmt.Sprintf(" Unread (%d) ", p.unreadCount)),
		declarative.Text("tabRead", " Read "), declarative.Text("tabServices", fmt.Sprintf(" Services (%d) ", p.serviceCount)),
		declarative.Text("tabIgnored", " Don't Care "), declarative.Text("filterHint", hint),
		declarative.Flag("quickInFooter", totalLines+3 > max(1, p.height-listTop-listBottom)),
		declarative.Words("quickJump", words...),
	}
}

func (p *Page) rowValues(it item, showTask bool, insetH int, s page.Snapshot) []value.Field {
	rec := it.record
	icon, colName := s.Style(rec.Kind)
	colName, kind := cmp.Or(colName, "dim"), rowKindOf(it.section)
	dotsMin, dotsMax := p.dotsBounds(kind, rec, p.contentW(), s)
	end := page.DrawRightDots(p.ruler, dotsMin, dotsMax, -1, rec, 0, render.Palette{}, s)

	fields := []value.Field{
		declarative.Toned("sectionTitle", it.section, sectionTone(it.section)),
		declarative.Flag("hasTask", rec.Kind == "summary_report"), declarative.Flag("showTask", showTask),
		declarative.Text("taskLabel", "◆ Task: "+it.task), declarative.Text("kind", kind),
		declarative.Flag("starred", s.Starred(rec)), declarative.Toned("icon", icon, colName),
		{Name: "dotsW", Value: value.IntOf(max(0, dotsMax-end))},
		declarative.Flag("hasInset", insetH > 0),
	}
	if insetH > 0 {
		fields = append(fields, declarative.Text("insetSpacer", strings.Repeat("\n", insetH-1)))
	}
	switch kind {
	case "report":
		read := rec.BoolProp("read")
		dot, tag, tagTone := "●", "UNREAD", "amber"
		if read {
			dot, tag, tagTone = "○", "READ", "muted"
		}
		meta := " "
		if m := reportMeta(rec, s); m != "" {
			meta = " " + m + "  "
		}
		turn, about := p.reports.Newest(page.Version(s, "turn"), rec, s.Records("turn"))
		fields = append(fields, declarative.Flag("read", read), declarative.Toned("dot", dot, tagTone),
			declarative.Text("title", cmp.Or(view.ReportTitle(s, rec, turn, about, "focus", nil), rec.Title())),
			declarative.Text("meta", meta), declarative.Toned("tag", tag, tagTone))
	case "service":
		pane := rec.StringProp("paneId")
		fields = append(fields, declarative.Text("owner", cmp.Or(s.PaneTitle(pane), pane, "service")),
			declarative.Text("title", cmp.Or(rec.StringProp("url"), rec.StringProp("command"), rec.Title())))
	case "question":
		fields = append(fields, declarative.Text("owner", cmp.Or(s.TaskTitle(rec.StringProp("taskId")), rec.StringProp("paneId"))),
			declarative.Text("title", rec.Title()))
	case "prompt":
		st := rec.StringProp("status")
		fields = append(fields, declarative.Text("owner", cmp.Or(s.TaskTitle(rec.StringProp("taskId")), s.PaneTitle(rec.StringProp("paneId")), "Unassigned")),
			declarative.Text("title", rec.StringProp("prompt")), declarative.Toned("status", st, cmp.Or(st, "dim")))
	case "task":
		st := rec.StringProp("status")
		fields = append(fields, declarative.Flag("done", st == "done"), declarative.Text("title", rec.Title()), declarative.Toned("status", st, cmp.Or(st, "dim")))
	case "pane":
		about := rec.StringProp("harness")
		if task := s.TaskTitle(rec.StringProp("taskId")); task != "" {
			ti, _ := s.Style("task")
			about = ti + " " + task
		}
		st := rec.StringProp("runStatus")
		fields = append(fields, declarative.Text("title", domain.WaitingMark(rec)+rec.Title()),
			declarative.Text("about", about), declarative.Toned("status", st, cmp.Or(st, "dim")))
	default:
		fields = append(fields, declarative.Toned("kindName", rec.Kind, colName),
			declarative.Text("title", rec.Title()), declarative.Text("task", s.TaskTitle(rec.StringProp("taskId"))))
	}
	return fields
}

func reportMeta(rec domain.Record, s page.Snapshot) string {
	var badges []string
	for _, b := range []struct {
		format string
		n      int
	}{
		{"%dt", rec.IntProp("turnCount")}, {"▤%d", rec.IntProp("docCount")},
		{"↗%d", rec.IntProp("linkCount")}, {"⚡%d svc", max(rec.IntProp("serviceCount"), len(servicesOf(rec.StringProp("paneId"), s)))},
	} {
		if b.n > 0 {
			badges = append(badges, fmt.Sprintf(b.format, b.n))
		}
	}
	return strings.Join(badges, " ")
}

func (p *Page) dotsBounds(kind string, rec domain.Record, w int, s page.Snapshot) (int, int) {
	base := render.StarGutterWidth
	switch kind {
	case "report":
		tagLen := len("UNREAD")
		if rec.BoolProp("read") {
			tagLen = len("READ")
		}
		return base + 13, w - (len(reportMeta(rec, s)) + tagLen + 4)
	case "service":
		return base + 33, w - 24
	case "question":
		return base + 35, w - 19
	case "prompt":
		return base + 37, w - 14
	case "task":
		return base + 13, w - 16
	case "pane":
		return base + 37, w - 16
	}
	return base + 25, w - 21
}

func (p *Page) drawDots(at declarative.Place) {
	if at.Line >= 0 && at.Line < len(p.visible) {
		it := p.visible[at.Line]
		minX, maxX := p.dotsBounds(rowKindOf(it.section), it.record, at.Rect.W, at.Snapshot)
		page.DrawRightDots(at.Canvas.Screen, at.Rect.X+minX, at.Rect.X+maxX, at.Rect.Y, it.record, at.Back, at.Canvas.Palette, at.Snapshot)
	}
}

func (p *Page) drawInset(at declarative.Place) {
	if at.Line >= 0 && at.Line < len(p.visible) && at.Rect.W > 0 && at.Rect.H > 0 {
		at.Canvas.Inset.Draw(p.visible[at.Line].record.Ref(), at.Rect)
	}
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
