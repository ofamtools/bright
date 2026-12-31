// Package asks has the Decisions page, with what agents want the owner to decide, and the
// My questions page, with what the owner asked and the answers. Both have a list on the left
// and the whole text on the right. How they look is in view.json.
package asks

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/cycles"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/refpill"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
	"ofam.dev/o-edit/textedit"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var viewJSON []byte

const (
	scrollStep        = 3
	ageW              = 5
	defaultScrollUp   = "ctrl+b"
	defaultScrollDown = "ctrl+f"
	defaultSendKey    = "ctrl+s"
)

var (
	text  = declarative.Text
	toned = declarative.Toned
	flag  = declarative.Flag
)

// Specs registers the Decisions page and the My questions page. Their normal-mode keys are in
// minor.page.questions and minor.page.my_questions.
func Specs() (decisions, mine page.Spec) {
	views := cycles.All(cycles.Stepping(cycles.View, "view"))
	decCycles := cycles.All(cycles.Stepping(cycles.Subtab, "next"), cycles.Stepping(cycles.View, "view"))
	return page.Spec{New: func() page.Page { return openDecisions() }, Keys: decisionKeys(), Cycles: decCycles},
		page.Spec{New: func() page.Page { return openMine() }, Cycles: views}
}

type entry struct {
	rec         domain.Record
	group, head string
	at          time.Time
}

func entryID(e entry) string { return e.rec.Ref().String() }

func matches(rec domain.Record, s page.Snapshot) bool {
	if strings.TrimSpace(s.Search()) == "" {
		return true
	}
	var more []string
	for _, prop := range []string{"details", "prompt", "answer", "notes", "groupTitle", "batchTitle"} {
		more = append(more, rec.StringProp(prop))
	}
	return searchbox.Shared(s, title(rec), more...)
}

func title(rec domain.Record) string {
	if s := strings.TrimSpace(rec.StringProp("title")); s != "" {
		return s
	}
	return rec.Title()
}

type layout struct {
	OK, Single     bool
	ListW, W, Rows int
}

func layoutOf(w, h int) layout {
	if w < 30 || h < 9 {
		return layout{}
	}
	lay := layout{OK: true, Rows: h - 5}
	switch {
	case w >= 150:
		lay.ListW = 54
	case w >= 110:
		lay.ListW = 42
	case w >= 84:
		lay.ListW = 34
	case w >= 60:
		lay.ListW = 26
	default:
		lay.Single, lay.ListW, lay.W = true, w-4, w-5
		return lay
	}
	lay.W = min(w-lay.ListW-8, 110)
	return lay
}

type look struct {
	mark, tone, note string
	dim, strong      bool
}

// side is the list with the text beside it, and which of the two has the focus. Both pages have one.
type side struct {
	host       *declarative.Host
	ruler      *render.Screen
	rows       []entry
	chosen     string // the entry shown, to know when it is another one
	inText     bool
	scroll     int
	height     int
	lay        layout
	changed    bool
	smallText  string
	keysPage   string
	load       func(page.Snapshot) []entry
	lookOf     func(entry, page.Snapshot) look
	pageFields func(page.Snapshot) []value.Field
	extraStamp func(page.Snapshot) string
	paintBody  func(declarative.Place)
}

func (d *side) init(keysPage, smallText string, load func(page.Snapshot) []entry, lookOf func(entry, page.Snapshot) look,
	pageFields func(page.Snapshot) []value.Field, extraStamp func(page.Snapshot) string, do func(page.Intent, page.Snapshot) ([]page.Effect, bool),
	paintBody func(declarative.Place)) {
	d.ruler, d.keysPage, d.smallText = render.NewScreen(1, 1), keysPage, smallText
	d.load, d.lookOf, d.pageFields, d.extraStamp, d.paintBody = load, lookOf, pageFields, extraStamp, paintBody
	d.host = declarative.New(declarative.Spec{
		View: viewJSON, Arrange: presenter.NewList, HeadingLines: 1, Gap: 1, Sticky: true,
		MinW: 30, MinH: 9, Chrome: 5, Margin: true,
		Stamp: d.stamp, Read: d.read, Do: do, Moved: d.moved,
		Painters: map[string]declarative.Painter{
			"detail": func(at declarative.Place) { d.paintBody(at) },
			"rowdots": func(at declarative.Place) {
				if at.Line >= 0 && at.Line < len(d.rows) {
					page.DrawRightDots(at.Canvas.Screen, at.Rect.X+12, at.Rect.X+at.Rect.W-ageW-1, at.Rect.Y, d.rows[at.Line].rec, at.Back, at.Canvas.Palette, at.Snapshot)
				}
			},
			"headdots": func(at declarative.Place) {
				if e, ok := d.current(); ok {
					page.DrawRightDots(at.Canvas.Screen, at.Rect.X, at.Rect.X+at.Rect.W, at.Rect.Y, e.rec, at.Canvas.Palette.Bg, at.Canvas.Palette, at.Snapshot)
				}
			},
		},
	})
}

