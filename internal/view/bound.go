package view

import (
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/refpill"
	"bright/internal/render"
	"bright/internal/view/chip"
	"bright/internal/vt"
	"github.com/mattn/go-runewidth"
)

// Bound is a view filled in for one record: a head that stays put, and under it the spots,
// which scroll. It holds everything Draw needs, so drawing reads no data.
type Bound struct {
	view     string
	template string
	root     domain.Record
	head     []row
	rows     []row
	sections []header
	dots     []domain.DotSpec
	hasDots  bool
	actions  []chip.Item
	problem  string
}

type ActionFocus = chip.Focus

// Frame is where and how to draw a Bound this frame. Area is the content column: X and W
// are the text, and Y+H is the first line below it. Cursor is the spot that has the cursor,
// drawn as focused while Live. Top is the first spot in view. The dots are the strip of
// the record's linked records, which changes without the data changing.
type Frame struct {
	Screen     *render.Screen
	Area       render.Rect
	Palette    render.Palette
	Cursor     int
	Live       bool
	Top        int
	Inset      page.Inset
	Dots       []domain.DotSpec
	DotOptions render.DotRenderOptions
	DotBar     bool // the strip as a whole has the focus
	FocusedDot *domain.DotSpec
	Actions    chip.Focus
}

// Spot is one place the cursor can be: its record, and what enter does there.
type Spot struct {
	rec    domain.Record
	prop   string
	open   domain.Ref
	home   domain.Ref
	change *domain.ChangeSet
	file   *domain.ChangedFile
	source domain.FileSource
	enter  action
}

// Record is the record that actions on the spot apply to.
func (s Spot) Record() domain.Record { return s.rec }

// Property is the property the spot shows, or "" when it shows a whole record.
func (s Spot) Property() string { return s.prop }

// Opens is the record that enter goes to, if any.
func (s Spot) Opens() domain.Ref { return s.open }

// Home is the record that enter goes to at the page where it is worked on, if any.
func (s Spot) Home() domain.Ref { return s.home }

// Change is the change set the spot shows, if it shows one.
func (s Spot) Change() (domain.ChangeSet, bool) {
	if s.change == nil {
		return domain.ChangeSet{}, false
	}
	return *s.change, true
}

// Action is the catalog action that the layout puts on enter, or "".
func (s Spot) Action() (string, map[string]any) { return s.enter.id, s.enter.args }

// View is the ID of the view that was drawn.
func (b Bound) View() string { return b.view }

// Problem says which node of the chosen view was wrong, when another view was drawn for it.
func (b Bound) Problem() string { return b.problem }

func (b Bound) explain(problem string) Bound {
	b.problem = problem
	return b
}

// Spots are the focusable spots, in order.
func (b Bound) Spots() []Spot {
	out := make([]Spot, len(b.rows))
	for i, r := range b.rows {
		out[i] = r.spot()
	}
	return out
}

// Only is the view with only the spots that show a text that match accepts, and the places
// they had among all the spots.
func (b Bound) Only(match func(text string) bool) (Bound, []int) {
	var at []int
	rows := b.rows
	b.rows = nil
	for i, r := range rows {
		if r.shows(match) {
			b.rows, at = append(b.rows, r), append(at, i)
		}
	}
	return b, at
}

// Len is the number of spots.
func (b Bound) Len() int                                         { return len(b.rows) }
func (b Bound) HeadActions() int                                 { return chip.HeadCount(b.actions) }
func (b Bound) Action(i int) (string, map[string]any, int, bool) { return chip.Lookup(b.actions, i) }

// Dots are the linked records kept by a dots view, in order.
func (b Bound) Dots() []domain.DotSpec { return slices.Clone(b.dots) }

func (b Bound) listsDots() bool { return b.hasDots }

// Empty is true when the bound view has no spots and no non-empty head rows.
func (b Bound) Empty() bool {
	if len(b.rows) > 0 {
		return false
	}
	for _, r := range b.head {
		if !r.empty() {
			return false
		}
	}
	return true
}

// DrawInline paints the first head row at (x, y) within w columns on bg, without a page
// error banner. Use it for compact single-line views such as task row strips. It does not
// mark the record on the screen: it is part of a row that its caller has marked.
func (b Bound) DrawInline(scr *render.Screen, x, y, w int, pal render.Palette, bg vt.Color) int {
	if w <= 0 || len(b.head) == 0 {
		return 0
	}
	f := Frame{Screen: scr, Area: render.Rect{X: x, Y: y, W: w, H: 1}, Palette: pal}
	return b.head[0].draw(f, x, y, x+w, y+1, bg)
}

