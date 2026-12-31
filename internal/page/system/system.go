// Package system is the System page: what uses the processor, the memory and the disk, and how
// safe it is to stop or free each of them. How it looks is in view.json.
package system

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/cycles"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"

	"github.com/mattn/go-runewidth"
)

//go:embed view.json
var view []byte

const (
	sideParts = "parts"
	sideRows  = "rows"
)

var (
	parts             = []string{domain.PartCPU, domain.PartMemory, domain.PartDisk}
	text, toned, flag = declarative.Text, declarative.Toned, declarative.Flag
)

func pick[T any](b bool, t, f T) T {
	if b {
		return t
	}
	return f
}

type flatRow struct {
	row      domain.SystemRow
	depth    int
	parentID string
}

// Page keeps the chosen part, per-part cursor IDs, filter flag, and declarative host.
type Page struct {
	host                          *declarative.Host
	view                          domain.SystemView
	loaded, tabbed, live, canOnly bool
	err, side                     string
	part                          int
	at                            [3]string
	rows                          []flatRow
	held                          json.RawMessage // where it was before an update, until there are rows
}

// Spec registers the page. Its keys are in minor.page.system; tab/backtab run via minor.trait.split.
func Spec() page.Spec {
	return page.Spec{
		New:    func() page.Page { return newPage() },
		Cycles: cycles.All(cycles.Pair(cycles.Split, "", "side", "side")),
	}
}

func newPage() *Page {
	p := &Page{side: sideRows}
	p.host = declarative.New(declarative.Spec{
		View: view, Arrange: presenter.NewOutline, Outline: presenter.OutlineRules{Closed: true},
		MinW: 40, MinH: 14, Chrome: 11, Margin: true, Read: p.read, Do: p.do, Moved: p.remember,
	})
	return p
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect { return p.host.Do(in, s) }
func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	p.tabbed, p.live = c.Tabbed, c.Live
	p.host.Draw(c, s)
}
func (p *Page) Facts(s page.Snapshot) page.Facts {
	extra := map[string]string{"side": p.side, "part": parts[p.part], "loaded": pick(p.loaded, "true", ""), "canOnly": pick(p.canOnly, "true", "")}
	guards := map[string]string{"side": p.side}
	if p.side == sideRows {
		extra["nestedNav"] = "true" // esc goes back to the parts
	}
	if p.side == sideParts {
		if r, ok := p.current(); ok {
			extra["row"], extra["safety"] = r.row.ID, r.row.Safety
		}
		return page.Facts{
			ModeFor: "*", Extra: extra, Guards: guards, Badge: page.Badge{Text: "System", Color: "sky"},
			Cursor: page.Cursor{At: p.part, Size: len(parts), RowHeight: 1, Chrome: 1, InHistory: true},
			About:  p.aboutPart(s),
		}
	}
	f := p.host.Facts(s)
	if r, ok := p.current(); ok {
		extra["row"], extra["safety"] = r.row.ID, r.row.Safety
		if rec, found := sourceRecord(r.row, s); found {
			f.Focused, f.HasFocused = rec, true
		} else {
			f.Focused, f.HasFocused = domain.Record{}, false
			f.About = p.aboutRow(r.row, s)
		}
	} else {
		f.Focused, f.HasFocused = domain.Record{}, false
		f.About = p.aboutEmpty(s)
	}
	f.ModeFor, f.Extra, f.Guards, f.Badge, f.Cursor.HasViewport = "*", extra, guards, page.Badge{Text: "System", Color: "sky"}, f.Cursor.Size > 0
	return f
}
func (p *Page) Keep(s page.Snapshot) any {
	p.remember()
	return p.host.Keep(s, text("side", p.side), text("part", parts[p.part]),
		value.Field{Name: "rows", Value: value.ObjectOf(text(parts[0], p.at[0]), text(parts[1], p.at[1]), text(parts[2], p.at[2]))}, flag("canOnly", p.canOnly))
}
func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k struct {
		Side, Part string
		Rows       map[string]string
		CanOnly    bool
	}
	if !page.ReadKept(raw, &k) {
		return
	}
	if k.Side == sideParts || k.Side == sideRows {
		p.side = k.Side
	}
	p.part, p.canOnly = max(0, slices.Index(parts, k.Part)), k.CanOnly
	for i := range p.at {
		p.at[i] = k.Rows[parts[i]]
	}
	p.held = slices.Clone(raw)
	p.goBack(s)
	if !p.loaded {
		p.held = slices.Clone(raw) // the rows are not here yet, only what was open is back
	}
}

