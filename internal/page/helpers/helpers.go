// Package helpers is the Helpers page: every AI call that Mabuchii makes by itself, what it was
// asked, what it answered and what it used. It only shows what the shell hands it.
// How it looks is in view.json.
package helpers

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/cycles"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var viewRaw []byte

// The parts of the list that f shows.
const (
	showAll    = "all"
	showAtWork = "at work"
	showWrong  = "went wrong"

	groupMabuchii = "mabuchii"
	headLines     = 3 // a blank line, the summary and a blank line
	left          = 4
)

// row is one line of the list. A kind without a call that runs has its last call, if any. The
// first row of a group has the title of the group above it; a hidden group has only that one.
type row struct {
	group, title, note string
	kind               string // set for a kind of call that does not run now
	call               domain.AICall
	hidden             bool
	first              bool
}

func keyOf(r row) string {
	switch {
	case r.hidden:
		return "group " + r.group
	case r.kind != "":
		return "kind " + r.kind
	}
	return strconv.FormatInt(r.call.ID, 10)
}

type kept struct {
	Row    string          `json:"row,omitempty"`
	Hidden map[string]bool `json:"hidden,omitempty"`
	Show   string          `json:"show,omitempty"`
	Open   int64           `json:"open,omitempty"`
	Whole  bool            `json:"whole,omitempty"`
	Scroll int             `json:"scroll,omitempty"`
}

// Page keeps the chosen line, the hidden groups and the call that is open.
type Page struct {
	host     *declarative.Host
	callHost *declarative.Host

	view   domain.AIOverview
	loaded bool
	err    string

	rows   []row
	at     string // the line that the cursor is on, wherever it goes
	wantAt string // line to focus after the next refresh
	hidden map[string]bool
	show   string
	search string
	match  domain.FilterMatcher

	open    int64 // the call that is open, or 0
	call    domain.AICall
	whole   bool // all of its texts
	scroll  int
	w, h    int
	dataSeq int
	back    *kept // where it was before an update, until the calls are read
}

// Spec registers the page. Its keys are in minor.page.helpers.
func Spec() page.Spec {
	return page.Spec{
		New:    func() page.Page { return makePage() },
		Cycles: cycles.All(cycles.Pair(cycles.View, "side == list", "show", "show_back")),
	}
}

func makePage() *Page {
	var parts map[string]json.RawMessage
	if err := json.Unmarshal(viewRaw, &parts); err != nil {
		panic("helpers view.json: " + err.Error())
	}
	p := &Page{hidden: map[string]bool{}, show: showAll}
	p.host = declarative.New(declarative.Spec{
		View: parts["list"], Arrange: presenter.NewList, HeadingLines: 1, Gap: 1, Sticky: true,
		MinW: 40, MinH: 10, Chrome: headLines + 4, Margin: true, Stamp: p.stampList, Read: p.readList, Do: p.do,
	})
	p.callHost = declarative.New(declarative.Spec{
		View: parts["call"], Arrange: presenter.NewList, MinW: 40, MinH: 10, Chrome: headLines + 2,
		Stamp: p.stampCall, Read: p.readCall, Do: func(page.Intent, page.Snapshot) ([]page.Effect, bool) { return nil, true },
	})
	return p
}

func (p *Page) stampList(s page.Snapshot) string {
	ver, tick, mode := int64(0), int64(0), ""
	if s != nil {
		ver = page.Version(s, "binding", "setting")
		mode = searchbox.Mode(s, "*").ID
		if p.view.Running > 0 {
			tick = s.Now().Unix()
		} else {
			tick = s.Now().Unix() / 30
		}
	}
	w, _ := p.host.Size()
	return fmt.Sprintf("%d|%d|%t|%q|%s|%q|%s|%d|%d|%d|%d",
		ver, p.dataSeq, p.loaded, p.err, p.show, p.search, mode, p.host.At(), w, p.w, tick)
}

func (p *Page) stampCall(s page.Snapshot) string {
	ver, tick := int64(0), int64(0)
	if s != nil {
		ver = page.Version(s, "binding", "setting")
		if p.call.State == domain.AIRunning {
			tick = s.Now().Unix()
		} else {
			tick = s.Now().Unix() / 30
		}
	}
	return fmt.Sprintf("%d|%d|%d|%d|%s|%t|%d|%d|%d|%d",
		ver, p.dataSeq, p.open, p.call.ID, p.call.State, p.whole, p.scroll, p.w, p.h, tick)
}