func (d *side) stamp(s page.Snapshot) string {
	ver, search, mode, tick := int64(0), "", "", int64(0)
	if s != nil {
		ver = page.Version(s)
		search = strings.TrimSpace(s.Search())
		mode = s.FilterMode("*").ID
		tick = s.Now().Unix() / 30
	}
	extra := ""
	if d.extraStamp != nil {
		extra = d.extraStamp(s)
	}
	return fmt.Sprintf("%d|%t|%d|%d|%t|%d|%d|%d|%s|%d|%q|%s|%d|%s",
		ver, d.inText, d.scroll, d.height, d.lay.Single, d.lay.ListW, d.lay.W, d.lay.Rows,
		d.chosen, d.host.At(), search, mode, tick, extra)
}

// moved is told after each step of the cursor, also when it stays on the same entry.
func (d *side) moved() {
	if key := d.currentKey(); key != d.chosen {
		d.chosen, d.scroll, d.changed = key, 0, true
	}
}

func (d *side) currentKey() string {
	if e, ok := d.current(); ok {
		return entryID(e)
	}
	return ""
}

func (d *side) read(s page.Snapshot) declarative.Reading {
	d.rows = d.load(s)
	now := s.Now()
	if len(d.rows) == 0 {
		d.inText = false
	}
	out := declarative.Reading{Values: func() []value.Field { return d.pageValues(s) }}
	for _, e := range d.rows {
		out.Lines = append(out.Lines, declarative.Line{
			Key: entryID(e), Section: e.group, Heading: true, Record: e.rec,
			Values: func() []value.Field { return d.rowValues(e, s, now) },
		})
	}
	return out
}

func (d *side) pageValues(s page.Snapshot) []value.Field {
	textScroll := ""
	if above, below := d.scroll, d.height-d.lay.Rows-d.scroll; above > 0 || below > 0 {
		suffix := page.Hint("to read", page.CommandKey(s, d.keysPage, "text", 0, "l"))
		if d.inText {
			suffix = page.JoinKeys(" ",
				page.CommandKey(s, d.keysPage, "scroll", -1, defaultScrollUp),
				page.CommandKey(s, d.keysPage, "scroll", 1, defaultScrollDown),
			)
		}
		textScroll = page.JoinHints(fmt.Sprintf("↑ %d  ↓ %d lines", above, max(0, below)), suffix)
	}
	return append([]value.Field{
		text("smallText", d.smallText), text("textScroll", textScroll),
		flag("inText", d.inText), flag("single", d.lay.Single), flag("singleInText", d.lay.Single && d.inText),
	}, d.pageFields(s)...)
}

func (d *side) rowValues(e entry, s page.Snapshot, now time.Time) []value.Field {
	l := d.lookOf(e, s)
	note := l.note
	if note == "" {
		note = domain.AgeSince(e.at, now)
	}
	w := max(26, d.lay.ListW)
	end := page.DrawRightDots(d.ruler, 12, w-ageW-1, -1, e.rec, 0, render.Palette{}, s)
	return []value.Field{
		text("head", e.head), toned("mark", l.mark, l.tone), text("title", oneLine(title(e.rec))),
		text("note", fmt.Sprintf("%*s", ageW, note)), flag("dim", l.dim), flag("strong", l.strong),
		{Name: "dotsW", Value: value.IntOf(max(0, w-ageW-1-end))},
	}
}

func (d *side) draw(c page.Canvas, s page.Snapshot) {
	d.lay = layoutOf(c.Area.W, c.Area.H)
	d.host.Draw(c, s)
}