// DotRows is the number of lines a dot strip takes: none, the strip, or the strip and the
// line that describes its focused dot.
func DotRows(dots []domain.DotSpec, opts render.DotRenderOptions) int {
	switch {
	case opts.Style == domain.DotStyleOff || opts.ErrMsg != "":
		return 0
	case opts.FocusIdx >= 0 && opts.FocusIdx < len(dots) && !opts.Loading:
		return 2
	case len(dots) == 0 && !opts.Loading:
		return 0
	}
	return 1
}

// HeadHeight is the number of lines above the spots, for a width and a dot strip of
// dotRows lines.
func (b Bound) HeadHeight(w, dotRows int) int {
	h := 0
	if b.problem != "" {
		h++
	}
	for _, r := range b.head {
		h += r.height(w, dotRows)
	}
	return h
}

// SpotHeight is the number of lines spot i takes at width w, with the title of its section
// when it is the first of it in view.
func (b Bound) SpotHeight(i int, first bool, w int) int {
	h := b.rows[i].height(w-1, 0)
	if sec := b.rows[i].in(); first || sec != b.rows[i-1].in() {
		if !first {
			h++
		}
		if !b.sections[sec].empty() {
			h += 2
		}
	}
	return h
}

// Draw paints the head, and the spots from f.Top down. It returns how many spots it drew.
func (b Bound) Draw(f Frame) int {
	scr, pal, a := f.Screen, f.Palette, f.Area
	right, bottom := a.X+a.W, a.Y+a.H
	y := a.Y
	if b.problem != "" {
		scr.DrawTruncated(a.X, y, a.W, "! "+b.problem+" · showing "+b.view, pal.Rose, pal.Bg, vt.AttrBold)
		y++
	}
	headMarked := false
	for _, r := range b.head {
		if y >= bottom {
			break
		}
		rowY := y
		h := r.draw(f, a.X, y, right, bottom, pal.Bg)
		if !headMarked && h > 0 && r.showsRecord() {
			scr.MarkRecord(b.root, render.Rect{X: a.X, Y: rowY, W: a.W, H: h})
			headMarked = true
		}
		y += h
	}
	y += f.Inset.Draw(b.root.Ref(), render.Rect{X: a.X, Y: y, W: a.W, H: bottom - y - 5}) + 1
	room := max(1, bottom-1-y)

	drawn, last := 0, -1
	for i := max(0, f.Top); i < len(b.rows) && y < bottom; i++ {
		r := b.rows[i]
		if sec := r.in(); sec != last {
			if last != -1 {
				y++
			}
			if h := b.sections[sec]; !h.empty() {
				if y+2 >= bottom {
					break
				}
				h.draw(f, y)
				y += 2
			}
			last = sec
		}
		drawn++
		bg := pal.Bg
		if f.Live && i == f.Cursor {
			bg = pal.FocusBg
			for line := y; line < min(y+r.height(a.W-1, 0), bottom); line++ {
				scr.FillRect(render.Rect{X: a.X - 1, Y: line, W: a.W + 2, H: 1}, ' ', pal.Text, bg, 0)
				scr.SetCell(a.X-1, line, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
			}
		}
		rowY := y
		h := r.draw(f, a.X+1, y, right, bottom, bg)
		if h > 0 && r.showsRecord() && !r.below(b.root.Ref()).IsZero() {
			scr.MarkRecord(r.record(), render.Rect{X: a.X + 1, Y: rowY, W: right - (a.X + 1), H: h})
		}
		y += h
		if i == f.Cursor {
			y += f.Inset.Draw(r.below(b.root.Ref()), render.Rect{X: a.X, Y: y, W: a.W, H: room - 3})
		}
	}
	return drawn
}

// Below is the record whose inset goes under spot i: the spot's own record, unless that is
// the record the whole view shows, whose inset goes under the head.
func (b Bound) Below(i int) domain.Ref {
	if i < 0 || i >= len(b.rows) {
		return domain.Ref{}
	}
	return b.rows[i].below(b.root.Ref())
}

// row is one row of a view: a line of cells, a text of several lines, a rule or a dot
// strip. In a section it is also a spot.
type row struct {
	kind    string
	name    string
	tight   bool
	cells   []cell
	text    string
	shown   string // text, with its references as pills
	color   string
	lines   int
	attrs   vt.Attr
	section int
	rec     domain.Record
	prop    string
	open    domain.Ref
	home    domain.Ref
	change  *domain.ChangeSet
	file    *domain.ChangedFile
	source  domain.FileSource
	enter   action
}

func (r row) in() int     { return r.section }
func (r row) empty() bool { return r.kind == "line" && len(r.cells) == 0 }

func (r row) isDots() bool { return r.kind == "dots" }
func (r row) hasAction(i int) bool {
	return i >= 0 && slices.ContainsFunc(r.cells, func(c cell) bool { return c.isAction(i) })
}

func (r row) record() domain.Record { return r.rec }

// showsRecord is false for a dot strip and a rule, which say nothing of the row's record.
func (r row) showsRecord() bool { return r.kind != "dots" && r.kind != "rule" }

func (r row) shows(match func(string) bool) bool {
	return r.text != "" && match(r.text) || slices.ContainsFunc(r.cells, func(c cell) bool { return c.said() != "" && match(c.said()) })
}

func (r row) spot() Spot {
	return Spot{rec: r.rec, prop: r.prop, open: r.open, home: r.home, change: r.change, file: r.file, source: r.source, enter: r.enter}
}

func (r row) below(root domain.Ref) domain.Ref {
	if r.rec.Ref() == root {
		return domain.Ref{}
	}
	return r.rec.Ref()
}

func (r row) wrapped(w int) []textLine {
	lines := markdownTop(r.shown, w, r.lines, r.tight)
	if r.lines > 0 && len(lines) > r.lines && r.tight {
		lines = lines[:r.lines] // a tight text ends its last line with the mark
		last := &lines[r.lines-1]
		last.text, last.spans = strings.TrimRight(last.text, " ")+" …", append(last.spans, inlineSpan{text: " …"})
		if len(last.spans) == 1 {
			last.spans = nil
		}
	} else if r.lines > 0 && len(lines) > r.lines {
		lines = append(lines[:r.lines-1], textLine{text: "…", tone: "muted"})
	}
	return lines
}

func (r row) height(w, dotRows int) int {
	switch r.kind {
	case "dots":
		return dotRows
	case "markdown":
		return max(1, len(r.wrapped(w)))
	}
	return 1
}

// draw paints the row at x, y and returns the lines it took.
func (r row) draw(f Frame, x, y, right, bottom int, bg vt.Color) int {
	scr, pal := f.Screen, f.Palette
	switch r.kind {
	case "dots":
		rows := DotRows(f.Dots, f.DotOptions)
		if rows > 0 {
			opts := f.DotOptions
			opts.RowBG, opts.EmptyHint = bg, ""
			onBar := f.DotBar && f.FocusedDot == nil
			if onBar {
				opts.RowBG = pal.FocusBg
				scr.FillRect(render.Rect{X: x - 1, Y: y, W: right - x + 1, H: 1}, ' ', pal.Text, pal.FocusBg, 0)
				scr.SetCell(x-1, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: pal.FocusBg, Width: 1})
			}
			end := render.DrawDotStrip(scr, x, y, right-x, f.Dots, pal, opts)
			if onBar && end+2 < right {
				scr.DrawTruncated(end+2, y, right-end-2, "enter browse · esc leave", pal.Focus, pal.FocusBg, vt.AttrBold)
			}
		}
		if rows == 2 && f.FocusedDot != nil {
			render.DrawDotDetail(scr, x, y+1, right-x, *f.FocusedDot, pal, bg)
		}
		return rows
	case showsFile:
		r.drawFile(f, x, y, right, bg)
	case "rule":
		scr.DrawHLine(x, y, right-x, pal.Border, bg)
	case "markdown":
		lines := r.wrapped(right - x)
		for i, l := range lines {
			if y+i >= bottom {
				break
			}
			fg, attrs := paint(pal, r.color), r.attrs
			if l.tone != "" {
				fg = paint(pal, l.tone)
			}
			if l.bold {
				attrs |= vt.AttrBold
			}
			drawLine(l, scr, x, y+i, right-x, fg, bg, attrs, pal)
		}
		return max(1, len(lines))
	default:
		focusAction, bg := chip.BarFocus(scr, x, y, right, pal, bg, f.Actions, r.hasAction(f.Actions.Index))
		for _, c := range r.cells {
			x = c.draw(scr, x, y, right, pal, bg, focusAction)
		}
	}
	return 1
}