func (p *Page) Keep(page.Snapshot) any {
	k := kept{p.at, p.hidden, p.show, p.open, p.whole, p.scroll}
	if p.back != nil {
		k.Row, k.Scroll = p.back.Row, p.back.Scroll
	}
	return k
}

func (p *Page) Resume(raw json.RawMessage, _ page.Snapshot) {
	var k kept
	if !page.ReadKept(raw, &k) {
		return
	}
	maps.Copy(p.hidden, k.Hidden)
	if slices.Contains([]string{showAll, showAtWork, showWrong}, k.Show) {
		p.show = k.Show
	}
	p.open, p.whole, p.back = max(0, k.Open), k.Whole, &k
	p.dataSeq++
}

// goBack goes to the row and the line of before an update, once the calls are read.
func (p *Page) goBack() {
	if p.back == nil || p.open > 0 && p.call.ID != p.open {
		return
	}
	p.wantAt, p.scroll, p.back = p.back.Row, max(0, p.back.Scroll), nil
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	p.w, p.h = c.Area.W, c.Area.H
	if p.open > 0 {
		p.callHost.Draw(c, s)
		return
	}
	p.host.Draw(c, s)
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	now := time.Now()
	if s != nil {
		now = s.Now()
	}
	extra := map[string]string{"side": "list"}
	if p.open > 0 {
		extra["side"], extra["open"], extra["nestedNav"] = "call", strconv.FormatInt(p.open, 10), "true"
		if p.call.ID != p.open && p.err == "" {
			extra["waits"] = "true"
		}
	}
	f := page.Facts{Extra: extra, Guards: map[string]string{"side": extra["side"]}, Badge: page.Badge{Text: "Helpers", Color: "violet"}, About: p.about(now)}
	if call, ok := p.focused(); ok {
		f.Focused, f.HasFocused = aiCallRecord(call, now), true
	}
	if p.open > 0 {
		f.Cursor = page.Cursor{At: p.scroll, Size: p.lastScroll() + 1, RowHeight: 1, Chrome: headLines + 2}
		return f
	}
	hf := p.host.Facts(s)
	hf.Cursor.InHistory = false
	f.ModeFor = "*"
	f.Cursor = hf.Cursor
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	out := p.host.Do(in, s)
	if p.wantAt != "" {
		p.host.Focus(p.wantAt)
		p.wantAt = ""
	}
	p.syncAt()
	return out
}

func (p *Page) do(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	if _, isSettle := in.(page.Settle); !isSettle {
		p.dataSeq++
	}
	switch in := in.(type) {
	case page.ShowHelpers:
		p.take(in)
		return nil, true
	case page.Settle:
		p.w, p.h = in.W, in.H
		p.search = strings.TrimSpace(s.Search())
		p.match = domain.CompileFilterMode(searchbox.Mode(s, "*"), p.search)
		p.scroll = max(0, min(p.scroll, p.lastScroll()))
		p.callHost.Do(in, s)
	case page.Select:
		if p.open > 0 {
			p.scroll = max(0, min(in.Index, p.lastScroll()))
			return nil, true
		}
	case page.JumpRoot:
		return nil, p.open > 0
	case page.Wheel:
		if p.open > 0 {
			p.scroll = max(0, min(p.scroll+in.Delta, p.lastScroll()))
			return nil, true
		}
	case page.Click:
		return nil, p.open > 0 || in.Kind != "row"
	case page.Command:
		return p.command(in.Name), true
	}
	return nil, false
}

func (p *Page) syncAt() {
	if r, ok := p.row(); ok {
		p.at = keyOf(r)
	}
}

func (p *Page) take(in page.ShowHelpers) {
	p.err = ""
	if in.Err != nil {
		p.err = in.Err.Error()
		return
	}
	p.view, p.loaded = in.View, true
	if in.Open.ID == p.open {
		p.call = in.Open
	}
	p.goBack()
}

