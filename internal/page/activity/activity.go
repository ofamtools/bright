// Package activity is the unified chronological Activity & Background History page:
// a reverse-chronological timeline of summary reports, pipeline runs, agent turns,
// and captured signals with category filtering, search, and a right-hand detail preview.
// How it looks is in view.json.
package activity

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/cycles"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/page/refpill"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var viewJSON []byte

// The views that say what Activity shows of a turn: in its row, and in the detail.
const (
	turnLineView = "turn.line"
	turnOpenView = "turn.open"

	minW, minH       = 32, 10
	listChrome       = 7
	splitMinContentW = 92
	rowTitleFrom     = 26 // 2 star + 8 time + 1 + 12 status + 1 + 2 icon
)

// Page holds the strictly encapsulated UI state for the Activity page.
type Page struct {
	host         *declarative.Host
	category     category
	search       *searchbox.Box
	lastW, lastH int
	reports      domain.ReportTurns // the turn that each report on screen is about
	entries      []entry
	ruler        *render.Screen
}

// Spec registers the Activity page and its non-clashing page-local keybindings.
func Spec() page.Spec {
	key := func(name string, in page.Intent) page.Key {
		return page.Key{Name: name, Mode: "normal", EndsCount: true, Intent: in}
	}
	return page.Spec{
		New:    func() page.Page { return newPage() },
		Cycles: cycles.All(cycles.Columns(cycles.Subtab)),
		Keys: []page.Key{
			key("f", page.Command{Name: "filter"}),
			key("r", page.Command{Name: "refresh"}),
			key("R", page.Command{Name: "refresh_all"}),
		},
	}
}

func newPage() *Page {
	p := &Page{}
	p.ensure()
	return p
}

func (p *Page) ensure() {
	if p.search == nil {
		p.search = searchbox.New()
	}
	if p.ruler == nil {
		p.ruler = render.NewScreen(1, 1)
	}
	if p.host != nil {
		return
	}
	p.host = declarative.New(declarative.Spec{
		View: viewJSON, Arrange: presenter.NewList,
		MinW: minW, MinH: minH, Chrome: listChrome, Stays: true,
		Read: p.read, Do: p.do,
		Painters: map[string]declarative.Painter{
			"dots":        p.drawDots,
			"detailDots":  p.drawDetailDots,
			"subagents":   p.drawSubagents,
			"previewBody": p.drawPreviewBody,
		},
	})
}

// Category returns a command that switches directly to category index (0=All..4=Signals).
func Category(index int) page.Command { return page.Command{Name: "category", N: index} }

// WakeAt asks for a redraw while the duration of a running pipeline is on the screen.
func (p *Page) WakeAt() time.Time { p.ensure(); return p.host.WakeAt() }

func (p *Page) searchText() string {
	if p.search == nil {
		return ""
	}
	return p.search.Text()
}

func (p *Page) searchFacts() *page.SearchBox {
	if p.search == nil {
		return &page.SearchBox{}
	}
	return p.search.Facts()
}

func (p *Page) previewWidth(w int) int {
	if cw := w - 6; cw >= splitMinContentW {
		return max(34, min(52, cw*38/100))
	}
	return 0
}

func (p *Page) listWidth(w int) int {
	cw := w - 6
	if pw := p.previewWidth(w); pw > 0 {
		return cw - pw - 3
	}
	return cw
}

// viewsOf are the IDs of the views that draw a row and the detail beside it, "" where no
// view does.
func (p *Page) viewsOf(rec domain.Record, s page.Snapshot) (row, detail string) {
	switch rec.Kind {
	case "turn":
		row = view.ShapedID(s, rec.Kind, "line", turnLineView)
		if p.previewWidth(p.lastW) > 0 {
			detail = view.ShapedID(s, rec.Kind, "open", turnOpenView)
		}
	case "summary_report":
		turn, about := p.reports.Newest(page.Version(s, "turn"), rec, s.Records("turn"))
		row = view.ReportTitleView(s, turn, about)
	}
	return row, detail
}

