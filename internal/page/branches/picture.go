package branches

import (
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// Rows is how many rows a line has: two, with the names above the dots, or one when there are too
// many lines for that.
func (w *Walker) Rows() int {
	if len(w.lines.Shown)*2+1 > w.height {
		return 1
	}
	return 2
}

// names is what the layout has to know about the words.
func (w *Walker) names() Names {
	points := w.points
	standing := map[int]bool{}
	for i, l := range w.lines.Shown {
		standing[l.Left], standing[l.Merge], standing[w.tip(i)] = true, true, true
	}
	for _, p := range points {
		standing[p.Node] = standing[p.Node] || !p.Moves
	}
	for _, b := range w.graph.Branches() {
		// A branch of a remote is worth a dot when its own line is shown.
		if !b.Remote || slices.ContainsFunc(w.lines.Shown, func(l Line) bool { return l.Name == localName(b.Name) }) {
			standing[w.graph.Find(b.Hash)] = true
		}
	}
	return Names{
		Above:    func(node int) string { return pointNames(points, node, false) },
		Centred:  w.Rows() == 2,
		Standing: func(node int) bool { return standing[node] },
	}
}

// pointNames are the names of a dot. moves picks those that follow the cursor: the layout keeps no
// room for them, or the picture would move.
func pointNames(points []Point, node int, moves bool) string {
	var out []string
	for _, p := range points {
		if p.Node == node && p.Moves == moves {
			out = append(out, p.Name)
		}
	}
	return strings.Join(out, " = ")
}

// arrange makes the layout. gap 0 lets it choose how wide.
func (w *Walker) arrange(gap int) {
	w.layout = MakeLayoutOpt(w.graph, w.lines.Shown, w.room, gap, w.names(), w.opened, w.options.NoFold)
	if w.mirrored {
		w.layout = w.layout.Mirrored()
	}
}

// SetScrolloff updates the horizontal scrolloff margin (in dots, from ui.scrolloff).
func (w *Walker) SetScrolloff(scrolloff int) {
	scrolloff = max(0, scrolloff)
	if w.scrolloff == scrolloff {
		return
	}
	w.scrolloff = scrolloff
	if w.layout != nil {
		w.scroll()
	}
}

// scroll keeps the cursor in sight. When it is, nothing moves.
func (w *Walker) scroll() {
	w.fresh = false
	at, _ := w.layout.Of(w.cursor)
	w.x = w.layout.ScrolledWith(w.x, w.room, w.scrolloff, at)
	w.y = ScrolledRows(w.y, w.height, len(w.lines.Shown), w.Rows(), at.Line)
}

// open chooses where the picture begins: as many large dots in sight as can be, and the cursor.
func (w *Walker) open() {
	last := max(0, w.layout.Width()-w.room)
	half := func(node int) int {
		n := max(4, len([]rune(pointNames(w.points, node, false)))/2+2)
		if also := pointNames(w.points, node, true); also != "" { // it may have to stand aside
			n = max(n, len([]rune(also))+4)
		}
		return n
	}
	seen := func(node, from int) bool {
		at, _ := w.layout.Of(node)
		return at.X-from >= half(node) && at.X-from < w.room-half(node)
	}
	best, x := none, 0
	for _, p := range append(w.Points(), Point{Node: w.cursor}) {
		at, _ := w.layout.Of(p.Node)
		small, big := half(p.Node)+6, max(tailRoom, half(p.Node))+6
		for _, from := range []int{at.X - small, at.X - w.room + big, at.X - big, at.X - w.room + small} {
			from = max(0, min(from, last))
			n := 0
			for _, q := range w.points {
				if seen(q.Node, from) {
					n++
				}
			}
			if seen(w.cursor, from) && n > best {
				best, x = n, from
			}
		}
	}
	w.x = x
	w.scroll()
	w.fresh = true
}

// Resize says how many columns and rows there are for the dots.
func (w *Walker) Resize(room, height int) {
	room, height = max(20, room), max(3, height)
	if room == w.room && height == w.height {
		return
	}
	col := w.onScreen()
	w.room, w.height, w.column = room, height, none
	w.arrange(0)
	if w.fresh {
		w.open()
		return
	}
	w.stay(min(col, room))
	w.scroll()
}

// onScreen is the column of the cursor as you see it.
func (w *Walker) onScreen() int {
	at, _ := w.layout.Of(w.cursor)
	return at.X - w.x
}

// stay scrolls so that the cursor is at a column of the screen, whatever happened to the layout.
func (w *Walker) stay(col int) {
	at, _ := w.layout.Of(w.cursor)
	w.x = at.X - col
}

// Flip mirrors the picture where it stands. The commits, the pins and the range stay.
func (w *Walker) Flip() {
	at, _ := w.layout.Of(w.cursor)
	col := w.onScreen()
	w.mirrored, w.column = !w.mirrored, none
	w.arrange(w.layout.Gap())
	w.stay(w.room - col - at.W)
	w.scroll()
	w.note = "Oldest left, newest right"
	if w.mirrored {
		w.note = "Newest left, oldest right"
	}
}

// Fold opens the fold under the cursor, or closes the run that the cursor is in.
func (w *Walker) Fold() {
	w.note = ""
	at, ok := w.layout.Of(w.cursor)
	if !ok {
		return
	}
	line := w.lines.Shown[at.Line]
	if at.Fold() {
		w.cursor = line.Dots[at.First]
		w.opened[w.cursor] = true
		w.refold()
		return
	}
	for _, run := range Runs(line, w.names().Standing) {
		if at.First >= run[0] && at.First <= run[1] && w.layout.Gap() == leastGap {
			for _, n := range line.Dots[run[0] : run[1]+1] {
				delete(w.opened, n)
			}
			w.cursor = line.Dots[run[1]]
			w.refold()
			return
		}
	}
	w.note = "Nothing to fold here: only long runs of plain commits are folded"
}

// refold makes the layout again. All that is older stays where it is on the screen.
func (w *Walker) refold() {
	before := w.layout.Width()
	w.arrange(w.layout.Gap())
	if w.mirrored {
		w.x += w.layout.Width() - before
	}
	w.column = none
	w.scroll()
}

// All shows all branches, or folds the older ones again. The cursor stays at its column.
func (w *Walker) All() {
	w.all, w.note = !w.all, ""
	w.renew(w.graph)
}

// SetGraph goes on with a newer graph: the cursor, the pins and what you see stay with their
// commits.
func (w *Walker) SetGraph(graph *domain.CommitGraph) {
	if graph != w.graph {
		w.renew(graph)
	}
}

// SetOptions takes other settings. The picture turns only when the setting itself was changed:
// Flip can be ahead of it.
func (w *Walker) SetOptions(options Options) {
	was := w.options
	w.options = options
	if !slices.Equal(was.Comparisons, options.Comparisons) {
		w.chosen = none
	}
	if was.Lines != options.Lines || was.Folder != options.Folder || was.NoFold != options.NoFold {
		w.renew(w.graph)
	}
	if options.HasScrolloff {
		w.SetScrolloff(options.Scrolloff)
	}
	if was.Folder != options.Folder && len(w.pins) == 0 && w.shown(w.head()) {
		w.GoTo(w.head())
	}
	if was.NewestLeft != options.NewestLeft && options.NewestLeft != w.mirrored {
		w.Flip()
	}
}

func (w *Walker) renew(graph *domain.CommitGraph) {
	old, col := w.graph, w.onScreen()
	name := func(line int) string { return w.lines.Shown[max(0, line)].Name }
	mine, at := name(w.mine), name(w.lineOf(w.cursor))
	w.graph = graph
	w.makeLines()
	named := func(name string) int {
		return slices.IndexFunc(w.lines.Shown, func(l Line) bool { return l.Name == name })
	}
	if w.mine = named(mine); w.mine <= 0 {
		w.mine = w.newest()
	}
	same := func(node int) int { return sameCommit(old, graph, node) }
	if w.cursor = same(w.cursor); !w.shown(w.cursor) { // it is gone, for example after a rebase
		w.cursor = graph.MainAt()
		if i := named(at); i > 0 {
			w.cursor = w.tip(i)
		}
	}
	kept := func(pins []int) []int {
		var out []int
		for _, p := range pins {
			if p = same(p); w.shown(p) {
				out = append(out, p)
			}
		}
		return out
	}
	if w.pins, w.last = kept(w.pins), kept(w.last); len(w.pins) == 0 {
		w.turned = false
	}
	w.chosenAt = [2]int{same(w.chosenAt[0]), same(w.chosenAt[1])}
	if w.mine > 0 && w.chosenAt[1] != w.tip(w.mine) {
		w.chosen = none // the branch has a newer head: the name is no longer true
	}
	w.from, w.foundIn = same(w.from), none
	opened := map[int]bool{}
	for n := range w.opened {
		opened[same(n)] = true
	}
	w.opened, w.column = opened, none
	w.follow()
	w.findPoints()
	w.arrange(0)
	w.stay(col)
	w.scroll()
}

// sameCommit is the place of a commit, or of the unsaved work of a worktree, in another graph.
func sameCommit(old, graph *domain.CommitGraph, node int) int {
	if node < 0 || old == graph {
		return node
	}
	if f, ok := old.Unsaved(node); ok {
		if n := graph.UnsavedOf(f.Branch); n >= 0 {
			return n
		}
		return graph.Find(f.Head)
	}
	return graph.Find(old.Commit(node).Hash)
}