// goBack puts the cursor on the row that the part had it on. Reading the rows moves the cursor, which
// remember notes, so that the row is taken first.
func (p *Page) goBack(s page.Snapshot) {
	want := p.at[p.part]
	if p.held != nil {
		p.host.Resume(p.held, s)
		p.held = nil
	} else {
		p.host.Refresh(s)
	}
	if want == "" || !p.host.Focus(want) {
		p.remember()
	}
}
func (p *Page) current() (flatRow, bool) {
	if i, ok := p.host.Current(); ok && i < len(p.rows) {
		return p.rows[i], true
	}
	return flatRow{}, false
}
func (p *Page) remember() {
	if r, ok := p.current(); ok {
		p.at[p.part] = r.row.ID
	}
}
func (p *Page) show(part int, s page.Snapshot) {
	p.remember()
	p.part = max(0, min(part, len(parts)-1))
	p.held = nil
	p.host.Reset()
	p.goBack(s)
}

func (p *Page) do(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	switch in := in.(type) {
	case page.ShowSystem:
		p.err = ""
		if in.Err != nil {
			p.err = in.Err.Error()
		} else {
			first := !p.loaded
			p.view, p.loaded = in.View, true
			if first {
				p.goBack(s)
			}
		}
	case page.ShowSystemPart:
		if i := slices.Index(parts, in.Part); i >= 0 {
			p.show(i, s)
		}
	case page.Select:
		if p.side != sideParts {
			return nil, false
		}
		p.show(in.Index, s)
	case page.Column:
		return p.command(pick(in.Step > 0, "in", "out"), s), true
	case page.Window:
		p.side = pick(in.Step > 0, sideRows, sideParts)
	case page.Click:
		if in.Kind == "part" {
			if i := slices.Index(parts, in.ID); i >= 0 {
				p.show(i, s)
			}
			p.side = sideParts
			return nil, true
		}
		if in.Kind == "row" {
			p.side = sideRows
			if in.Double {
				p.host.Do(page.Select{Index: in.Index}, s)
				return p.command("fold", s), true
			}
		}
		return nil, in.Kind != "row"
	case page.Command:
		return p.command(in.Name, s), true
	default:
		return nil, false
	}
	return nil, true
}

func (p *Page) command(name string, s page.Snapshot) []page.Effect {
	cur, ok := p.current()
	row := cur.row
	switch name {
	case "side":
		p.side = pick(p.side == sideParts, sideRows, sideParts)
	case "parts", "esc":
		p.side = sideParts
	case "in":
		if p.side == sideParts {
			p.side = sideRows
		} else if ok && len(row.Children) > 0 && !p.host.Open(row.ID) {
			p.host.SetOpen(row.ID, true)
		}
	case "out":
		if p.side == sideRows {
			open := len(row.Children) > 0 && p.host.Open(row.ID) // what was below it may be gone
			if !ok || cur.depth == 0 && !open {
				p.side = sideParts
			} else {
				target := pick(open, row.ID, cur.parentID)
				p.host.SetOpen(target, false)
				p.host.Focus(target)
			}
		}
	case "fold":
		if ok && len(row.Children) > 0 {
			p.host.SetOpen(row.ID, !p.host.Open(row.ID))
		}
	case "filter":
		p.canOnly = !p.canOnly
	case "measure":
		return []page.Effect{page.Run{Action: "ui.system.measure"}}
	case "pane":
		if ok && row.PaneID != "" && s != nil {
			if rec, found := s.Current(domain.Ref{Kind: "pane", ID: row.PaneID}); found {
				return []page.Effect{page.Open{Ref: rec.Ref()}}
			}
		}
		return []page.Effect{page.Status{Text: "This does not belong to a pane"}}
	case "act", "trim":
		if p.side == sideRows && ok {
			return act(row, name == "trim")
		}
		return []page.Effect{page.Status{Text: "Choose a row first: l goes to the list"}}
	}
	return nil
}

