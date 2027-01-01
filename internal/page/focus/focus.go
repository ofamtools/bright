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
	"ofam.dev/mabuchii/internal/page/dotstrip"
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
	projection     string
	pending        chan *Page
	generation     uint64
	shownPage      int
	requested      int
	reset          bool
	swapping       bool
	show           domain.Ref
	resume         json.RawMessage
	lines          []declarative.Line
	dots           []declarative.Painter
	views          []string
	dotNouns       []string
	dotVersion     int64
	prompts        recentPrompts
	settings       page.SettingsRead
	totalLines     int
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

// Specs returns the page and its preview modal, which falls back to the page's focused item. The keys
// here are those that the nouns of its rows have too. The others (including enter) are in minor.page.focus.
func Specs() (full, preview page.Spec) {
	p := newPage()
	full = page.Spec{New: func() page.Page { return p }, Keys: []page.Key{
		{Name: "<", Mode: "normal", When: "paged", Intent: page.Command{Name: "pager", N: -1}},
		{Name: ">", Mode: "normal", When: "paged", Intent: page.Command{Name: "pager", N: 1}},
		{Name: "f", Mode: "normal", Intent: page.Command{Name: "filter"}},
		{Name: "R", Mode: "normal", Intent: page.Command{Name: "refresh"}},
		{Name: "space", Mode: "normal", When: "focused", Intent: page.Command{Name: "preview"}},
	}}
	return full, page.Spec{New: func() page.Page { return &Preview{page: p} }, Keys: previewKeys()}
}

func newPage() *Page {
	p := &Page{}
	p.ensure()
	return p
}

func (p *Page) ensure() {
	if p.host != nil {
		return
	}
	p.host = declarative.New(declarative.Spec{
		View: viewJSON, Arrange: presenter.NewList,
		HeadingLines: 3, Gap: 0, Sticky: true, MinW: minW, MinH: minH, Chrome: 8, Stays: true,
		Stamp: p.stamp, Read: p.read, Do: p.do,
		Painters: map[string]declarative.Painter{"dots": p.drawDots, "inset": p.drawInset, "subagents": p.drawSubagents},
	})
}