// spotMark is one square in a spots cell.
type spotMark struct {
	glyph string
	color string
}

// cell is one value in a line. width is its column (negative: all but that many of the
// columns left), max the most a value without a column may take (negative likewise).
type cell struct {
	kind  string
	text  string
	color string
	marks []spotMark
	width int
	max   int
	gap   int
	right bool
	attrs vt.Attr
	act   chip.Ref
}

func (c cell) isAction(i int) bool { return c.act.Action != "" && c.act.Index == i }

// draw paints the cell after its gap and returns where the next one starts.
func (c cell) draw(scr *render.Screen, x, y, right int, pal render.Palette, bg vt.Color, focusAction int) int {
	x += c.gap
	room := right - x
	box := c.width
	if box < 0 {
		box = max(0, room+box)
	}
	fg := paint(pal, c.color)
	switch c.kind {
	case "badge", "button":
		return chip.Draw(scr, x, y, right, pal, chip.Style{Label: c.text, Button: c.kind == "button", Bold: c.attrs&vt.AttrBold != 0, Max: c.max, FG: fg, Ref: c.act, Focused: focusAction >= 0 && c.act.Index == focusAction})
	case "spots":
		for _, m := range c.marks {
			if x >= right {
				break
			}
			mark := m.glyph
			var tone vt.Color
			if status, ok := strings.CutPrefix(m.color, "spot:"); ok {
				var known bool
				tone, known = pal.SpotColor(status)
				if mark == "" {
					if known {
						mark = "▪"
					} else {
						mark = "▫"
					}
				}
			} else {
				tone = paint(pal, m.color)
				if mark == "" {
					mark = "▪"
				}
			}
			x = scr.DrawText(x, y, right-x, mark, tone, bg, 0)
		}
		return x
	case "glyph":
		scr.DrawText(x, y, min(box+1, room), c.text, fg, bg, c.attrs)
		return x + box
	}
	if c.width != 0 {
		at := x
		if c.right {
			at = x + max(0, box-runewidth.StringWidth(c.text))
		}
		scr.DrawTruncated(at, y, box-(at-x), c.text, fg, bg, c.attrs)
		return x + box
	}
	if c.max > 0 {
		room = min(room, c.max)
	} else if c.max < 0 {
		room = max(12, room+c.max)
	}
	return scr.DrawTruncated(x, y, room, c.text, fg, bg, c.attrs)
}

