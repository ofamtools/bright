// Package asks has the Decisions page, with what agents want the owner to decide, and the
// My questions page, with what the owner asked and the answers. Both have a list on the left
// and the whole text on the right.
package asks

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
	"bright/internal/page/refpill"
	"bright/internal/page/searchbox"
	"bright/internal/render"
	"bright/internal/textedit"
	"bright/internal/view"
	"bright/internal/vt"
)

const (
	scrollStep = 3
	ageW       = 5
)

// Specs registers the Decisions page and the My questions page. Their keys go first so that
// esc can leave the right side.
func Specs() (decisions, mine page.Spec) {
	decisions = page.Spec{
		New: func() page.Page {
			return &Decisions{view: viewOpen, drafts: map[string]draft{}, editor: textedit.New("")}
		},
		Keys: decisionKeys(), KeysFirst: true,
	}
	mine = page.Spec{New: func() page.Page { return &Mine{} }, Keys: mineKeys(), KeysFirst: true}
	return decisions, mine
}

func key(name, when string, in page.Intent) page.Key {
	return page.Key{Name: name, Mode: "normal", When: when, EndsCount: true, Intent: in}
}

// sharedKeys go between the two sides and scroll the text while it has the focus.
func sharedKeys() []page.Key {
	keys := []page.Key{
		key("esc", "side==text", page.Command{Name: "list"}),
		key("h", "side==text", page.Command{Name: "list"}),
		key("left", "side==text", page.Command{Name: "list"}),
		key("l", "side==list", page.Command{Name: "text"}),
		key("right", "side==list", page.Command{Name: "text"}),
		key("f", "", page.Command{Name: "view"}),
		key("t", "", page.Command{Name: "task"}),
		key("v", "", page.Command{Name: "pane"}),
	}
	for name, step := range map[string]int{"j": 1, "down": 1, "k": -1, "up": -1} {
		keys = append(keys, page.Key{Name: name, Mode: "normal", When: "side==text && !counting", Intent: page.Command{Name: "move", N: step}})
	}
	for name, step := range map[string]int{"ctrl+f": 1, "pgdn": 1, "ctrl+d": 1, "ctrl+b": -1, "pgup": -1, "ctrl+u": -1} {
		keys = append(keys, key(name, "side==text", page.Command{Name: "scroll", N: step}))
	}
	return keys
}

// entry is one record in the list, under the heading of its group.
type entry struct {
	rec         domain.Record
	group, head string // the group, and its heading
	at          time.Time
}

func entryID(e entry) string { return e.rec.Ref().String() }

// matches is true when what was typed in the search is in a text of the record.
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

// title is the whole question. Record.Title cuts it to one line.
func title(rec domain.Record) string {
	if s := strings.TrimSpace(rec.StringProp("title")); s != "" {
		return s
	}
	return rec.Title()
}

// layout is where both sides are, counted from the corner of the page.
type layout struct {
	OK, Single   bool
	ListW        int
	X, W         int // the text
	Top, Rows    int
	FootY, HeadY int
}

func layoutOf(w, h int) layout {
	if w < 30 || h < 9 {
		return layout{}
	}
	lay := layout{OK: true, HeadY: 1, Top: 3, Rows: h - 5, FootY: h - 1}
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
		lay.Single, lay.ListW = true, w-4
		lay.X, lay.W = 3, w-5
		return lay
	}
	lay.X = 2 + lay.ListW + 4
	lay.W = min(w-lay.X-2, 110)
	return lay
}

// side is the list with the text beside it, and which of the two has the focus. Both pages
// have one.
type side struct {
	rows    list.List
	chosen  string // the entry shown, kept while others come and go
	inText  bool
	scroll  int
	height  int // lines of the text
	w, h    int
	lay     layout
	changed bool // another entry was chosen since the last take
}

func (d *side) resize(in page.Settle) {
	d.w, d.h, d.lay = in.W, in.H, layoutOf(in.W, in.H)
	d.rows.SetScrolloff(in.Scrolloff)
}

func (d *side) layout() layout { return d.lay }
func (d *side) reading() bool  { return d.inText }
func (d *side) offset() int    { return d.scroll }

func (d *side) read(on bool) { d.inText = on }

// at is the place of the chosen entry. When it is gone the cursor stays where it was.
func (d *side) at(rows []entry) int {
	if i := slices.IndexFunc(rows, func(e entry) bool { return entryID(e) == d.chosen }); i >= 0 {
		return i
	}
	return d.rows.At(len(rows))
}

func (d *side) current(rows []entry) (entry, bool) {
	if len(rows) == 0 {
		return entry{}, false
	}
	return rows[d.at(rows)], true
}

func (d *side) choose(i int, rows []entry) {
	if len(rows) == 0 {
		return
	}
	d.rows.Select(i, len(rows))
	if id := entryID(rows[d.rows.At(len(rows))]); id != d.chosen {
		d.chosen, d.scroll, d.changed = id, 0, true
	}
}

