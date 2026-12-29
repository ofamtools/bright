package branches

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// Options are what the settings say, and whose HEAD it is.
type Options struct {
	Folder       string // a folder in the worktree that you are in
	Lines        int
	NewestLeft   bool
	NoFold       bool // disable auto-collapsing long runs into [·N·] pills
	Scrolloff    int  // dots kept ahead of cursor before horizontal scrolling
	HasScrolloff bool // distinguishes explicit 0 from unset default (3)
	Comparisons  []domain.Comparison
}

// Point is a large dot with a name.
type Point struct {
	Name, Letter string
	Node         int
	Moves        bool // it belongs to the branch under the cursor
}

// Walker is where you are among the commits, and which range your pins hold. It draws nothing and
// asks git nothing. All directions are those of the screen: right is right, whichever way the
// picture is.
type Walker struct {
	graph    *domain.CommitGraph
	options  Options
	lines    Lines
	layout   *Layout
	all      bool // no line is folded
	mirrored bool

	cursor int
	column int // where up and down want to go, or none
	mine   int // the line whose fork point and remote have a name, or none
	points []Point
	opened map[int]bool
	note   string

	room, height int  // columns and rows for the dots
	scrolloff    int  // horizontal scrolloff in dots (from ui.scrolloff)
	x, y         int  // scrolled so far
	fresh        bool // nothing has moved yet

	pins       []int
	turned     bool // the other side
	chosen     int  // which comparison was chosen, or none
	chosenAt   [2]int
	last       []int // the range before this one
	lastTurned bool

	from    int // where the search began, or none
	foundIn int // the commit whose fold the search opened, or none
}

// NewWalker starts at HEAD.
func NewWalker(graph *domain.CommitGraph, options Options) *Walker {
	so := 3
	if options.HasScrolloff {
		so = max(0, options.Scrolloff)
	}
	w := &Walker{graph: graph, options: options, mirrored: options.NewestLeft, column: none, chosen: none, from: none, foundIn: none, opened: map[int]bool{}, room: 120, height: 20, scrolloff: so, fresh: true}
	w.makeLines()
	w.mine = w.newest()
	w.cursor = graph.MainAt()
	if head := w.head(); w.shown(head) {
		w.cursor = head
	} else if w.mine > 0 {
		w.cursor = w.tip(w.mine)
	}
	w.follow()
	w.findPoints()
	w.arrange(0)
	w.open()
	return w
}

func (w *Walker) head() int { return w.graph.Find(w.graph.Folder(w.options.Folder).Head) }

func (w *Walker) makeLines() {
	keep := max(1, cmp.Or(w.options.Lines, domain.DefaultBranchLines))
	if w.all {
		keep = 0
	}
	w.lines = MakeLines(w.graph, keep, w.graph.Folder(w.options.Folder).Branch)
}

// newest is the line with the latest work, or none. Main is not one of them.
func (w *Walker) newest() int {
	best := none
	for i, l := range w.lines.Shown {
		if i > 0 && (best < 0 || l.Branch.At.After(w.lines.Shown[best].Branch.At)) {
			best = i
		}
	}
	return best
}

// Cursor is the commit that you are on.
func (w *Walker) Cursor() int { return w.cursor }

// Line is the line that you are on, 0 for main.
func (w *Walker) Line() int { return max(0, w.lineOf(w.cursor)) }

// Commit is what stands at a place.
func (w *Walker) Commit(node int) domain.Commit { return w.graph.Commit(node) }

// Unsaved is the worktree whose unsaved work stands at a place.
func (w *Walker) Unsaved(node int) (domain.GraphFolder, bool) { return w.graph.Unsaved(node) }

// Counts are the commits and the branches of the repo.
func (w *Walker) Counts() (commits, branches int) {
	return w.graph.Len(), len(w.graph.Branches())
}

// Note is what the last key could not do, or what it did when that is not on the screen.
func (w *Walker) Note() string { return w.note }

// Lines are the branches that are shown.
func (w *Walker) Lines() Lines { return w.lines }

// Layout is where the dots stand.
func (w *Walker) Layout() *Layout { return w.layout }

