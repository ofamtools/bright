package branches

import (
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"

	"github.com/mattn/go-runewidth"
)

// picture draws the lines of dots. Everything in it goes by the columns of the layout, so it is
// the same code whichever way the commits go.
type picture struct {
	screen  *render.Screen
	pal     render.Palette
	walk    *Walker
	layout  *Layout
	lines   Lines
	points  []Point
	pins    []int
	in      map[int]bool // the commits of the range
	atWork  map[string]string
	letters map[int]string // they stand on the dots while you choose one

	area   render.Rect
	names  int // the width of the names
	x0, x1 int // the columns for dots
	y0, y1 int
	sx, sy int // scrolled so far
	rows   int
}

func newPicture(c page.Canvas, w *Walker, atWork map[string]string, letters map[int]string, at plan) *picture {
	p := &picture{
		screen: c.Screen, pal: c.Palette, walk: w, layout: w.Layout(), lines: w.Lines(), points: w.Points(), pins: w.Pins(),
		in: map[int]bool{}, atWork: atWork, letters: letters, area: at.tree, names: at.names, rows: w.Rows(),
	}
	p.sx, p.sy = w.Scroll()
	p.x0, p.x1 = at.tree.X+at.names+3, at.tree.X+at.tree.W
	p.y0, p.y1 = at.tree.Y+1, at.tree.Y+1+at.shown
	if sel := w.Selected(); !sel.One {
		for _, n := range sel.Range.Commits {
			p.in[n] = true
		}
	}
	return p
}

// NamesWidth returns the left label column width for w inside a workspace of width totalW.
func NamesWidth(w *Walker, totalW int) int {
	if w == nil {
		return 11
	}
	names := 0
	for _, l := range w.Lines().Shown {
		names = max(names, runewidth.StringWidth(l.Name))
	}
	return max(11, min(names, 30, totalW/4))
}

// ShownRows returns how many terminal rows the branch lines of w occupy inside maxH rows.
func ShownRows(w *Walker, maxH int) int {
	if w == nil {
		return 0
	}
	lines := w.Lines().Shown
	rows := 2
	if len(lines)*2+1 > maxH {
		rows = 1
	}
	return min(maxH, len(lines)*rows+rows-1)
}

// DrawTree renders a Walker's horizontal branch timeline inside area using Compare's exact picture.
func DrawTree(c page.Canvas, w *Walker, area render.Rect, namesW, shownRows int) {
	if w == nil || area.W < 20 || area.H < 3 {
		return
	}
	at := plan{tree: area, names: namesW, shown: shownRows}
	newPicture(c, w, nil, nil, at).draw()
}

func (p *picture) draw() {
	p.axis()
	for i := len(p.lines.Shown) - 1; i > 0; i-- { // the nearest ones last, over the others
		p.join(i)
	}
	for i := range p.lines.Shown {
		p.line(i)
	}
	p.dots()
	p.words()
	p.workers()
	p.marks()
	p.cursor()
	p.aside()
	p.titles()
	p.more()
}

func (p *picture) y(line int) int { return p.y0 + line*p.rows + p.rows - 1 - p.sy }

func (p *picture) inside(x, y int) bool { return x >= p.x0 && x < p.x1 && y >= p.y0 && y < p.y1 }

// put draws one character at a column of the layout.
func (p *picture) put(x, y int, r rune, fg vt.Color, attr vt.Attr) {
	if x += p.x0 - p.sx; p.inside(x, y) {
		p.screen.SetCell(x, y, vt.Cell{Rune: r, FG: fg, BG: p.pal.Bg, Attrs: attr, Width: 1})
	}
}

func (p *picture) text(x, y int, text string, fg vt.Color, attr vt.Attr) {
	for i, r := range []rune(text) {
		p.put(x+i, y, r, fg, attr)
	}
}

// at is what stands at a column of the layout, or 0.
func (p *picture) at(x, y int) rune {
	if x += p.x0 - p.sx; p.inside(x, y) {
		if r := p.screen.CellAt(x, y).Rune; r != ' ' {
			return r
		}
	}
	return 0
}

func (p *picture) color(line int) vt.Color {
	all := []vt.Color{p.pal.Violet, p.pal.Orange, p.pal.Emerald, p.pal.Teal, p.pal.Gold, p.pal.Rose, p.pal.Sky}
	if line == 0 {
		return p.pal.Blue
	}
	return all[(line-1)%len(all)]
}

// dim is a colour that is half gone into the background, so that the dots stand out.
func (p *picture) dim(line int) vt.Color {
	col := p.color(line)
	return render.BlendColor(p.pal.Bg, col, 50, col)
}