func (p *Page) stamp(s page.Snapshot) string {
	if s == nil {
		return ""
	}
	p.current = s
	p.refreshProjection(s)
	insetRef := p.inset.Target()
	insetH := 0
	if !insetRef.IsZero() {
		insetRoom := max(1, p.height-listTop-listBottom-headings)
		insetH = p.inset.Height(insetRef, p.contentW(), insetRoom)
	}
	// The presenter owns selection. Only inset geometry changes the lines.
	return fmt.Sprintf("%d|%q:%d", p.generation, insetRef.String(), insetH)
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
		if i, ok := p.host.Current(); ok {
			f.View = p.views[i]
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
	f.Guards = map[string]string{}
	for _, name := range []string{"paged", "inFilterBar", "filterInside", "welcome", "welcomeBottom"} {
		if extra[name] != "" {
			f.Guards[name] = extra[name]
		}
	}
	if extra["atTop"] == "true" && extra["containerFocus"] == "true" {
		f.Guards["filterBarAbove"] = "true"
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
	if size, ok := in.(page.Settle); ok {
		p.width, p.height = size.W, size.H
		p.swap(s)
	}
	out := p.host.Do(in, s)
	p.restore(s)
	p.cursor = cursorTop(p.host.Facts(s).Cursor.ViewTop)
	return out
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	p.ensure()
	p.width, p.height, p.inset = c.Area.W, c.Area.H, c.Inset
	p.swap(s)
	p.host.Draw(c, s)
	p.inset = page.Inset{} // it moves the rows of this picture only, and not where the list stands
	p.cursor = cursorTop(p.host.Facts(s).Cursor.ViewTop)
}

func (p *Page) Keep(s page.Snapshot) any {
	p.ensure()
	if p.resume != nil {
		return slices.Clone(p.resume)
	}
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
	p.resume = slices.Clone(raw)
	p.host.Refresh(s)
	p.restore(s)
	p.cursor = cursorTop(p.host.Facts(s).Cursor.ViewTop)
}

func (p *Page) do(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	switch in := in.(type) {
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
				p.reset = true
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
				p.reset = true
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
		p.show = in.Record.Ref()
		p.restore(s)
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
	case "pick_page":
		return p.pager(page.Command{})
	case "filter":
		p.filter = p.filter.next()
		p.filterCursor = p.filter
		p.reset = true
		return say("Focus filter -> " + p.filter.name())
	case "focus_filter_bar":
		if in.N > 0 { // 3k is a motion, and it is at the top already
			return nil
		}
		p.filterBar, p.filterInside, p.filterCursor = true, false, p.filter
		return say(page.JoinHints("Filter bar",
			page.Hint("browse", page.CommandKey(s, "focus", "open", 0, "enter")),
			page.Hint("leave", page.CommandKey(s, "focus", "leave_filter_bar", 0, "j"), "esc")))
	case "leave_filter_bar":
		p.filterBar, p.filterInside = false, false
	case "filter_step":
		if !p.filterInside {
			return nil
		}
		n := len(filterNames)
		p.filterCursor = filter((int(p.filterCursor) + in.N%n + n) % n)
		return say("Filter chip -> " + p.filterCursor.name() + parens(page.JoinHints(
			page.Hint("apply", page.CommandKey(s, "focus", "open", 0, "enter")),
			page.Hint("back", "esc"))))
	case "welcome_step", "grid_left", "grid_right":
		if !p.workspaceEmpty || p.inFilterBar() {
			return nil
		}
		step := in.N
		if in.Name == "grid_left" {
			step = -1
		} else if in.Name == "grid_right" {
			step = 1
		}
		if col := p.welcomeCard % 2; step < 0 && col > 0 {
			p.welcomeCard--
		} else if step > 0 && col < 1 {
			p.welcomeCard++
		}
		return nil
	case "welcome_row", "grid_up", "grid_down":
		if !p.workspaceEmpty || p.inFilterBar() {
			return nil
		}
		step := in.N
		if in.Name == "grid_up" {
			step = -1
		} else if in.Name == "grid_down" {
			step = 1
		}
		if step > 0 && p.welcomeCard < 2 {
			p.welcomeCard += 2
		} else if step < 0 && p.welcomeCard >= 2 {
			p.welcomeCard -= 2
		}
		return nil
	case "esc":
		if p.filterInside {
			p.filterInside, p.filterBar = false, true
			return say(page.JoinHints("Filter bar",
				page.Hint("browse", page.CommandKey(s, "focus", "open", 0, "enter")),
				page.Hint("leave", "esc")))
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
			return say(page.JoinHints("Filter bar inside",
				page.Hint("pick", page.CommandKey(s, "focus", "filter_step", -1, "h"), page.CommandKey(s, "focus", "filter_step", 1, "l")),
				page.Hint("apply", page.CommandKey(s, "focus", "open", 0, "enter")),
				page.Hint("back", "esc")))
		}
		if p.filterInside {
			p.filter, p.filterInside, p.filterBar = p.filterCursor, false, false
			p.reset = true
			return say("Focus filter -> " + p.filter.name())
		}
		if p.workspaceEmpty {
			return p.activateWelcome(p.welcomeCard)
		}
		return []page.Effect{page.Open{Ref: p.Facts(s).Focused.Ref()}}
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

func (p *Page) read(_ page.Snapshot) declarative.Reading {
	out := declarative.Reading{Values: func() []value.Field { return p.pageValues(p.current) }, Lines: p.lines}
	if ref := p.inset.Target(); !ref.IsZero() {
		room := max(1, p.height-listTop-listBottom-headings)
		for i, line := range p.lines {
			if line.Record.Ref() != ref {
				continue
			}
			if h := p.inset.Height(ref, p.contentW(), room); h > 0 {
				out.Lines = slices.Clone(p.lines)
				out.Lines[i].Height += h
				fields := append(slices.Clone(line.Values()), declarative.Flag("hasInset", true), declarative.Text("insetSpacer", strings.Repeat("\n", h-1)))
				out.Lines[i].Values = func() []value.Field { return fields }
			}
			break
		}
	}
	return out
}

func (p *Page) count(s page.Snapshot) {
	date := s.Now().Local().Format(domain.DateISO)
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

func (p *Page) pageValues(s page.Snapshot) []value.Field {
	now := s.Now()
	fkey := func(cmd string, step int, fb string) string {
		return page.CommandKey(s, "focus", cmd, step, fb)
	}
	open := fkey("open", 0, "enter")
	hint := page.JoinHints(
		page.Hint("filter", fkey("filter", 0, "f")),
		page.Hint("preview", fkey("preview", 0, "space")),
		page.Hint("open", open),
		page.Hint("read", page.ActionKeyIn(s, "summary.toggle_read", "minor.summary_report", "U")),
		page.Hint("don't care", page.ActionKeyIn(s, "summary.dont_care", "minor.summary_report", "D")),
		page.Hint("refresh", fkey("refresh", 0, "R")),
		page.Hint("Today", page.ActionKey(s, "today.open_page", "g y")),
		page.Hint("Sched", page.ActionKey(s, "ui.page.schedules", "g s")),
	)
	if p.filterInside {
		hint = page.JoinHints(
			page.Hint("pick", fkey("filter_step", -1, "h"), fkey("filter_step", 1, "l")),
			page.Hint("apply", open),
			page.Hint("back", "esc"),
		)
	} else if p.filterBar {
		hint = page.JoinHints("FILTER BAR",
			page.Hint("browse", open),
			page.Hint("leave", fkey("leave_filter_bar", 0, "j"), "esc"),
		)
	}
	var words []declarative.Word
	for num, label := range s.Pages() {
		words = append(words,
			declarative.Word{Text: runewidth.Truncate("g"+num+" ", 4, ""), Tone: "accent", Bold: true, Cut: true},
			declarative.Word{Text: runewidth.Truncate(label+"  ", 12, ""), Tone: "dim", Cut: true},
		)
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
		declarative.Flag("quickInFooter", p.totalLines+3 > max(1, p.height-listTop-listBottom)),
		declarative.Words("quickJump", words...),
	}
}

func (p *Page) rowValues(it item, showTask bool, s page.Snapshot) []value.Field {
	rec := it.record
	icon, colName := s.Style(rec.Kind)
	colName, kind := cmp.Or(colName, "dim"), rowKindOf(it.section)
	dotsMin, dotsMax := p.dotsBounds(kind, rec, p.contentW(), s)
	dots, opts := s.Dots(rec)
	p.dots = append(p.dots, paintDots(rec, dotsMin, p.contentW()-dotsMax, dots, opts))
	strip := dotSnapshot{dots: dots, opts: opts}
	nameX := 4 // the column of the pane's name: behind the star and the icon
	if kind == "pane" {
		nameX = 5
	}
	end := page.DrawRightDots(p.ruler, dotsMin, dotsMax, -1, rec, 0, render.Palette{}, strip)

	fields := []value.Field{
		declarative.Toned("sectionTitle", it.section, sectionTone(it.section)),
		declarative.Flag("hasTask", rec.Kind == "summary_report"), declarative.Flag("showTask", showTask),
		declarative.Text("taskLabel", "◆ Task: "+it.task), declarative.Text("kind", kind),
		declarative.Flag("starred", s.Starred(rec)), declarative.Toned("icon", icon, colName),
		{Name: "dotsW", Value: value.IntOf(max(0, dotsMax-end))},
		declarative.Flag("hasSubagents", subagentRows(it, s) > 0), {Name: "nameX", Value: value.IntOf(nameX)},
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
		p.views[len(p.lines)] = view.ReportTitleView(s, turn, about)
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
		p.dots[at.Line](at)
	}
}

// subagentRows is the height of the line of subagents of a row: a live pane and a recent prompt
// have it.
func subagentRows(it item, s page.Snapshot) int {
	if kind := rowKindOf(it.section); kind != "pane" && kind != "prompt" {
		return 0
	}
	return dotstrip.SubagentRows(it.record, s)
}

// drawSubagents paints the marks below the name of a row. The rows are made by a worker, so the
// marks are read while they are painted.
func (p *Page) drawSubagents(at declarative.Place) {
	if at.Line >= 0 && at.Line < len(p.visible) {
		dotstrip.DrawSubagents(at.Canvas.Screen, at.Rect.X, at.Rect.Y, at.Rect.W, p.visible[at.Line].record, at.Back, at.Canvas.Palette, at.Snapshot)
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