// paint is a colour by name. The focus colours have no name here: they belong to focus.
func paint(pal render.Palette, name string) vt.Color {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "text":
		return pal.Text
	case "muted":
		return pal.Muted
	case "dim":
		return pal.TextDim
	case "border":
		return pal.Border
	}
	if status, ok := strings.CutPrefix(name, "spot:"); ok {
		tone, _ := pal.SpotColor(status)
		return tone
	}
	return pal.SemanticColor(name)
}

// textLine is one wrapped line of a text.
type textLine struct {
	text, tone string
	bold       bool
	spans      []inlineSpan // of text, when part of it is bold or code
}

// markdown wraps a text to w columns. It is plain reading text: headings are bold, code
// and quotes are toned down, and **bold** and `code` inside a line lose their marks and keep
// their look on every line they wrap to. Code blocks and tables keep their spaces.
func markdown(text string, w int) []textLine { return markdownTop(text, w, 0, false) }

// markdownTop is markdown that stops soon after limit lines (0: no limit), so that a card
// does not lay out a whole long answer. tight leaves the blank lines out.
func markdownTop(text string, w, limit int, tight bool) []textLine {
	if lines, ok := readFileBlock(text, w); ok {
		return lines
	}
	var out []textLine
	code := false
	for _, raw := range tables(strings.Split(strings.ReplaceAll(strings.TrimSpace(text), "\r\n", "\n"), "\n")) {
		trim := strings.TrimSpace(raw)
		l := textLine{}
		table := false
		switch {
		case strings.HasPrefix(raw, tableRow), strings.HasPrefix(raw, tableHead):
			table, l.bold = true, strings.HasPrefix(raw, tableHead)
			raw = raw[len(tableRow):]
		case strings.HasPrefix(trim, "```"):
			code = !code
			continue
		case code:
			l.tone = "emerald"
		case strings.HasPrefix(trim, "#"):
			raw, l.bold, l.tone = strings.TrimSpace(strings.TrimLeft(trim, "#")), true, "cyan"
		case strings.HasPrefix(trim, ">"):
			l.tone = "muted"
		}
		var wrapped []string
		var spans [][]inlineSpan
		indent := min(len(raw)-len(strings.TrimLeft(raw, " ")), w/3)
		if code || table {
			wrapped, _, _ = render.WrapCells(strings.ReplaceAll(strings.TrimRight(raw, " \t"), "\t", "    "), 0, w)
			indent = 0
		} else {
			marked := inlineSpans(raw)
			wrapped = render.Wrap(plainText(marked), w-indent)
			if len(marked) > 1 || (len(marked) == 1 && marked[0].look != "") {
				spans = carryPills(spreadSpans(marked, wrapped))
			}
		}
		// After the spans have got their letters: this adds marks that the spans do not know.
		wrapped = refpill.Carry(wrapped)
		if len(wrapped) == 0 {
			wrapped = []string{""}
		}
		pad := strings.Repeat(" ", indent)
		if limit > 0 && len(out) > limit {
			break
		}
		for i, line := range wrapped {
			if tight && strings.TrimSpace(line) == "" {
				continue
			}
			tl := textLine{text: line, tone: l.tone, bold: l.bold}
			if line != "" {
				tl.text = pad + line
				if i < len(spans) && l.tone == "" {
					tl.spans = append([]inlineSpan{{text: pad}}, spans[i]...)
				}
			}
			out = append(out, tl)
		}
	}
	return out
}