func (p *picture) write(x, y, end int, text string, fg vt.Color, attr vt.Attr) int {
	return p.screen.DrawTruncated(x, y, max(0, end-x), text, fg, p.pal.Bg, attr)
}

// axis says which side is older, and when the dots below it were made.
func (p *picture) axis() {
	left, right := "older", "newer"
	if p.walk.Mirrored() {
		left, right = right, left
	}
	if p.sx > 0 {
		left += ", more"
	}
	room := p.x1 - p.x0
	if p.sx < p.layout.Width()-room {
		right = "more, " + right
	}
	right += " ▸"
	p.write(p.area.X, p.area.Y, p.x0-1, "◂ "+left, p.pal.TextDim, 0)
	last := p.x1 - runewidth.StringWidth(right)
	for _, d := range p.layout.Dates() {
		if x := d.X - p.sx + p.x0; x >= p.x0 && x+len(d.Text) < last-1 {
			p.write(x, p.area.Y, last, d.Text, p.pal.Muted, 0)
		}
	}
	p.write(last, p.area.Y, p.x1, right, p.pal.TextDim, 0)
}

// run draws a line between two columns. A part of the range is heavy.
func (p *picture) run(from, to, y, line int, on, unsaved bool) {
	r, fg := '─', p.dim(line)
	if on {
		r, fg = '━', p.pal.Focus
	}
	if unsaved {
		r = '┄'
	}
	for x := from; x < to; x++ {
		r := r
		if old := p.at(x, y); old == '│' || old == '┃' {
			r = '┼'
		}
		p.put(x, y, r, fg, 0)
	}
}

// between is the free room between two stops, whichever is at the left.
func between(a, b Stop) (from, to int) {
	if a.X > b.X {
		a, b = b, a
	}
	return a.X + a.W, b.X
}

func (p *picture) unsaved(node int) bool {
	_, ok := p.walk.Unsaved(node)
	return ok
}

// line draws what is between the dots of one branch, and its folds.
func (p *picture) line(i int) {
	l, y := p.lines.Shown[i], p.y(i)
	stops := p.layout.Line(i)
	for k, at := range stops {
		first := at.Node
		if !at.Beside {
			first = l.Dots[at.First]
		}
		if k > 0 {
			from, to := between(stops[k-1], at)
			p.run(from, to, y, i, p.in[first], p.unsaved(first))
		}
		if at.Fold() {
			fg := p.dim(i)
			if slices.ContainsFunc(l.Dots[at.First:at.Last+1], func(n int) bool { return p.in[n] }) {
				fg = p.pal.Focus
			}
			p.text(at.X, y, fmt.Sprintf("·%d·", at.Last-at.First+1), fg, 0)
		}
	}
}

// side is the character for a corner, or the one that looks the other way.
func (p *picture) side(right, left rune) rune {
	if p.walk.Mirrored() {
		return left
	}
	return right
}

func (p *picture) down(x, from, to int, line int, on bool) {
	r, fg := '│', p.dim(line)
	if on {
		r, fg = '┃', p.pal.Focus
	}
	for y := from + 1; y < to; y++ {
		p.put(x, y, r, fg, 0)
	}
}

// join draws where a branch left another line, and where it came back.
func (p *picture) join(i int) {
	l, y := p.lines.Shown[i], p.y(i)
	stops := p.layout.Line(i)
	ink := func(on bool) vt.Color {
		if on {
			return p.pal.Focus
		}
		return p.dim(i)
	}
	if left, ok := p.layout.Of(l.Left); ok {
		on := p.in[l.Dots[0]]
		p.down(left.X, p.y(l.Parent), y, i, on)
		corner := p.side('╰', '╯')
		if on {
			corner = p.side('┗', '┛')
		}
		if p.at(left.X, y) != 0 {
			corner = p.side('├', '┤')
		}
		p.put(left.X, y, corner, ink(on), 0)
		from, to := between(Stop{X: left.X, W: 1}, stops[0])
		p.run(from, to, y, i, on, p.unsaved(l.Dots[0]))
	}
	if back, ok := p.layout.Of(l.Merge); ok {
		on := p.in[l.Merge] && p.in[l.Dots[len(l.Dots)-1]]
		from, to := between(stops[len(stops)-1], Stop{X: back.X, W: 1})
		p.run(from, to, y, i, on, false)
		above, below, corner := p.y(l.Into), y, p.side('╯', '╰')
		if above > below {
			above, below, corner = below, above, p.side('╮', '╭')
		}
		p.put(back.X, y, corner, ink(on), 0)
		p.down(back.X, above, below, i, on)
	}
}