func (d *side) do(in page.Intent, s page.Snapshot) []page.Effect { return d.host.Do(in, s) }
func (d *side) refresh(s page.Snapshot)                          { d.host.Refresh(s) }
func (d *side) resize(in page.Settle)                            { d.lay = layoutOf(in.W, in.H) }
func (d *side) layout() layout                                   { return d.lay }
func (d *side) reading() bool                                    { return d.inText }
func (d *side) readMode(on bool)                                 { d.inText = on }
func (d *side) listed() []entry                                  { return d.rows }
func (d *side) hidden() int                                      { return max(0, d.height-d.lay.Rows) }
func (d *side) below(n int) bool                                 { return n >= d.scroll+d.lay.Rows }
func (d *side) scrollBy(lines int)                               { d.scroll = max(0, min(d.scroll+lines, d.hidden())) }
func (d *side) scrollPage(step int)                              { d.scrollBy(step * max(1, d.lay.Rows-2)) }
func (d *side) fit(lines int)                                    { d.height = lines; d.scroll = max(0, min(d.scroll, d.hidden())) }

func (d *side) current() (entry, bool) {
	if i, ok := d.host.Current(); ok && i >= 0 && i < len(d.rows) {
		return d.rows[i], true
	}
	return entry{}, false
}

// chooseKey goes to an entry and starts it from its top, even when it is already the one shown.
func (d *side) chooseKey(key string) {
	d.chosen = ""
	d.host.Focus(key)
}

func (d *side) at() int { i, _ := d.host.Current(); return i }

func (d *side) choose(i int) {
	if len(d.rows) > 0 {
		d.host.Focus(entryID(d.rows[max(0, min(i, len(d.rows)-1))]))
	}
}

func (d *side) chooseRecord(rec domain.Record, s page.Snapshot) bool {
	d.host.Refresh(s)
	if i := slices.IndexFunc(d.rows, func(e entry) bool { return e.rec.ID == rec.ID }); i >= 0 {
		d.host.Focus(entryID(d.rows[i]))
		return true
	}
	return false
}

func (d *side) restart() {
	d.host.Reset()
	d.chosen, d.scroll, d.inText, d.changed = "", 0, false, true
}

func (d *side) takeChanged() bool { was := d.changed; d.changed = false; return was }

func (d *side) reveal(first, last int) {
	d.scroll = max(0, min(min(max(d.scroll, last-d.lay.Rows+1), first), d.hidden()))
}

func (d *side) facts(s page.Snapshot) page.Facts {
	f := d.host.Facts(s)
	f.ModeFor, f.Extra, f.Guards = "*", map[string]string{"side": "list"}, map[string]string{"side": "list"}
	if d.inText {
		f.Extra["side"], f.Guards["side"], f.Extra["nestedNav"], f.Cursor = "text", "text", "true", page.Cursor{}
	}
	return f
}

func (d *side) inView(s page.Snapshot) []entry {
	c := d.host.Facts(s).Cursor
	if len(d.rows) == 0 || c.Size == 0 {
		return nil
	}
	return d.rows[min(c.ViewTop, len(d.rows)-1):min(c.ViewBottom+1, len(d.rows))]
}

func (d *side) click(in page.Click) string {
	switch in.Kind {
	case "row":
		d.inText = in.Double
		d.choose(in.Index)
	case "stop":
		d.inText = true
		return in.ID
	}
	return ""
}

func (d *side) wheel(in page.Wheel) {
	if in.Kind == "row" {
		d.choose(d.at() + in.Delta)
		return
	}
	d.scrollBy(in.Delta * scrollStep)
}

func (d *side) keep(s page.Snapshot, own ...value.Field) value.Fields {
	if d.inText {
		own = append(own, flag("inText", true))
	}
	if d.scroll > 0 {
		own = append(own, value.Field{Name: "scroll", Value: value.IntOf(d.scroll)})
	}
	return d.host.Keep(s, own...)
}