// chooseRecord goes to a record, if it is listed.
func (d *side) chooseRecord(rec domain.Record, rows []entry) bool {
	i := slices.IndexFunc(rows, func(e entry) bool { return e.rec.ID == rec.ID })
	if i >= 0 {
		d.choose(i, rows)
	}
	return i >= 0
}

// chooseLater goes to an entry once the listed ones have settled.
func (d *side) chooseLater(id string) { d.chosen, d.scroll, d.changed = id, 0, true }

// restart puts the cursor on the first entry, for another view.
func (d *side) restart() {
	d.rows.Reset()
	d.chosen, d.scroll, d.inText, d.changed = "", 0, false, true
}

// takeChanged is true once after another entry was chosen.
func (d *side) takeChanged() bool {
	was := d.changed
	d.changed = false
	return was
}

func (d *side) settle(rows []entry) {
	d.choose(d.at(rows), rows)
	if len(rows) == 0 {
		d.inText = false
	}
	d.rows.SettleHeights(len(rows), max(1, d.lay.Rows), func(i int, first bool) int { return rowHeight(rows, i, first) })
}

// fit says how long the text is, and keeps the scroll position inside it.
func (d *side) fit(lines int) {
	d.height = lines
	d.scroll = max(0, min(d.scroll, d.hidden()))
}

func (d *side) hidden() int { return max(0, d.height-d.lay.Rows) }

// below is true when line n of the text is under the end of the screen.
func (d *side) below(n int) bool { return n >= d.scroll+d.lay.Rows }

func (d *side) scrollBy(lines int) { d.scroll = max(0, min(d.scroll+lines, d.hidden())) }

func (d *side) scrollPage(step int) { d.scrollBy(step * max(1, d.lay.Rows-2)) }

// reveal scrolls the least that shows the lines from first to last.
func (d *side) reveal(first, last int) {
	d.scroll = max(d.scroll, last-d.lay.Rows+1)
	d.scroll = min(d.scroll, first)
	d.scroll = max(0, min(d.scroll, d.hidden()))
}

func (d *side) facts(rows []entry) page.Facts {
	f := page.Facts{ModeFor: "*", Extra: map[string]string{"side": "list"}}
	if e, ok := d.current(rows); ok {
		f.Focused, f.HasFocused = e.rec, true
	}
	if d.inText {
		f.Extra["side"] = "text"
		return f
	}
	top, bottom := d.rows.ViewRange(len(rows))
	f.Cursor = page.Cursor{At: d.at(rows), Size: len(rows), Chrome: 5, RowHeight: 1, ViewTop: top, ViewBottom: bottom, HasViewport: true, InHistory: true}
	return f
}

// rowHeight counts the heading above the first entry of a group, and above the first one on
// the screen, so that it always says which group it is.
func rowHeight(rows []entry, i int, first bool) int {
	switch {
	case first:
		return 2
	case rows[i].group != rows[i-1].group:
		return 3
	}
	return 1
}

// look is how an entry is drawn in the list.
type look struct {
	mark, note string
	color      vt.Color // of the mark
	dim        bool
	strong     bool
}

func (d *side) drawList(c page.Canvas, s page.Snapshot, rows []entry, now time.Time, lookOf func(entry) look) {
	r, pal, lay := c.Area, c.Palette, d.lay
	x, w := r.X+2, lay.ListW
	y, bottom := r.Y+lay.Top, r.Y+lay.Top+lay.Rows
	cur, top, drawn := d.at(rows), d.rows.Top(), 0
	for i := top; i < len(rows); i++ {
		e, height := rows[i], rowHeight(rows, i, i == top)
		if y+height > bottom {
			break
		}
		if height > 1 {
			y += height - 2
			c.Screen.DrawTruncated(x+1, y, w-1, e.head, pal.Cyan, pal.Bg, 0)
			y++
		}
		bg, attr, fg := pal.Bg, vt.Attr(0), pal.Text
		l := lookOf(e)
		if l.dim {
			fg = pal.TextDim
		}
		if l.strong {
			attr = vt.AttrBold
		}
		if i == cur {
			bg, attr, fg = pal.SurfaceHi, vt.AttrBold, pal.Text
			if !d.inText && c.Live {
				bg = pal.FocusBg
			}
			c.Screen.FillRect(render.Rect{X: x, Y: y, W: w, H: 1}, ' ', pal.Text, bg, 0)
			if bg == pal.FocusBg {
				c.Screen.SetCell(x, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
			}
		}
		c.Screen.DrawText(x+2, y, 1, l.mark, l.color, bg, vt.AttrBold)
		note := l.note
		if note == "" {
			note = domain.AgeSince(e.at, now)
		}
		titleEnd := page.DrawRightDots(c.Screen, x+12, x+w-ageW-1, y, e.rec, bg, pal, s)
		titleW := max(4, titleEnd-(x+4))
		c.Screen.DrawTruncated(x+4, y, titleW, render.Truncate(oneLine(title(e.rec)), titleW), fg, bg, attr)
		c.Screen.DrawText(x+w-ageW, y, ageW, fmt.Sprintf("%*s", ageW, note), pal.TextDim, bg, 0)
		c.Screen.MarkRecord(e.rec, render.Rect{X: x, Y: y, W: w, H: 1})
		c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: x, Y: y, W: w, H: 1}, Scope: "page", Kind: "row", ID: entryID(e), Index: i})
		y++
		drawn++
	}
	c.Screen.DrawScrollBadge(x+w, r.Y+lay.FootY-1, top, drawn, len(rows), pal, pal.Bg)
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// line is one line of the text on the right. stop names the thing it belongs to that can
// have the focus, and tail is a second part in a colour of its own.
type line struct {
	text, tail string
	fg, tailFG vt.Color
	attr       vt.Attr
	md         *view.MarkdownLine
	stop       string
	box        bool // the line is part of a field
	caret      int  // 1 more than the column of the caret
}