func (p *picture) stops() []Stop {
	var out []Stop
	for i := range p.lines.Shown {
		out = append(out, p.layout.Line(i)...)
	}
	return out
}

func (p *picture) dots() {
	for _, at := range p.stops() {
		y := p.y(at.Line)
		if x := at.X - p.sx + p.x0; p.inside(x, y) {
			p.screen.AddHit(render.HitZone{Rect: render.Rect{X: x, Y: y, W: at.W, H: 1}, Scope: "page", Kind: "dot", Index: at.Node})
		}
		if at.Fold() {
			continue
		}
		n, pinned := at.Node, slices.Contains(p.pins, at.Node)
		fg := p.color(at.Line)
		switch {
		case pinned:
			fg = p.pal.Gold
		case p.in[n]:
			fg = p.pal.Focus
		case at.Beside:
			fg = p.pal.Orange
		}
		r, attr := '•', vt.Attr(0)
		switch {
		case p.unsaved(n):
			r = '○'
		case pinned || slices.ContainsFunc(p.points, func(q Point) bool { return q.Node == n }):
			r, attr = '●', bold
		case p.walk.Large(n):
			r = '◆'
		}
		p.put(at.X, y, r, fg, attr)
		if letter := p.letters[n]; letter != "" {
			if x := at.X - p.sx + p.x0; p.inside(x, y) {
				p.screen.SetCell(x, y, vt.Cell{Rune: rune(letter[0]), FG: p.pal.Bg, BG: p.pal.Gold, Attrs: bold, Width: 1})
			}
		}
	}
}

func (p *picture) centred() bool { return p.rows == 2 }

// words writes the names at the dots. First those that always stand there, then those of the branch
// under the cursor, where there is room for them.
func (p *picture) words() {
	for _, moving := range []bool{false, true} {
		for _, at := range p.stops() {
			if at.Fold() {
				continue
			}
			name, also := pointNames(p.points, at.Node, false), pointNames(p.points, at.Node, true)
			if moving && also != "" {
				p.also(at.X, p.y(at.Line), name, also)
			} else if !moving && name != "" {
				p.text(p.wordAt(at.X, name), p.wordRow(p.y(at.Line)), name, p.pal.Text, bold)
			}
		}
	}
}

func (p *picture) wordRow(y int) int {
	if p.centred() {
		return y - 1
	}
	return y
}

// wordAt is where a name starts: centred above the dot, or beside it at the newer side.
func (p *picture) wordAt(x int, name string) int {
	n := len([]rune(name))
	switch {
	case p.centred():
		return x - n/2
	case p.walk.Mirrored():
		return x - 1 - n
	}
	return x + 2
}

func (p *picture) free(x, n, y int, lines string) bool {
	for k := x; k < x+n; k++ {
		if r := p.at(k, y); r != 0 && !strings.ContainsRune(lines, r) {
			return false
		}
	}
	return true
}

// also writes the names that follow the cursor. A place where the whole name is in sight is better.
func (p *picture) also(x, y int, name, also string) {
	const lines = "│┃─━┄"
	row, n := p.wordRow(y), len([]rune(also))
	type place struct {
		from       int
		text       string
		free, room int // where nothing else may stand
	}
	var places []place
	fg, attr := p.pal.Text, bold
	if name != "" { // two names at one dot: the first one stays where it is
		fg, attr = p.pal.TextDim, 0
		at := p.wordAt(x, name)
		after := at + len([]rune(name))
		places = []place{{after, " = " + also, after, n + 4}, {at - n - 3, also + " = ", at - n - 4, n + 4}}
	} else {
		from := []int{p.wordAt(x, also)}
		if p.centred() {
			from = append(from, x-n+1, x, x+2, x-n-1)
			for aside := 2; aside <= 12; aside++ { // a name a little aside is better than none
				from = append(from, x-n-aside, x+aside)
			}
		}
		for _, f := range from {
			places = append(places, place{f, also, f - 1, n + 2})
		}
	}
	for _, whole := range []bool{true, false} {
		for _, at := range places {
			left := at.from - p.sx + p.x0
			seen := left >= p.x0 && left+len([]rune(at.text)) <= p.x1
			if (seen || !whole) && p.free(at.free, at.room, row, lines) {
				p.text(at.from, row, at.text, fg, attr)
				return
			}
		}
	}
}