// Scroll is the first column and the first row in sight.
func (w *Walker) Scroll() (x, y int) { return w.x, w.y }

// Mirrored reports whether the newest is at the left.
func (w *Walker) Mirrored() bool { return w.mirrored }

// Points are the large dots: what a branch is compared with, and HEAD.
func (w *Walker) Points() []Point { return slices.Clone(w.points) }

// lineOf is the line of a commit, or none.
func (w *Walker) lineOf(node int) int {
	for i, l := range w.lines.Shown {
		if _, ok := slices.BinarySearch(l.Dots, node); ok {
			return i
		}
		for _, n := range l.Beside {
			if n == node {
				return i
			}
		}
	}
	return none
}

func (w *Walker) shown(node int) bool { return node >= 0 && w.lineOf(node) >= 0 }

// tip is the last commit of a line, without what is not saved.
func (w *Walker) tip(line int) int {
	l := w.lines.Shown[line]
	n := l.Dots[len(l.Dots)-1]
	if _, unsaved := w.graph.Unsaved(n); !unsaved {
		return n
	}
	return w.graph.Parents(n)[0]
}

// follow gives the names to the branch under the cursor, but not while a pin is down.
func (w *Walker) follow() {
	if i := w.lineOf(w.cursor); i > 0 && i != w.mine && len(w.pins) == 0 {
		w.mine = i
		w.findPoints()
	}
}

func (w *Walker) findPoints() {
	g := w.graph
	w.points = nil
	add := func(name, letter string, node int, moves bool) {
		if w.shown(node) {
			w.points = append(w.points, Point{Name: name, Letter: letter, Node: node, Moves: moves})
		}
	}
	add("HEAD", "h", w.head(), false)
	here, there := g.Tip(g.Main()), g.Tip("origin/"+g.Main())
	name := g.Main()
	if here >= 0 && there >= 0 && here != there {
		name += " (yours, " + distance(g.AheadBehind(here, there)) + ")"
	}
	if w.mine > 0 {
		add(domain.PointFork, "f", g.ForkPoint(w.tip(w.mine)), true)
	}
	add(name, "m", here, false)
	add("origin/"+g.Main(), "o", there, false)
	if w.mine > 0 {
		b := w.lines.Shown[w.mine].Branch
		if remote := g.PointAt(domain.PointRemote, b.Name, none); remote != there && !b.Remote {
			add(cmp.Or(b.Upstream, "origin/"+b.Name), "r", remote, true)
		}
	}
}

func distance(ahead, behind int) string {
	var out []string
	if ahead > 0 {
		out = append(out, fmt.Sprintf("%d ahead", ahead))
	}
	if behind > 0 {
		out = append(out, fmt.Sprintf("%d behind", behind))
	}
	return strings.Join(out, ", ")
}

// Letters are what goes after the key for a jump. The tips of other branches get those that are
// free.
func (w *Walker) Letters() map[string]int {
	out, taken := map[string]int{}, map[int]bool{}
	for _, p := range w.points {
		out[p.Letter], taken[p.Node] = p.Node, true
	}
	free := strings.Split("abcdegijklnpqstuwxyz", "")
	for i := 1; i < len(w.lines.Shown) && len(free) > 0; i++ {
		if n := w.tip(i); !taken[n] && w.lineOf(n) == i {
			out[free[0]], free = n, free[1:]
		}
	}
	return out
}

// Large reports whether a dot is one of those that Jump stops at.
func (w *Walker) Large(node int) bool {
	i := w.lineOf(node)
	return slices.Contains(w.pins, node) || i > 0 && w.tip(i) == node ||
		slices.ContainsFunc(w.points, func(p Point) bool { return p.Node == node })
}

// ---- moving

// later is the step in time that goes to that side of the screen: 1 is right, -1 is left.
func (w *Walker) later(side int) int {
	if w.mirrored {
		return -side
	}
	return side
}

// moved ends a move: the names follow, and the picture scrolls only if it must.
func (w *Walker) moved(was int) {
	if w.cursor == was && w.note == "" {
		w.note = "There is nothing further that way"
	}
	w.follow()
	w.scroll()
}