func (p *Page) row() (row, bool) {
	if len(p.rows) == 0 {
		return row{}, false
	}
	if i, ok := p.host.Current(); ok && i >= 0 && i < len(p.rows) {
		return p.rows[i], true
	}
	return p.rows[0], true
}

// focused is the call that a key is about.
func (p *Page) focused() (domain.AICall, bool) {
	if p.open > 0 {
		return p.call, p.call.ID == p.open
	}
	r, ok := p.row()
	return r.call, ok && r.call.ID > 0 && !r.hidden
}

func (p *Page) command(name string) []page.Effect {
	r, hasRow := p.row()
	call, ok := p.focused()
	status := func(text string) []page.Effect { return []page.Effect{page.Status{Text: text}} }
	switch name {
	case "open":
		switch {
		case hasRow && r.hidden:
			delete(p.hidden, r.group)
			p.at = ""
		case ok:
			p.open, p.call, p.whole, p.scroll = call.ID, domain.AICall{}, false, 0
		case hasRow:
			return status("No call of this kind yet")
		}
	case "fold":
		if hasRow {
			p.hidden[r.group] = !p.hidden[r.group]
			p.wantAt = ""
			if p.hidden[r.group] {
				p.wantAt = "group " + r.group
			}
		}
	case "show", "show_back":
		to := map[string]string{showAll: showAtWork, showAtWork: showWrong, showWrong: showAll}
		if p.show = to[p.show]; name == "show_back" {
			p.show = to[p.show] // of three, two forward is one back
		}
	case "back", "esc":
		if p.whole {
			p.whole, p.scroll = false, 0
		} else {
			p.open, p.call = 0, domain.AICall{}
		}
	case "whole":
		p.whole, p.scroll = !p.whole, 0
	case "stop":
		if !ok || call.State != domain.AIRunning {
			return status("This does not run now")
		}
		return []page.Effect{page.Bound{Action: "helper.stop", Args: map[string]any{"number": strconv.FormatInt(call.ID, 10)}}}
	case "about":
		if !ok || len(call.Refs) == 0 {
			return status("There is nothing to go to")
		}
		return []page.Effect{page.Open{Ref: call.Refs[0]}}
	}
	return nil
}

// fill makes the lines again and keeps the cursor on its line. When that is gone, the cursor
// stays where it is in the list.
func (p *Page) fill(now time.Time) {
	p.rows = nil
	groups := map[string]int{}
	add := func(r row) {
		groups[r.group]++
		r.first = groups[r.group] == 1
		if r.hidden = p.hidden[r.group]; r.hidden && !r.first {
			return
		}
		p.rows = append(p.rows, r)
	}
	p.fillRuns(add)
	p.fillMabuchii(add)
	today, yesterday := now.Local().Format(time.DateOnly), now.Local().AddDate(0, 0, -1).Format(time.DateOnly)
	for _, c := range p.view.Calls {
		if c.State == domain.AIRunning || p.show == showAtWork || !p.wanted(c) {
			continue
		}
		at := c.StartedAt.Local()
		day, title := at.Format(time.DateOnly), strings.ToUpper(at.Format("Mon Jan 2"))
		switch day {
		case today:
			title = "EARLIER TODAY"
		case yesterday:
			title = "YESTERDAY"
		}
		add(row{group: day, title: title, call: c})
	}
	for i, r := range p.rows {
		if r.first && r.note == "" {
			p.rows[i].note = strconv.Itoa(groups[r.group])
		}
	}
	p.scroll = max(0, min(p.scroll, p.lastScroll()))
}

// fillRuns adds the helpers of each pipeline run that has one at work now.
func (p *Page) fillRuns(add func(row)) {
	var runs []string
	for _, c := range p.view.Calls {
		if c.RunID != "" && c.State == domain.AIRunning && !slices.Contains(runs, c.RunID) {
			runs = append(runs, c.RunID)
		}
	}
	for _, run := range runs {
		for _, c := range p.view.Calls {
			if c.RunID == run && c.State == domain.AIRunning && p.wanted(c) {
				note := c.Size
				if c.Most > 0 {
					note = strings.TrimSpace(fmt.Sprintf("%s  %d of %d helpers", c.Size, p.used(run), c.Most))
				}
				add(row{group: "run " + run, title: cmp.Or(c.Run, "A pipeline"), note: note, call: c})
			}
		}
	}
}