// titleOf is the title of a row. A report is titled by the newest turn that it is about, as
// that turn's view says it (turn.title); the turn is looked up once per report.
func (p *Page) titleOf(rec domain.Record, s page.Snapshot) string {
	if rec.Kind != "summary_report" {
		return rec.Title()
	}
	turn, about := p.reports.Newest(page.Version(s, "turn"), rec, s.Records("turn"))
	return view.ReportTitle(s, rec, turn, about, "activity", nil)
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	p.ensure()
	extra := map[string]string{"category": p.category.key()}
	if !enabled(s) {
		extra["disabled"] = "true"
		return page.Facts{
			Badge: page.Badge{Text: "≡ Activity (off)", Color: "muted"}, Search: p.searchFacts(), ModeFor: "*",
			Cursor: page.Cursor{Chrome: listChrome, RowHeight: 1, HasViewport: true, InHistory: true}, Extra: extra,
			Guards: map[string]string{"disabled": "true"}, // the binding of enter reads it
		}
	}
	f := p.host.Facts(s)
	f.Badge, f.Search, f.ModeFor, f.Extra = page.Badge{Text: "≡ Activity · " + p.category.label(), Color: "cyan"}, p.searchFacts(), "*", extra
	if f.HasFocused {
		f.Extra["focused"] = "true"
		f.View, f.DetailView = p.viewsOf(f.Focused, s)
	}
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect { p.ensure(); return p.host.Do(in, s) }

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	p.ensure()
	p.lastW, p.lastH = c.Area.W, c.Area.H
	p.host.Draw(c, s)
}

func (p *Page) Keep(s page.Snapshot) any {
	p.ensure()
	own := []value.Field{declarative.Text("category", p.category.key())}
	if q := p.searchText(); q != "" {
		own = append(own, declarative.Text("search", q))
	}
	return p.host.Keep(s, own...)
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	p.ensure()
	var k struct {
		Category string `json:"category"`
		Search   string `json:"search"`
	}
	if page.ReadKept(raw, &k) {
		for c := catAll; c < catCount; c++ {
			if c.key() == k.Category {
				p.category = c
			}
		}
		p.search.Return(k.Search)
	}
	p.host.Resume(raw, s)
}

func (p *Page) do(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	switch in := in.(type) {
	case page.Settle:
		p.lastW, p.lastH = in.W, in.H
	case page.Click:
		switch in.Kind {
		case "tab":
			for c := catAll; c < catCount; c++ {
				if c.key() == in.ID {
					return p.setCategory(int(c)), true
				}
			}
			return p.setCategory(in.Index), true
		case "row":
			if in.Double {
				p.host.Do(page.Select{Index: in.Index}, s)
				return nil, true
			}
		default:
			return nil, true
		}
	case page.Wheel:
		return nil, true
	case page.Column:
		return p.setCategory(int(p.category) + in.Step), true
	case page.Show:
		if !enabled(s) || in.Record.Ref().IsZero() {
			return nil, true
		}
		key := in.Record.Ref().String()
		if !p.host.Focus(key) && p.category != catAll {
			p.category = catAll
			p.host.Reset()
			p.host.Refresh(s)
			p.host.Focus(key)
		}
		return nil, true
	case page.Search:
		if p.search.Do(in) {
			p.host.Reset()
		}
		return nil, true
	case page.Command:
		return p.command(in, s), true
	case page.Finished:
		if in.Err != nil {
			return []page.Effect{page.Status{Text: in.Action + ": " + in.Err.Error(), IsErr: true}}, true
		}
		return nil, true
	}
	return nil, false
}

func (p *Page) setCategory(index int) []page.Effect {
	p.category = wrapCategory(index)
	p.host.Reset()
	return []page.Effect{page.Status{Text: "Activity filter -> " + p.category.label()}}
}

func (p *Page) command(c page.Command, s page.Snapshot) []page.Effect {
	switch c.Name {
	case "step_category":
		return p.setCategory(int(p.category) + c.N)
	case "filter":
		return p.setCategory(int(p.category) + 1)
	case "category":
		return p.setCategory(c.N)
	case "refresh":
		return p.refreshFocused(s)
	case "refresh_all":
		return []page.Effect{page.Run{Action: "summary.refresh"}}
	}
	return nil
}