func wrapped(text string, w int, fg vt.Color, attr vt.Attr) []line {
	var out []line
	for _, t := range render.Wrap(text, max(1, w)) {
		out = append(out, line{text: t, fg: fg, attr: attr})
	}
	return out
}

// written lays out a text that somebody wrote.
func written(s page.Snapshot, text string, w int, pal render.Palette) []line {
	var out []line
	for _, md := range view.Written(view.MarkdownOn(s), refpill.For(s), text, max(1, w), pal, pal.Text) {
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

// drawText draws the part of the lines that is scrolled to, with a mark at the focused stop.
func (d *side) drawText(c page.Canvas, lines []line, focused string) {
	r, pal, lay := c.Area, c.Palette, d.lay
	x, w := r.X+lay.X, lay.W
	for i := 0; i < lay.Rows && d.scroll+i < len(lines); i++ {
		l, y := lines[d.scroll+i], r.Y+lay.Top+i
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
		end := c.Screen.DrawText(x, y, w, l.text, l.fg, bg, l.attr)
		if l.tail != "" {
			c.Screen.DrawText(end+2, y, x+w-end-2, l.tail, l.tailFG, bg, vt.AttrBold)
		}
		if l.caret > 0 {
			c.Screen.SetCursor(x+l.caret-1, y, true)
		}
	}
	if above, below := d.scroll, len(lines)-lay.Rows-d.scroll; above > 0 || below > 0 {
		note := fmt.Sprintf("↑ %d  ↓ %d lines · ctrl+b ctrl+f", above, max(0, below))
		if !d.inText {
			note = fmt.Sprintf("↑ %d  ↓ %d lines · l to read", above, max(0, below))
		}
		c.Screen.DrawTruncated(x, r.Y+lay.FootY-1, w, note, pal.Cyan, pal.Bg, 0)
	}
}

// click and wheel do what both pages do with the mouse. click answers the stop, if one was hit.
func (d *side) click(in page.Click, rows []entry) (stop string) {
	switch in.Kind {
	case "row":
		d.inText = in.Double
		d.choose(in.Index, rows)
	case "stop":
		d.inText = true
		return in.ID
	}
	return ""
}

func (d *side) wheel(in page.Wheel, rows []entry) {
	if in.Kind == "row" {
		d.choose(d.at(rows)+in.Delta, rows)
		return
	}
	d.scrollBy(in.Delta * scrollStep)
}

// openTask and openPane go to the task and the pane of a record.
func openTask(rec domain.Record) []page.Effect {
	return openLinked(rec, "task", "taskId", "This has no task")
}

func openPane(rec domain.Record) []page.Effect {
	return openLinked(rec, "pane", "paneId", "It is not known which pane this came from")
}

func openLinked(rec domain.Record, kind, prop, none string) []page.Effect {
	id := strings.TrimSpace(rec.StringProp(prop))
	if id == "" {
		return []page.Effect{page.Status{Text: none, IsErr: true}}
	}
	return []page.Effect{page.Open{Ref: domain.Ref{Kind: kind, ID: id}}}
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

// source is the pane, the task and the time of a record, each with its name.
func source(rec domain.Record, s page.Snapshot, w int, pal render.Palette) []line {
	parts := []string{"Pane: " + paneName(rec, s)}
	if id := rec.StringProp("taskId"); id != "" {
		name := oneLine(s.TaskTitle(id))
		if name == "" {
			name = id
		}
		parts = append(parts, "Task: "+name)
	}
	if !rec.CreatedAt.IsZero() {
		at := rec.CreatedAt.In(s.Now().Location())
		parts = append(parts, "Asked: "+at.Format("Mon 2 Jan 15:04"))
	}
	var out []line
	for _, part := range parts {
		out = append(out, wrapped(part, w, pal.TextDim, 0)...)
	}
	return out
}