func (p *Page) used(run string) int {
	n := 0
	for _, c := range p.view.Calls {
		if c.RunID == run {
			n = max(n, c.Nth)
		}
	}
	return n
}

// fillMabuchii adds what Mabuchii asks itself: each call that runs, and one line for each kind that
// does not.
func (p *Page) fillMabuchii(add func(row)) {
	today := 0
	for _, k := range p.view.Kinds {
		today += k.Today
	}
	for _, kind := range p.view.Kinds {
		r := row{group: groupMabuchii, title: "MABUCHII ITSELF", note: fmt.Sprintf("%d today", today)}
		runs := false
		for _, c := range p.view.Calls {
			if c.Kind != kind.Kind {
				continue
			}
			if c.State != domain.AIRunning {
				if r.call.ID == 0 {
					r.call = c
				}
				continue
			}
			runs = true
			if p.wanted(c) {
				one := r
				one.call = c
				add(one)
			}
		}
		if r.kind = kind.Kind; !runs && p.show == showAll && p.findsKind(p.match, kind.Kind, kind.Note) {
			add(r)
		}
	}
}

func (p *Page) wanted(c domain.AICall) bool {
	if p.show == showWrong && !wrong(c) {
		return false
	}
	return p.finds(p.match, c)
}

func (p *Page) finds(match domain.FilterMatcher, c domain.AICall) bool {
	return searchbox.Matches(match, p.search, c.Title(), c.About, c.StartedBy, c.Model, c.Result, c.Error, c.State, c.Run)
}

func (p *Page) findsKind(match domain.FilterMatcher, kind, note string) bool {
	return searchbox.Matches(match, p.search, domain.AIKindName(kind), note)
}

// Found are the rows that match. A call that is open is read, not searched.
func (p *Page) Found(_ page.Snapshot, match domain.FilterMatcher) ([]int, bool) {
	var found []int
	if p.open != 0 {
		return nil, true
	}
	for i, r := range p.rows {
		ok := false
		if r.kind != "" {
			ok = p.findsKind(match, r.kind, p.view.Kind(r.kind).Note)
		} else {
			ok = p.finds(match, r.call)
		}
		if ok {
			found = append(found, i)
		}
	}
	return found, true
}

func wrong(c domain.AICall) bool {
	return c.State == domain.AIFailed || c.State == domain.AIUnfinished
}

var (
	textField  = declarative.Text
	flagField  = declarative.Flag
	tonedField = declarative.Toned
)

func (p *Page) readList(s page.Snapshot) declarative.Reading {
	now := s.Now()
	p.fill(now)
	lines := make([]declarative.Line, len(p.rows))
	for i, line := range p.rows {
		lines[i] = declarative.Line{
			Key: keyOf(line), Section: line.group, Heading: !line.hidden,
			Values: func() []value.Field { return p.rowValues(line, now) },
		}
	}
	return declarative.Reading{Lines: lines, Values: func() []value.Field { return p.listValues(s) }}
}

func (p *Page) listValues(s page.Snapshot) []value.Field {
	w, _ := p.host.Size()
	w = cmp.Or(w, p.w)
	hk := func(cmd, fb string) string { return page.CommandKey(s, "helpers", cmd, 0, fb) }
	parts := make([]string, 0, 6)
	if call, ok := p.focused(); ok && call.State == domain.AIRunning {
		parts = append(parts, page.Hint("stop", hk("stop", "x")))
	}
	parts = append(parts,
		page.Hint("open", hk("open", "enter")),
		page.Hint("hide", hk("fold", "space")),
		page.Hint("show: "+p.show, hk("show", "f")),
		page.Hint("find", page.ActionKey(s, "ui.search.open", "/")),
		page.Hint("what it is about", hk("about", "a")),
	)
	return []value.Field{flagField("loaded", p.loaded), p.headField(), textField("hints", fit(page.JoinHints(parts...), max(0, w-6)))}
}