// resume reports whether the entry that was read is still listed. Another one is read from its top.
func (d *side) resume(raw json.RawMessage, s page.Snapshot) bool {
	var k struct {
		Row    struct{ ID string } `json:"row"`
		InText bool                `json:"inText"`
		Scroll int                 `json:"scroll"`
	}
	if !page.ReadKept(raw, &k) {
		return false
	}
	d.host.Resume(raw, s)
	d.chosen, d.inText, d.scroll, d.changed = d.currentKey(), k.InText, 0, true
	if d.chosen == "" || d.chosen != k.Row.ID {
		return false
	}
	d.scroll, d.changed = max(0, k.Scroll), false
	return true
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

type line struct {
	text, tail string
	fg, tailFG vt.Color
	attr       vt.Attr
	md         *view.MarkdownLine
	stop       string
	box        bool
	caret      int
}

func wrapped(s string, w int, fg vt.Color, attr vt.Attr) (out []line) {
	for _, t := range render.Wrap(s, max(1, w)) {
		out = append(out, line{text: t, fg: fg, attr: attr})
	}
	return out
}

func written(s page.Snapshot, body string, w int, pal render.Palette) (out []line) {
	for _, md := range view.Written(view.StyleOf(s), refpill.For(s), body, max(1, w), pal, pal.Text) {
		out = append(out, line{text: md.Text, md: &md})
	}
	return out
}

func inStop(stop string, lines []line) []line {
	for i := range lines {
		lines[i].stop = stop
	}
	return lines
}

func (d *side) drawText(at declarative.Place, lines []line, focused string) {
	c, pal := at.Canvas, at.Canvas.Palette
	x, y0, w, rows := at.Rect.X, at.Rect.Y, at.Rect.W, at.Rect.H
	for i := 0; i < rows && d.scroll+i < len(lines); i++ {
		l, y := lines[d.scroll+i], y0+i
		bg := pal.Bg
		if l.box {
			bg = pal.Surface
			c.Screen.FillRect(render.Rect{X: x, Y: y, W: w, H: 1}, ' ', pal.Text, bg, 0)
		}
		if d.inText && c.Live && l.stop == focused {
			c.Screen.SetCell(x-2, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: pal.Bg, Width: 1})
		}
		if l.stop != "" {
			c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: x - 2, Y: y, W: w + 2, H: 1}, Scope: "page", Kind: "stop", ID: l.stop})
		}
		if l.md != nil {
			l.md.Draw(c.Screen, x, y, w, bg, pal)
			continue
		}
		end := c.Screen.DrawTruncated(x, y, w, l.text, l.fg, bg, l.attr)
		if l.tail != "" {
			c.Screen.DrawTruncated(end+2, y, x+w-end-2, l.tail, l.tailFG, bg, vt.AttrBold)
		}
		if l.caret > 0 {
			c.Screen.SetCursor(x+l.caret-1, y, true)
		}
	}
}

func openTask(rec domain.Record) []page.Effect {
	return openLinked(rec, "task", "taskId", "This has no task")
}

func openPane(rec domain.Record) []page.Effect {
	return openLinked(rec, "pane", "paneId", "It is not known which pane this came from")
}

func openLinked(rec domain.Record, kind, prop, none string) []page.Effect {
	if id := strings.TrimSpace(rec.StringProp(prop)); id != "" {
		return []page.Effect{page.Open{Ref: domain.Ref{Kind: kind, ID: id}}}
	}
	return []page.Effect{page.Status{Text: none, IsErr: true}}
}

func paneName(rec domain.Record, s page.Snapshot) string {
	id := strings.TrimSpace(rec.StringProp("paneId"))
	if id == "" {
		return "no pane"
	}
	if name := strings.TrimSpace(s.PaneTitle(id)); name != "" {
		return oneLine(name)
	}
	return id
}

func source(rec domain.Record, s page.Snapshot, w int, pal render.Palette) (out []line) {
	parts := []string{"Pane: " + paneName(rec, s)}
	if id := rec.StringProp("taskId"); id != "" {
		name := oneLine(s.TaskTitle(id))
		if name == "" {
			name = id
		}
		parts = append(parts, "Task: "+name)
	}
	if !rec.CreatedAt.IsZero() {
		parts = append(parts, "Asked: "+rec.CreatedAt.In(s.Now().Location()).Format("Mon 2 Jan 15:04"))
	}
	for _, part := range parts {
		out = append(out, wrapped(part, w, pal.TextDim, 0)...)
	}
	return out
}

func newEditor() *textedit.Buffer { return textedit.New("") }