// Side goes n dots to the right, or to the left when n is negative. At the end of a line it goes
// on along the line that it left or was merged into.
func (w *Walker) Side(n int) {
	was := w.cursor
	w.note, w.column = "", none
	for range apart(n, 0) {
		if !w.step(w.later(sign(n))) {
			break
		}
	}
	w.moved(was)
}

// Jump goes to the n-th large dot at that side.
func (w *Walker) Jump(n int) {
	was := w.cursor
	w.note, w.column = "", none
	for range apart(n, 0) {
		for w.step(w.later(sign(n))) && !w.Large(w.cursor) {
			continue
		}
	}
	w.moved(was)
}

func sign(n int) int { return cmp.Compare(n, 0) }

func (w *Walker) step(d int) bool {
	at, ok := w.layout.Of(w.cursor)
	if !ok {
		return false
	}
	line := w.lines.Shown[at.Line]
	stops := w.layout.Line(at.Line)
	k := slices.Index(stops, at) + d
	switch {
	case k >= 0 && k < len(stops):
		w.cursor = stops[k].Node
	case d < 0 && line.Left >= 0:
		w.cursor = line.Left
	case d > 0 && line.Merge >= 0:
		w.cursor = line.Merge
	case d < 0:
		w.note = "This is the oldest commit"
		return false
	default:
		w.note = "This is the newest on this line"
		return false
	}
	return true
}

// Down goes n lines down, or up when n is negative, to the dot that is nearest to the column. The
// column is kept: down and then up is the same dot again.
func (w *Walker) Down(n int) {
	was := w.cursor
	line := w.lineOf(was)
	to := max(0, min(line+n, len(w.lines.Shown)-1))
	if to == line {
		w.note = "This is the first line"
		if n > 0 {
			w.note = "This is the last line that is shown"
		}
		return
	}
	w.note = ""
	if w.column < 0 {
		at, _ := w.layout.Of(was)
		w.column = at.X
	}
	at := w.layout.Closest(to, w.column)
	w.cursor = at.Node
	if off := at.X - w.column; apart(off, 0) > 20 {
		side := "right"
		if off < 0 {
			side = "left"
		}
		w.note = fmt.Sprintf("%s has nothing here. Its nearest dot is %d columns to the %s", w.lines.Shown[to].Name, apart(off, 0), side)
	}
	w.moved(was)
}

// End goes to the last dot of the line at the right, or at the left when side is negative.
func (w *Walker) End(side int) {
	was := w.cursor
	w.note, w.column = "", none
	at, ok := w.layout.Of(was)
	if !ok {
		return
	}
	stops := w.layout.Line(at.Line)
	if w.later(sign(side)) < 0 {
		w.cursor = stops[0].Node
	} else {
		w.cursor = stops[len(stops)-1].Node
	}
	w.moved(was)
}

// Page goes along the line by three quarters of the screen, or by a part of that.
func (w *Walker) Page(part float64) {
	was := w.cursor
	w.note, w.column = "", none
	if at, ok := w.layout.Of(was); ok {
		w.cursor = w.layout.Closest(at.Line, at.X+int(part*float64(w.room)*3/4)).Node
	}
	w.moved(was)
}

// GoTo goes to a commit, and opens the fold that hides it.
func (w *Walker) GoTo(node int) bool {
	if !w.shown(node) {
		w.note = "This commit is on a line that is folded"
		return false
	}
	w.note, w.column, w.cursor = "", none, node
	if at, ok := w.layout.Of(node); ok && at.Fold() {
		w.opened[node] = true
		w.refold()
	}
	w.follow()
	w.scroll()
	return true
}

// FocusBranch jumps to a named local or remote branch, expanding folded lines if needed.
func (w *Walker) FocusBranch(name string) bool {
	b, ok := w.graph.Branch(name)
	if !ok {
		return false
	}
	at := w.graph.Find(b.Hash)
	if at < 0 {
		return false
	}
	if !w.shown(at) && !w.all {
		w.All()
	}
	if !w.shown(at) {
		return false
	}
	w.pins, w.turned, w.chosen = nil, false, none
	return w.GoTo(at)
}