func (p *Page) headField() value.Field {
	if p.err != "" {
		return tonedField("head", "It could not be read: "+p.err, "rose")
	}
	if !p.loaded {
		return tonedField("head", "Reading…", "muted")
	}
	col := "muted"
	if p.view.Running > 0 {
		col = "amber"
	}
	more := fmt.Sprintf(" · %s today", plural(p.view.Today, "call"))
	if p.view.Tokens > 0 {
		more += " · " + domain.TokenCount(p.view.Tokens) + " tokens"
	}
	if p.search != "" {
		more += " · only “" + p.search + "”"
	}
	return declarative.Words("head",
		declarative.Word{Text: fmt.Sprintf("%d at work", p.view.Running), Tone: col, Bold: true, Cut: true},
		declarative.Word{Text: more, Tone: "muted"},
	)
}

func (p *Page) rowValues(line row, now time.Time) []value.Field {
	out := []value.Field{
		flagField("hidden", line.hidden), textField("groupTitle", line.title),
		textField("groupNote", line.note), textField("groupNoteHidden", line.note+" · hidden"),
	}
	if line.hidden {
		return out
	}
	call := line.call
	sign, signTone := signOf(call.State)
	name, text := call.Title(), aboutOf(call)
	if line.kind != "" {
		sign, signTone, text = p.kindLine(line, now)
		name = domain.AIKindName(line.kind)
	}
	nameTone, textTone := "text", "dim"
	if line.kind != "" && !p.view.Kind(line.kind).On {
		nameTone = "muted"
	} else if line.kind == "" && wrong(call) {
		textTone = "rose"
	}
	took, tokens, started := "", "", ""
	if line.kind == "" {
		if d := call.Took(now); d > 0 {
			took = fmt.Sprintf("%9s", short(d))
		}
		if call.Tokens() > 0 {
			tokens = fmt.Sprintf("%10s", domain.TokenCount(call.Tokens())+" tok")
		}
		started = fmt.Sprintf("%8s", call.StartedAt.Local().Format("15:04"))
	}
	return append(out,
		tonedField("sign", sign, signTone), tonedField("name", name, nameTone),
		textField("model", modelOf(call)), tonedField("text", text, textTone),
		textField("started", started), textField("tokens", tokens), textField("took", took),
	)
}

// kindLine is what a kind of call that does not run now did last.
func (p *Page) kindLine(line row, now time.Time) (sign, tone, text string) {
	kind := p.view.Kind(line.kind)
	last := line.call
	switch {
	case !kind.On:
		return "○", "muted", "is off"
	case kind.Blocked != "":
		return "⊘", "rose", "does nothing · " + kind.Blocked
	case last.ID == 0:
		return "○", "muted", kind.Note + " · none yet"
	}
	sign, tone = signOf(last.State)
	when := "just now"
	if age := domain.ShortAge(now.Sub(last.StartedAt)); age != "now" {
		when = age + " ago"
	}
	return sign, tone, fmt.Sprintf("%d today · last %s · %s", kind.Today, when, kind.Note)
}

// aboutOf is a call in one line: what for, and what came out.
func aboutOf(c domain.AICall) string {
	out := cmp.Or(domain.FirstLine(c.Error), c.Result)
	switch {
	case c.State == domain.AIStopped:
		out = "you stopped it"
	case c.State == domain.AIRunning && c.StopAsked:
		out = "stopping…"
	}
	switch {
	case out == "":
		return c.About
	case wrong(c): // the reason must be readable first
		return out + " · " + c.About
	}
	return c.About + " · " + out
}

func signOf(state string) (string, string) {
	switch state {
	case domain.AIRunning:
		return "●", "amber"
	case domain.AIDone:
		return "✓", "emerald"
	case domain.AIFailed:
		return "✗", "rose"
	case domain.AIUnfinished:
		return "!", "rose"
	}
	return "■", "muted"
}

func modelOf(c domain.AICall) string { return cmp.Or(c.Model, c.Harness) }

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

func short(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds", max(1, int(d.Seconds())))
	}
	return fmt.Sprintf("%dm %02ds", int(d.Minutes()), int(d.Seconds())%60)
}

// fit leaves out the last hints when there is no room for all.
func fit(hints string, w int) string {
	for len([]rune(hints)) > w {
		at := strings.LastIndex(hints, " · ")
		if at < 0 {
			break
		}
		hints = hints[:at]
	}
	return hints
}