// workers says after the last dot of a branch who is at work there.
func (p *picture) workers() {
	for i, l := range p.lines.Shown {
		who := p.atWork[l.Branch.Name]
		if who == "" || i == 0 || l.Merge >= 0 {
			continue
		}
		who, _, _ = strings.Cut(who, ",")
		who += " at work"
		tip, _ := p.layout.Of(l.Dots[len(l.Dots)-1])
		at := tip.X + tip.W + 1
		if name := pointNames(p.points, tip.Node, false); name != "" && !p.centred() {
			at += len([]rune(name)) + 3
		}
		if room := p.x1 - p.x0 + p.sx - at; room > 0 && !p.walk.Mirrored() {
			who = runewidth.Truncate(who, room, "…")
		}
		if p.walk.Mirrored() {
			at = 2*tip.X - at - len([]rune(who)) + 1
		}
		p.text(at, p.y(i), who, p.pal.Cyan, 0)
	}
}

// marks shows where the pins are.
func (p *picture) marks() {
	for i, n := range p.pins {
		at, ok := p.layout.Of(n)
		if !ok {
			continue
		}
		y := p.y(at.Line)
		if !p.centred() || !p.free(at.X, 1, y+1, "│┃╰╯├┤┗┛┣┫") { // or in a name that stands there
			p.put(at.X-1, y, '▸', p.pal.Gold, bold)
			continue
		}
		// The arrow is always under the dot; its name is where no other name stands.
		p.put(at.X, y+1, '▲', p.pal.Gold, bold)
		for _, text := range []string{fmt.Sprintf(" pin %d", i+1), fmt.Sprintf("pin %d ", i+1), fmt.Sprint(i + 1)} {
			n := len([]rune(text))
			from, room := at.X+1, at.X+1
			if strings.HasSuffix(text, " ") {
				from, room = at.X-n, at.X-n-1
			}
			if p.free(room, n+1, y+1, "│┃") {
				p.text(from, y+1, text, p.pal.Gold, bold)
				break
			}
		}
	}
}

// cursor is a box around its dot or fold.
func (p *picture) cursor() {
	at, _ := p.layout.Of(p.walk.Cursor())
	y := p.y(at.Line)
	for dx := -1; dx <= at.W; dx++ {
		x := at.X + dx + p.x0 - p.sx
		if x < p.x0-1 || x > p.x1 || y < p.y0 || y >= p.y1 {
			continue
		}
		cell, edge := p.screen.CellAt(x, y), true
		switch dx {
		case -1:
			cell = vt.Cell{Rune: '[', Width: 1}
		case at.W:
			cell = vt.Cell{Rune: ']', Width: 1}
		default:
			edge = false
		}
		if edge || p.letters[at.Node] == "" {
			cell.FG, cell.BG, cell.Attrs = p.pal.Text, p.pal.FocusBg, bold
		}
		p.screen.SetCell(x, y, cell)
	}
}

// aside says on an empty line at which side its commits are.
func (p *picture) aside() {
	room := p.x1 - p.x0
	left, right := "◂ older", "newer ▸"
	if p.walk.Mirrored() {
		left, right = "◂ newer", "older ▸"
	}
	for i := range p.lines.Shown {
		stops, y := p.layout.Line(i), p.y(i)
		if len(stops) == 0 || !p.free(p.sx, room, y, "│┃") {
			continue
		}
		text, x, step := left, p.sx, 1
		if stops[0].X >= p.sx {
			text, x, step = right, p.sx+room-len([]rune(right)), -1
		}
		for range room / 2 { // beside the lines that go down here
			if p.free(x-1, len([]rune(text))+2, y, "") {
				p.text(x, y, text, p.pal.Muted, 0)
				break
			}
			x += step
		}
	}
}

// titles are the names of the branches before their lines.
func (p *picture) titles() {
	here := p.walk.Line()
	for i := range p.lines.Shown {
		y := p.y(i)
		if y < p.y0 || y >= p.y1 {
			continue
		}
		fg, attr := p.pal.Muted, vt.Attr(0)
		if i == here {
			fg, attr = p.color(i), bold
		}
		p.write(p.area.X, y, p.area.X+p.names+1, p.walk.Title(i), fg, attr)
	}
}

// more says what is not in sight.
func (p *picture) more() {
	var out []string
	if n := p.lines.Older; n > 0 {
		out = append(out, count(n, "older branch")+" with work")
	}
	if n := p.lines.Folded; n > 0 {
		out = append(out, fmt.Sprintf("%d in %s or only on a remote", n, p.walk.Title(0)))
	}
	if n := len(p.lines.Shown)*p.rows + p.rows - 1 - p.sy - (p.y1 - p.y0); n > 0 {
		out = append(out, count((n+p.rows-1)/p.rows, "line")+" below")
	}
	if len(out) == 0 {
		return
	}
	x := p.write(p.area.X, p.y1, p.x1, "▸ "+strings.Join(out, " · "), p.pal.Muted, 0)
	p.write(x, p.y1, p.x1, "  Z", p.pal.TextDim, 0)
}