func matchesSystemRow(r domain.SystemRow, match domain.FilterMatcher, query string) bool {
	pid := ""
	if r.PID > 0 {
		pid = fmt.Sprintf("%d", r.PID)
	}
	return searchbox.Matches(match, query,
		r.Name, r.Purpose, r.Belongs, r.Safety, r.Reason, r.Loses, r.Group,
		strings.Join(r.Paths, " "), pid,
	)
}

func anySystemRowMatches(r domain.SystemRow, match domain.FilterMatcher, query string) bool {
	if matchesSystemRow(r, match, query) {
		return true
	}
	return slices.ContainsFunc(r.Children, func(c domain.SystemRow) bool {
		return anySystemRowMatches(c, match, query)
	})
}

func (p *Page) Found(s page.Snapshot, match domain.FilterMatcher) ([]int, bool) {
	if p.side == sideParts {
		return nil, false
	}
	query := ""
	if s != nil {
		query = strings.TrimSpace(s.Search())
	}
	var found []int
	for i, fr := range p.rows {
		if matchesSystemRow(fr.row, match, query) {
			found = append(found, i)
		}
	}
	return found, true
}

func (p *Page) read(s page.Snapshot) declarative.Reading {
	now, part, disk, query := time.Time{}, parts[p.part], parts[p.part] == domain.PartDisk, ""
	if s != nil {
		now, query = s.Now(), strings.TrimSpace(s.Search())
	}
	match := domain.CompileFilterMode(searchbox.Mode(s, "*"), query)
	filtering := !match.IsEmpty()
	var rows []flatRow
	var lines []declarative.Line
	var add func([]domain.SystemRow, int, int, string)
	add = func(list []domain.SystemRow, depth, under int, parentID string) {
		for _, r := range list {
			if (p.canOnly && !canGo(r)) || (filtering && !anySystemRowMatches(r, match, query)) {
				continue
			}
			rows = append(rows, flatRow{row: r, depth: depth, parentID: parentID})
			idx := len(rows)
			childUnder := idx
			open := p.host.Open(r.ID) && len(r.Children) > 0
			if filtering {
				childUnder = 0
				open = len(r.Children) > 0 && slices.ContainsFunc(r.Children, func(c domain.SystemRow) bool {
					return anySystemRowMatches(c, match, query)
				})
			}
			lines = append(lines, declarative.Line{Key: r.ID, Under: under, Values: func() []value.Field { return rowValues(r, depth, open, part, disk, now) }})
			add(r.Children, depth+1, childUnder, r.ID)
		}
	}
	add(p.view.Of(part), 0, 0, "")
	p.rows = rows
	return declarative.Reading{Lines: lines, Values: func() []value.Field { return p.pageValues(s, part, disk, query) }}
}
func (p *Page) pageValues(s page.Snapshot, part string, disk bool, query string) []value.Field {
	note, noteTone := pick(!p.loaded, "Measuring…", "what uses the computer, the biggest first"+pick(p.view.Sizing, " · measuring the disk…", "")), "muted"
	if p.err != "" {
		note, noteTone = "It could not be read: "+p.err, "rose"
	}
	problems := strings.Join(p.view.Problems, " · ")
	if w, _ := p.host.Size(); runewidth.StringWidth(problems) > max(20, w-40) && len(p.view.Problems) > 1 {
		problems = fmt.Sprintf("%s · and %d more", p.view.Problems[0], len(p.view.Problems)-1)
	}
	emptyMsg := pick(p.canOnly, "Nothing here can go. f shows everything.", "Nothing to show here.")
	if query != "" {
		emptyMsg = fmt.Sprintf("Nothing matches %q.", query)
	}
	out := []value.Field{
		flag("tabbed", p.tabbed), flag("loaded", p.loaded), flag("inRows", p.side == sideRows), toned("headNote", note, noteTone),
		text("colFirst", pick(disk, "PLACE", "PROGRAM")), text("colBelongs", pick(disk, "KNOWN BY", "BELONGS TO")),
		text("colNum", fmt.Sprintf("%6s", pick(part == domain.PartCPU, "SHARE", "SIZE"))), text("colAge", pick(disk, "USED", "RUNS")),
		text("emptyMsg", emptyMsg),
		text("problems", problems), text("hints", p.hints(s)),
	}
	names := [3]string{"CPU", "Memory", "Disk"}
	for i, pt := range parts {
		m := domain.SystemMeter{Part: pt, Name: names[i]}
		if idx := slices.IndexFunc(p.view.Meters, func(vm domain.SystemMeter) bool { return vm.Part == pt }); idx >= 0 {
			m = p.view.Meters[idx]
		}
		lvl, k, on := cmp.Or(map[string]string{"error": "rose", "warn": "amber"}[m.Level], "sky"), fmt.Sprintf("p%d", i), i == p.part
		out = append(out, flag(k+"On", on), flag(k+"Focus", on && p.side == sideParts && p.live),
			text(k+"Name", m.Name), toned(k+"Num", fmt.Sprintf("%4s", pick(m.Known, fmt.Sprintf("%.0f%%", m.Percent), "–")), lvl),
			meterBar(k+"Bar", m, 20, lvl), meterBar(k+"BarWide", m, 16, lvl), text(k+"Note", pick(m.Known, m.Note, "not known yet")))
	}
	return out
}
func rowValues(r domain.SystemRow, depth int, open bool, part string, disk bool, now time.Time) []value.Field {
	name := strings.Repeat("  ", depth) + pick(open, "▾ ", pick(len(r.Children) > 0, "▸ ", "  ")) + r.Name + pick(r.Count() > 0 && !open, fmt.Sprintf(" +%d", r.Count()), "")
	val, since := pick(part == domain.PartCPU, domain.SystemPercent(r.CPU), domain.SystemSize(r.Bytes)), pick(disk, r.Used, r.Started)
	if disk && r.Measured.IsZero() {
		val = "?"
	}
	facts := r.Name
	if r.PID > 0 {
		facts += fmt.Sprintf(" · pid %d · runs %s · CPU %s · memory %s", r.PID, cmp.Or(domain.AgeSince(r.Started, now), "?"), domain.SystemPercent(r.CPU), domain.SystemSize(r.Bytes)) +
			pick(r.Count() > 0, fmt.Sprintf(" (%s its own, %d below it)", domain.SystemSize(r.OwnBytes), r.Count()), "")
	} else if age := domain.AgeSince(r.Measured, now); age != "" {
		facts += " · measured " + strings.Replace(age+" ago", "now ago", "just now", 1)
	}
	where := r.Purpose + pick(r.Group == "tool", " · ", " · belongs to ") + r.Belongs
	if n := len(r.Paths); n > 0 {
		where = domain.ShortCwd(r.Paths[0]) + pick(n > 1, fmt.Sprintf(" and %d more", n-1), "")
	}
	sTone, bTone := cmp.Or(map[string]string{domain.SystemSafe: "emerald", domain.SystemCareful: "amber"}[r.Safety], "slate"), cmp.Or(map[string]string{"pane": "violet", "mabuchii": "sky", "leftover": "emerald"}[r.Group], "dim")
	return []value.Field{
		text("name", name), text("purpose", r.Purpose), toned("belongs", r.Belongs, bTone),
		text("val", fmt.Sprintf("%6s", val)), text("age", fmt.Sprintf("%4s", domain.AgeSince(since, now))), toned("safety", r.Safety, sTone),
		declarative.Words("dHead", declarative.Word{Text: r.Safety, Tone: sTone, Bold: true}, declarative.Word{Text: "  " + r.Reason, Tone: "text"}),
		text("dFacts", facts), text("dLoses", r.Loses), text("dWhere", where),
	}
}
func meterBar(field string, m domain.SystemMeter, w int, lvl string) value.Field {
	full := pick(m.Known, int(math.Round(max(0, min(100, m.Percent))/100*float64(w))), 0)
	return declarative.Words(field, declarative.Word{Text: strings.Repeat("█", full), Tone: lvl, Cut: true}, declarative.Word{Text: strings.Repeat("░", w-full), Tone: "border", Cut: true})
}
func (p *Page) hints(s page.Snapshot) string {
	sk := func(cmd, fb string) string { return page.CommandKey(s, "system", cmd, 0, fb) }
	jKey, kKey := page.MotionKey(s, "row", 1, "j"), page.MotionKey(s, "row", -1, "k")
	filter := pick(p.canOnly, "show all", "only what can go")
	filterKey, measureKey := sk("filter", "f"), sk("measure", "r")
	if p.side == sideParts {
		return page.JoinHints(
			page.Hint("part", jKey, kKey),
			page.Hint("list", sk("in", "l")),
			page.Hint("measure again", measureKey),
			page.Hint(filter, filterKey),
		)
	}
	cur, ok := p.current()
	row, actHint := cur.row, ""
	actKey := sk("act", "x")
	for _, v := range [][2]string{{domain.SystemKill, "end by force"}, {domain.SystemStop, "stop"}, {domain.SystemAllow, "look and allow"}, {domain.SystemFree, "free"}} {
		if row.Offers(v[0]) {
			actHint = page.Hint(v[1], actKey)
			break
		}
	}
	trimKey := sk("trim", "t r")
	return page.JoinHints(
		page.Hint("row", jKey, kKey),
		pick(ok && len(row.Children) > 0, page.Hint("open, close", sk("fold", "enter")), ""),
		actHint,
		pick(row.Offers(domain.SystemRevoke), page.Hint("take back your yes", trimKey), ""),
		pick(row.Offers(domain.SystemTrim), page.Hint("trim", trimKey), ""),
		pick(row.PaneID != "", page.Hint("pane", sk("pane", "a")), ""),
		page.Hint(filter, filterKey),
		page.Hint("parts", sk("out", "h")),
		page.Hint("measure again", measureKey),
	)
}
func canGo(r domain.SystemRow) bool {
	return len(r.Verbs) > 0 || slices.ContainsFunc(r.Children, canGo)
}
func act(row domain.SystemRow, trim bool) []page.Effect {
	place := map[string]any{"row": row.ID}
	switch {
	case row.Offers(domain.SystemRevoke) && (trim || !row.Offers(domain.SystemAllow)):
		return []page.Effect{page.Run{Action: "system.revoke", Args: place}}
	case trim && row.Offers(domain.SystemTrim):
		return []page.Effect{page.Run{Action: "system.trim", Args: place}}
	case trim && len(row.Verbs) > 0:
		return []page.Effect{page.Status{Text: "Nothing to trim here: " + row.Name + " has no rule for what is too old"}}
	case row.Offers(domain.SystemKill), row.Offers(domain.SystemStop):
		return []page.Effect{page.Run{Action: "system.stop", Args: map[string]any{"pid": row.PID, "started": row.Started.Format("2006-01-02T15:04:05Z07:00"), "force": row.Offers(domain.SystemKill)}}}
	}
	for _, v := range [][2]string{{domain.SystemAllow, "system.allow"}, {domain.SystemFree, "system.free"}, {domain.SystemTrim, "system.trim"}} {
		if row.Offers(v[0]) {
			return []page.Effect{page.Run{Action: v[1], Args: place}}
		}
	}
	return []page.Effect{page.Status{Text: row.Name + " is kept: " + strings.TrimSuffix(cmp.Or(row.Reason, "nothing is offered here"), ".")}}
}