func (p *Page) refreshFocused(s page.Snapshot) []page.Effect {
	if !enabled(s) {
		return []page.Effect{page.Status{Text: "Activity page disabled (setting:ui.activity_page=false)"}}
	}
	i, ok := p.host.Current()
	if !ok {
		return []page.Effect{page.Run{Action: "summary.refresh"}}
	}
	rec := p.host.Record(i)
	switch rec.Kind {
	case "run":
		if pipeID := rec.StringProp("pipelineId"); pipeID != "" {
			args := map[string]any{"id": pipeID}
			if taskID := rec.StringProp("taskId"); taskID != "" {
				args["taskId"] = taskID
			}
			return []page.Effect{page.Run{Action: "pipeline.run", Args: args}}
		}
	case "summary_report", "turn":
		if paneID := rec.StringProp("paneId"); paneID != "" {
			return []page.Effect{page.Run{Action: "summary.refresh", Args: map[string]any{"paneId": paneID}}}
		}
	}
	return []page.Effect{page.Run{Action: "summary.refresh"}}
}

func (p *Page) read(s page.Snapshot) declarative.Reading {
	if !enabled(s) {
		p.entries = nil
		return declarative.Reading{Values: func() []value.Field { return []value.Field{declarative.Flag("disabled", true)} }}
	}
	tl := collectTitled(s, p.category, p.searchText(), func(rec domain.Record) string { return p.titleOf(rec, s) })
	p.entries = tl.entries
	out := declarative.Reading{Values: func() []value.Field { return p.pageValues(tl) }}
	for idx, e := range tl.entries {
		if e.rec.Kind == "run" && s.Run(e.rec).Ticking {
			out.Wake = s.Now().Add(time.Second)
		}
		i, ent := idx, e
		out.Lines = append(out.Lines, declarative.Line{
			Key: ent.rec.Ref().String(), Section: entryDay(ent), Record: ent.rec,
			Values: func() []value.Field { return p.rowValues(i, ent, s) },
		})
	}
	return out
}

func (p *Page) pageValues(tl timeline) []value.Field {
	summary := fmt.Sprintf("  %d events", tl.counts[catAll])
	if tl.running > 0 {
		summary += fmt.Sprintf(" · %d active", tl.running)
	}
	if tl.failed > 0 {
		summary += fmt.Sprintf(" · %d failed", tl.failed)
	}
	q := strings.TrimSpace(p.searchText())
	emptyMsg := "No activity recorded yet. Summary reports, runs, turns, and signals appear here newest-first. Press r to refresh."
	if q != "" {
		emptyMsg = fmt.Sprintf("No %s activity matches %q — press esc to clear search or f to switch category.", strings.ToLower(p.category.label()), q)
	} else if p.category != catAll {
		emptyMsg = fmt.Sprintf("No %s activity yet — press f/tab for All activity or r to refresh.", p.category.label())
	}
	tab := func(name string, c category) value.Field {
		return declarative.Text(name, fmt.Sprintf(" %s (%d) ", c.label(), tl.counts[c]))
	}
	return []value.Field{
		declarative.Flag("disabled", false), declarative.Text("cat", p.category.key()), declarative.Text("summary", summary),
		declarative.Flag("searching", q != ""), declarative.Text("filterBadge", " "+page.JoinHints("FILTER: "+q, page.Hint("clear", "esc"))+" "),
		declarative.Text("emptyMsg", emptyMsg),
		tab("tabAll", catAll), tab("tabSummaries", catSummaries), tab("tabTurns", catTurns), tab("tabRuns", catRuns), tab("tabSignals", catSignals),
	}
}

