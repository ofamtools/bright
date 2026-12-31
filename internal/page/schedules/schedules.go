// Package schedules is the Schedules page: the configured schedules, and everything that is
// running in the background. How it looks is in view.json.
package schedules

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var view []byte

type Page struct {
	host  *declarative.Host
	width int            // of the page that is drawn
	ruler *render.Screen // measures the dots of a row
}

// Spec registers the page.
func Spec() page.Spec {
	return page.Spec{New: func() page.Page { return newPage() }}
}

func newPage() *Page {
	p := &Page{ruler: render.NewScreen(1, 1)}
	p.host = declarative.New(declarative.Spec{
		View: view, Arrange: presenter.NewList, HeadingLines: 2, Gap: 1, Sticky: true, MinW: 24, MinH: 10, Chrome: 8, Stays: true,
		Read: p.read, Do: p.do,
		Painters: map[string]declarative.Painter{"dots": func(at declarative.Place) {
			rec := p.host.Record(at.Line)
			page.DrawRightDots(at.Canvas.Screen, at.Rect.X+dotsFrom, at.Rect.X+at.Rect.W, at.Rect.Y, rec, at.Back, at.Canvas.Palette, at.Snapshot)
		}},
	})
	return p
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	f := p.host.Facts(s)
	f.NewKind = "schedule"
	f.ModeFor = "*"
	return f
}
func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect { return p.host.Do(in, s) }
func (p *Page) Keep(s page.Snapshot) any                         { return p.host.Keep(s) }
func (p *Page) Resume(raw json.RawMessage, s page.Snapshot)      { p.host.Resume(raw, s) }

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	p.width = c.Area.W - 6
	p.host.Draw(c, s)
}

func (p *Page) do(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	switch in := in.(type) {
	case page.Reveal:
		p.host.Focus(in.Record.Ref().String())
	case page.Command: // "edit"
		if in.Name == "open" {
			return nil, true // two clicks do no more than one
		}
		return []page.Effect{page.Form{Record: p.host.Facts(s).Focused}}, true
	case page.Click:
		return nil, in.Kind != "row" && in.Kind != "section"
	case page.Wheel:
		return nil, true
	}
	return nil, false
}

func records(s page.Snapshot) []domain.Record {
	out := slices.Collect(s.Records("schedule"))
	if s.Flag(domain.SchedulesShowServicesSetting, false) {
		out = append(out, domain.RunningServices(s.Records("service"))...)
	}
	var followed []string
	known := false
	if f, ok := s.(page.RunFollower); ok {
		followed, known = f.FollowedRuns()
	}
	for r := range s.Records("run") {
		if known && domain.RunLeftBehind(r, slices.Contains(followed, r.ID), s.Now()) {
			continue // Pipelines lists it under "needs you"
		}
		if st := r.StringProp("status"); st == "running" || st == "needs_input" {
			out = append(out, r)
		}
	}
	for r := range s.Records("pomodoro") {
		if st := r.StringProp("state"); st == "focus" || st == "break" || st == "paused" {
			out = append(out, r)
		}
	}
	return out
}

func visibleRecords(s page.Snapshot) []domain.Record {
	all := records(s)
	query := ""
	if s != nil {
		query = strings.TrimSpace(s.Search())
	}
	if query == "" {
		return all
	}
	match := domain.CompileFilterMode(searchbox.Mode(s, "*"), query)
	if match.IsEmpty() {
		return all
	}
	return slices.DeleteFunc(all, func(rec domain.Record) bool {
		return !matchesRecord(s, rec, match, query)
	})
}

func matchesRecord(s page.Snapshot, rec domain.Record, match domain.FilterMatcher, query string) bool {
	return searchbox.Matches(match, query,
		rec.Title(), rec.ID, rec.Kind, detail(rec, s),
		rec.StringProp("action"), rec.StringProp("atTime"),
		rec.StringProp("status"), rec.StringProp("lastStatus"),
		rec.StringProp("url"), rec.StringProp("command"),
		s.PaneTitle(rec.StringProp("paneId")),
		rec.StringProp("currentStep"), rec.StringProp("summary"), rec.StringProp("state"),
	)
}

func (p *Page) Found(s page.Snapshot, match domain.FilterMatcher) ([]int, bool) {
	query := ""
	if s != nil {
		query = strings.TrimSpace(s.Search())
	}
	var rows []int
	for i, rec := range visibleRecords(s) {
		if matchesRecord(s, rec, match, query) {
			rows = append(rows, i)
		}
	}
	return rows, true
}

