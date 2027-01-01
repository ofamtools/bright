package view

import (
	"slices"
	"strings"

	"github.com/mattn/go-runewidth"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mdcomp"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view/chip"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/sectionhead"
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
	// Under is the height of what stands directly below the record's name in the head, and
	// DrawUnder paints it there.
	Under     int
	DrawUnder func(x, y, w int)
	// Name is the text of the record's name, and NameAt gets the column that it is drawn at.
	Name   string
	NameAt *int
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

// WithoutEmptyProperties returns the view without property spots whose value on the
// record is unset or empty, leaving non-property rows and populated properties intact.
func (b Bound) WithoutEmptyProperties() Bound {
	rows := b.rows
	b.rows = make([]row, 0, len(rows))
	for _, r := range rows {
		if !r.isEmptyProperty() {
			b.rows = append(b.rows, r)
		}
	}
	return b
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

// DotRows is the number of lines a dot strip takes: none, the strip rows, or the strip
// rows plus the line that describes its focused dot.
func DotRows(dots []domain.DotSpec, opts render.DotRenderOptions) int {
	strip := dotstrip.Rows(dots, opts)
	if strip == 0 {
		return 0
	}
	if opts.FocusIdx >= 0 && opts.FocusIdx < len(dots) && !opts.Loading {
		return strip + 1
	}
	return strip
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
	headMarked, under, nameX := false, f.Under, a.X+2
	f.Name, f.NameAt = b.root.Title(), &nameX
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
		if headMarked && under > 0 && y < bottom {
			f.DrawUnder(nameX, y, right-nameX)
			y, under = y+under, 0
		}
	}
	if under > 0 && y < bottom {
		f.DrawUnder(nameX, y, right-nameX)
		y += under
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
	kind       string
	name       string
	tight      bool
	style      MarkdownStyle
	cells      []cell
	sectionHdr *sectionhead.Header
	text       string
	shown      string // text, with its references as pills
	color      string
	lines      int
	attrs      vt.Attr
	section    int
	rec        domain.Record
	prop       string
	open       domain.Ref
	home       domain.Ref
	change     *domain.ChangeSet
	file       *domain.ChangedFile
	source     domain.FileSource
	enter      action
}

func (r row) in() int     { return r.section }
func (r row) empty() bool { return r.kind == "line" && len(r.cells) == 0 }

func (r row) isDots() bool { return r.kind == "dots" }
func (r row) hasAction(i int) bool {
	return i >= 0 && slices.ContainsFunc(r.cells, func(c cell) bool { return c.isAction(i) })
}

func (r row) record() domain.Record { return r.rec }

// isEmptyProperty is true for a row that shows a property without a value.
func (r row) isEmptyProperty() bool {
	if r.prop == "" {
		return false
	}
	raw, ok := r.rec.Prop(r.prop)
	return !ok || raw == nil || strings.TrimSpace(domain.FormatValue(raw)) == ""
}

// showsRecord is false for a dot strip, rule, or section header, which say nothing of the row's record.
func (r row) showsRecord() bool {
	return r.kind != "dots" && r.kind != "rule" && r.kind != showsSectionHeader
}

func (r row) shows(match func(string) bool) bool {
	return r.text != "" && match(r.text) || r.sectionHeaderMatches(match) || slices.ContainsFunc(r.cells, func(c cell) bool { return c.said() != "" && match(c.said()) })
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
	lines := markdownWith(r.shown, w, r.lines, r.tight, r.style)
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
	case showsSectionHeader:
		return r.sectionHeaderHeight()
	}
	return 1
}

// draw paints the row at x, y and returns the lines it took.
func (r row) draw(f Frame, x, y, right, bottom int, bg vt.Color) int {
	scr, pal := f.Screen, f.Palette
	switch r.kind {
	case "dots":
		stripRows := dotstrip.Rows(f.Dots, f.DotOptions)
		rows := DotRows(f.Dots, f.DotOptions)
		avail := bottom - y
		if rows == 0 || avail <= 0 {
			return 0
		}
		// The line about the focused dot keeps its place when the strip has to get shorter.
		hasDetail := rows > stripRows && f.FocusedDot != nil && avail >= 2
		if hasDetail {
			stripRows = min(stripRows, avail-1)
		} else {
			stripRows = min(stripRows, avail)
		}
		opts := f.DotOptions
		opts.RowBG, opts.EmptyHint = bg, ""
		if f.DotBar && f.FocusedDot == nil {
			dotstrip.DrawBar(scr, x, y, right-x, stripRows, f.Dots, pal, opts)
		} else {
			dotstrip.Draw(scr, x, y, right-x, stripRows, f.Dots, pal, opts)
		}
		if hasDetail {
			render.DrawDotDetail(scr, x, y+stripRows, right-x, *f.FocusedDot, pal, bg)
		}
		return min(rows, avail)
	case showsFile:
		r.drawFile(f, x, y, right, bg)
	case showsSectionHeader:
		return r.drawSectionHeader(f, x, y, right, bottom, bg)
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
			if l.italic {
				attrs |= vt.AttrItalic
			}
			drawLine(l, scr, x, y+i, right-x, fg, bg, attrs, pal)
		}
		return max(1, len(lines))
	default:
		focusAction, bg := chip.BarFocus(scr, x, y, right, pal, bg, f.Actions, r.hasAction(f.Actions.Index))
		for _, c := range r.cells {
			if at, says := c.says(f.Name, x); says && f.NameAt != nil {
				*f.NameAt = at
			}
			x = c.draw(scr, x, y, right, pal, bg, focusAction)
		}
	}
	return 1
}

// spotMark is one square in a spots cell.
type spotMark struct {
	glyph string
	color string
	fill  bool
	open  domain.Ref // the record the spot stands for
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

// says reports whether the cell holds text, and the column that it starts at from x.
func (c cell) says(text string, x int) (int, bool) { return x + c.gap, c.text == text }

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
	text, tone     string
	bold           bool
	italic, raised bool
	spans          []inlineSpan // of text, when part of it has a look of its own
}

// markdown lays out text in w columns as Markdown.
func markdown(text string, w int, style MarkdownStyle) []textLine {
	return markdownWith(text, w, 0, false, style)
}

// markdownWith lays out text stopping soon after limit lines (0: unlimited). tight omits blank
// lines, and the style Minimal leaves the block components out.
func markdownWith(text string, w, limit int, tight bool, style MarkdownStyle) []textLine {
	if lines, ok := readFileBlock(text, w, style); ok {
		return lines
	}
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil
	}
	return fromMDLines(mdcomp.Render(trimmed, mdcomp.Options{
		Width:      w,
		Limit:      limit,
		Tight:      tight,
		Simple:     style == Minimal,
		Highlight:  highlightCode,
		FileRender: fileBlocksIn(style),
	}))
}