func (p *Page) rowValues(idx int, e entry, s page.Snapshot) []value.Field {
	icon, colName := s.Style(e.rec.Kind)
	icon, colName = cmp.Or(icon, "◆"), cmp.Or(colName, "dim")
	lw := max(rowTitleFrom+16, p.listWidth(p.lastW))
	end := page.DrawRightDots(p.ruler, rowTitleFrom+12, lw, -1, e.rec, 0, render.Palette{}, s)
	title := p.titleOf(e.rec, s)

	fields := []value.Field{
		declarative.Flag("odd", idx%2 == 1), declarative.Flag("starred", s.Starred(e.rec)),
		declarative.Text("when", formatRelative(e.at, s.Now())),
		declarative.Toned("status", statusGlyph(e.status)+" "+e.status, e.statusColor),
		declarative.Toned("icon", icon, colName), declarative.Text("title", title), declarative.Text("summary", e.summary),
		declarative.Flag("showSummary", e.summary != "" && end-rowTitleFrom >= 46),
		{Name: "dotsW", Value: value.IntOf(max(0, lw-end))},
		declarative.Toned("kindLabel", strings.ToUpper(strings.ReplaceAll(e.rec.Kind, "_", " ")), colName),
		declarative.Text("statusBadge", " "+e.status+" "), declarative.Text("statusTone", e.statusColor),
	}
	if pw := p.previewWidth(p.lastW) - 4; pw >= 12 {
		if tLines := render.Wrap(title, pw); len(tLines) > 0 {
			fields = append(fields, declarative.Text("previewTitle1", tLines[0]))
			if len(tLines) > 1 {
				fields = append(fields, declarative.Text("previewTitle2", tLines[1]))
			}
		}
		fields = append(fields, declarative.Flag("hasSubagents", dotstrip.SubagentRows(page.PaneOf(e.rec), s) > 0))
		if n := dotstrip.RecordRows(e.rec, s); n > 0 {
			fields = append(fields, declarative.Flag("hasDetailDots", true), declarative.Text("dotsPad", dotstrip.PadLines(n)))
		}
		for i, mr := range entryMeta(e, s) {
			if i > 10 {
				break
			}
			fields = append(fields,
				declarative.Text(fmt.Sprintf("m%dk", i), mr.label),
				declarative.Toned(fmt.Sprintf("m%dv", i), mr.value, cmp.Or(mr.color, "dim")),
				declarative.Flag(fmt.Sprintf("m%db", i), mr.color != ""),
			)
		}
	}
	return fields
}

func (p *Page) drawDots(at declarative.Place) {
	if at.Line >= 0 && at.Line < len(p.entries) {
		page.DrawRightDots(at.Canvas.Screen, at.Rect.X+rowTitleFrom+12, at.Rect.X+at.Rect.W, at.Rect.Y, p.host.Record(at.Line), at.Back, at.Canvas.Palette, at.Snapshot)
	}
}

func (p *Page) drawSubagents(at declarative.Place) {
	if at.Line >= 0 && at.Line < len(p.entries) {
		dotstrip.DrawSubagents(at.Canvas.Screen, at.Rect.X, at.Rect.Y, at.Rect.W, page.PaneOf(p.host.Record(at.Line)), at.Back, at.Canvas.Palette, at.Snapshot)
	}
}

func (p *Page) drawDetailDots(at declarative.Place) {
	if at.Line >= 0 && at.Line < len(p.entries) && at.Clip.W > 0 && at.Clip.H > 0 {
		dotstrip.DrawRecordIn(at.Canvas.Screen, at.Clip, p.host.Record(at.Line), at.Back, at.Canvas.Palette, at.Snapshot)
	}
}

func (p *Page) drawPreviewBody(at declarative.Place) {
	if at.Line < 0 || at.Line >= len(p.entries) || at.Rect.W < 8 || at.Rect.H < 1 {
		return
	}
	pal, pills := at.Canvas.Palette, refpill.For(at.Snapshot)
	lines := view.Rich(at.Snapshot, pills, entryPreviewText(p.entries[at.Line], at.Snapshot), at.Rect.W)
	for i := 0; i < at.Rect.H && i < len(lines); i++ {
		more := ""
		if i == at.Rect.H-1 && len(lines) > at.Rect.H {
			more = fmt.Sprintf(" (+%d more)", len(lines)-at.Rect.H)
		}
		end := lines[i].Draw(at.Canvas.Screen, at.Rect.X, at.Rect.Y+i, at.Rect.W-len(more), pills, refpill.Look{FG: pal.TextDim, BG: at.Back, Cut: true}, pal)
		if more != "" {
			at.Canvas.Screen.DrawTruncated(end, at.Rect.Y+i, at.Rect.X+at.Rect.W-end, more, pal.Muted, at.Back, 0)
		}
	}
}