// Letter goes to a dot by its letter.
func (w *Walker) Letter(letter string) {
	node, ok := w.Letters()[letter]
	if !ok {
		w.note = "Nothing has the letter " + letter
		return
	}
	mine := w.mine
	w.GoTo(node)
	if (letter == "f" || letter == "r") && mine != w.mine { // these belong to the branch you came from
		w.mine = mine
		w.findPoints()
	}
}

// StartFind notes where a search begins.
func (w *Walker) StartFind() { w.from, w.foundIn = w.cursor, none }

// Find goes to the first branch, tag or commit that has this text in it. It is for each letter
// that is typed: a fold that an earlier letter opened is closed again, and without a text you are
// back where the search began.
func (w *Walker) Find(text string) bool {
	return w.FindWithMatcher(domain.CompileFilterMode(domain.ResolveFilterMode(nil, "substring"), text))
}

// FindWithMatcher jumps to the first branch, tag or commit matching matcher. A search that keeps
// all rows lets every text through, so the jump asks its narrowing form what matches.
func (w *Walker) FindWithMatcher(matcher domain.FilterMatcher) bool {
	if matcher.KeepsRows() {
		matcher = domain.CompileFilterMode(matcher.Spec().Narrowing(), matcher.Query())
	}
	w.note = ""
	if w.foundIn >= 0 {
		delete(w.opened, w.foundIn)
		w.foundIn = none
		w.refold()
	}
	if matcher.IsEmpty() {
		return w.from >= 0 && w.GoTo(w.from)
	}
	at := w.matchWith(matcher)
	if at < 0 {
		w.note = "Nothing here is called " + matcher.Query()
		if w.lines.Older+w.lines.Folded > 0 {
			w.note += ". Z shows the folded branches"
		}
		return false
	}
	if stop, ok := w.layout.Of(at); ok && stop.Fold() {
		w.foundIn = at
	}
	return w.GoTo(at)
}

func (w *Walker) matchWith(matcher domain.FilterMatcher) int {
	for i, l := range w.lines.Shown {
		if _, ok := matcher.MatchText(l.Name); ok {
			return w.tip(i)
		}
	}
	for _, b := range w.graph.Branches() {
		if at := w.graph.Find(b.Hash); w.shown(at) {
			if _, ok := matcher.MatchText(b.Name); ok {
				return at
			}
		}
	}
	for at := w.graph.Len() - 1; at >= 0; at-- {
		c := w.graph.Commit(at)
		if !w.shown(at) {
			continue
		}
		if _, ok := matcher.MatchFields(c.Subject, c.Hash, c.Hash+" "+c.Subject+" "+strings.Join(c.Names, " ")); ok {
			return at
		}
	}
	return none
}

// keptWalk names commits by their hash. What is not saved has none, so there the walk starts
// again at the folder.
type keptWalk struct {
	At       string   `json:"at,omitempty"`
	Pins     []string `json:"pins,omitempty"`
	Turned   bool     `json:"turned,omitempty"`
	All      bool     `json:"all,omitempty"`
	Commits  int      `json:"commits,omitempty"` // the row in the list of commits
	OnFiles  bool     `json:"onFiles,omitempty"`
	File     string   `json:"file,omitempty"`
	DiffOpen bool     `json:"diffOpen,omitempty"`
}

func (w *Walker) keep() keptWalk {
	k := keptWalk{At: w.graph.Commit(w.cursor).Hash, Turned: w.turned, All: w.all}
	for _, pin := range w.pins {
		k.Pins = append(k.Pins, w.graph.Commit(pin).Hash)
	}
	return k
}

func (w *Walker) resume(k keptWalk) {
	if k.All != w.all {
		w.All()
	}
	var pins []int
	for _, hash := range k.Pins {
		at := w.graph.Find(hash)
		if hash == "" || at == domain.NoCommit || !w.GoTo(at) {
			break // the range is not there any more
		}
		pins = append(pins, at)
	}
	if at := w.graph.Find(k.At); k.At != "" && at != domain.NoCommit {
		w.GoTo(at)
	}
	if w.note = ""; len(pins) == len(k.Pins) {
		w.pins, w.turned = pins, k.Turned
		w.follow()
	}
}