func (p *Page) read(s page.Snapshot) declarative.Reading {
	query := ""
	if s != nil {
		query = strings.TrimSpace(s.Search())
	}
	out := declarative.Reading{Values: func() []value.Field {
		return []value.Field{
			declarative.Text("counts", counts(s)),
			declarative.Flag("searching", query != ""),
			declarative.Text("emptySearch", fmt.Sprintf("No schedules or background jobs match %q.", query)),
		}
	}}
	for _, rec := range visibleRecords(s) {
		out.Lines = append(out.Lines, declarative.Line{
			Key: rec.Ref().String(), Section: rec.Kind, Heading: true, Record: rec,
			Values: func() []value.Field { return p.values(rec, s) },
		})
	}
	return out
}

func counts(s page.Snapshot) string {
	enabled, all, panes := 0, 0, 0
	for sc := range s.Records("schedule") {
		all++
		if sc.BoolProp("enabled") {
			enabled++
		}
	}
	for pane := range s.LivePanes() {
		if pane.BoolProp("alive") {
			panes++
		}
	}
	svc := ""
	if s.Flag(domain.SchedulesShowServicesSetting, false) {
		svc = fmt.Sprintf(" · %d running services", len(domain.RunningServices(s.Records("service"))))
	}
	return page.JoinHints(
		fmt.Sprintf("%d/%d schedules active%s", enabled, all, svc),
		fmt.Sprintf("%d live panes", panes),
		page.Hint("toggle", page.ActionKeyIn(s, "schedule.toggle", "minor.schedule", "space")),
		page.Hint("run now", page.ActionKeyIn(s, "schedule.run_now", "minor.schedule", "r")),
		page.Hint("new", page.ActionKey(s, "record.create", "n")),
		page.Hint("edit", page.CommandKey(s, "schedules", "edit", 0, "enter")),
	)
}

var names = map[string]value.Field{
	"schedule": declarative.Toned("name", "CONFIGURED SCHEDULES", "cyan"),
	"service":  declarative.Toned("name", "RUNNING BACKGROUND SERVICES", "emerald"),
	"run":      declarative.Toned("name", "ACTIVE PIPELINE RUNS", "amber"),
	"pomodoro": declarative.Toned("name", "ACTIVE TIMERS", "violet"),
}

// dotsFrom is the first cell of a row that its dots may take.
const dotsFrom = 42

func (p *Page) values(rec domain.Record, s page.Snapshot) []value.Field {
	icon, tone := s.Style(rec.Kind)
	end := page.DrawRightDots(p.ruler, dotsFrom, p.width, -1, rec, 0, render.Palette{}, s)
	return []value.Field{
		names[rec.Kind], declarative.Text("title", rec.Title()), declarative.Toned("icon", icon, cmp.Or(tone, "dim")), declarative.Text("detail", detail(rec, s)),
		declarative.Flag("starred", s.Starred(rec)), {Name: "dotsW", Value: value.IntOf(p.width - end)},
	}
}

func detail(rec domain.Record, s page.Snapshot) string {
	switch rec.Kind {
	case "schedule":
		en := "OFF"
		if rec.BoolProp("enabled") {
			en = "ON"
		}
		cadence := fmt.Sprintf("every %ds", rec.IntProp("everySeconds"))
		if at := strings.TrimSpace(rec.StringProp("atTime")); at != "" {
			cadence = "daily at " + at
		}
		return fmt.Sprintf("[%s] %s · %s · runs=%d · last=%s",
			en, cadence, rec.StringProp("action"), rec.IntProp("runCount"), cmp.Or(rec.StringProp("lastStatus"), "idle"))
	case "service":
		return page.JoinHints(
			fmt.Sprintf("[%s] %s", strings.ToUpper(rec.StringProp("status")), cmp.Or(rec.StringProp("url"), rec.StringProp("command"))),
			"pane="+s.PaneTitle(rec.StringProp("paneId")),
			page.Hint("open", page.ActionKeyIn(s, "service.open", "minor.service", "o")),
			page.Hint("stop", page.ActionKeyIn(s, "service.stop", "minor.service", "x")),
			page.Hint("ask", page.ActionKeyIn(s, "service.ask_stop", "minor.service", "X")),
		)
	case "run":
		return fmt.Sprintf("[%s] step=%s · %s", rec.StringProp("status"), rec.StringProp("currentStep"), rec.StringProp("summary"))
	}
	rem := rec.IntProp("remainingSec")
	return fmt.Sprintf("[%s] %02d:%02d remaining", strings.ToUpper(rec.StringProp("state")), rem/60, rem%60)
}
