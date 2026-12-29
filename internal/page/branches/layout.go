package branches

import (
	"cmp"
	"slices"
	"strconv"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

const (
	longRun  = 16 // more plain commits than this in a row are folded
	openEnds = 5  // so many stay open at each end of such a run
	wideGap  = 8  // columns between two dots, when all fits
	leastGap = 3
	tailRoom = 16 // for a word after the last dot
)

// Stop is one place where the cursor can be: a dot, or a fold of many.
type Stop struct {
	Line        int
	First, Last int // of the line's dots
	X, W        int // columns, before scrolling
	Node        int // what it stands for in the graph; for a fold the newest in it
	Beside      bool
}

// Fold reports whether it stands for more than one commit.
func (s Stop) Fold() bool { return s.Last > s.First }

// DateMark is a date above the dots.
type DateMark struct {
	X    int
	Text string
}

// Names tells the layout about the words on the screen. It does not know the cursor.
type Names struct {
	Above    func(node int) string // the name above or beside a dot
	Centred  bool                  // above, not beside
	Standing func(node int) bool   // a dot that is never folded away
}

// Layout is where everything stands. A move of the cursor never changes it: that is why the picture
// stands still.
type Layout struct {
	stops  []Stop
	at     map[int]int // the stop of a commit
	byLine [][]int     // the stops of a line, in the order of time
	dates  []DateMark
	width  int
	gap    int
}

// layoutMaker places the dots from the oldest to the newest.
type layoutMaker struct {
	graph *domain.CommitGraph
	lines []Line
	names Names
}

// MakeLayout places everything. gap 0 takes the widest one with which all fits in room. If nothing
// fits, the page scrolls, and long runs are folded unless one of their commits is in opened.
func MakeLayout(graph *domain.CommitGraph, lines []Line, room, gap int, names Names, opened map[int]bool) *Layout {
	return MakeLayoutOpt(graph, lines, room, gap, names, opened, false)
}

// MakeLayoutOpt is MakeLayout with an option to disable automatic run folding (noFold), letting
// all dots flow cleanly off the left/right edges while scrolling with ui.scrolloff.
func MakeLayoutOpt(graph *domain.CommitGraph, lines []Line, room, gap int, names Names, opened map[int]bool, noFold bool) *Layout {
	m := &layoutMaker{graph: graph, lines: lines, names: names}
	if gap == 0 {
		for gap = wideGap; gap >= leastGap; gap-- {
			if l := m.make(gap, false, nil); l.Width() <= room {
				return l
			}
		}
		gap = leastGap
	}
	return m.make(gap, !noFold && gap == leastGap, opened)
}

// Runs are the parts of a line that can be folded: the first and the last dot of each.
func Runs(line Line, standing func(node int) bool) [][2]int {
	var out [][2]int
	for i := 0; i < len(line.Dots); i++ {
		j := i
		for j < len(line.Dots) && j > 0 && j < len(line.Dots)-1 && !standing(line.Dots[j]) {
			j++
		}
		if j-i > longRun {
			out = append(out, [2]int{i + openEnds, j - 1 - openEnds})
		}
		i = j
	}
	return out
}

func (m *layoutMaker) stops(fold bool, opened map[int]bool) []Stop {
	var out []Stop
	for li, line := range m.lines {
		var runs [][2]int
		if fold {
			runs = slices.DeleteFunc(Runs(line, m.names.Standing), func(r [2]int) bool {
				return slices.ContainsFunc(line.Dots[r[0]:r[1]+1], func(n int) bool { return opened[n] })
			})
		}
		for i := 0; i < len(line.Dots); i++ {
			if len(runs) > 0 && runs[0][0] == i {
				last := runs[0][1]
				out = append(out, Stop{Line: li, First: i, Last: last, W: len(strconv.Itoa(last-i+1)) + 2, Node: line.Dots[last]})
				i, runs = last, runs[1:]
				continue
			}
			out = append(out, Stop{Line: li, First: i, Last: i, W: 1, Node: line.Dots[i]})
			if n, ok := line.Beside[line.Dots[i]]; ok {
				out = append(out, Stop{Line: li, First: i, Last: i, W: 1, Node: n, Beside: true})
			}
		}
	}
	// A fold stands where its first commit stood. So opening it moves only what is newer.
	slices.SortStableFunc(out, func(a, b Stop) int {
		return cmp.Compare(m.lines[a.Line].Dots[a.First], m.lines[b.Line].Dots[b.First])
	})
	return out
}

func (m *layoutMaker) make(gap int, fold bool, opened map[int]bool) *Layout {
	stops := m.stops(fold, opened)
	at := map[int]int{}
	byLine := make([][]int, len(m.lines))
	dotFrom := make([]int, len(m.lines))  // where the next dot of a line may stand
	wordFrom := make([]int, len(m.lines)) // where its next name may begin
	merged := map[int][]int{}
	for i, l := range m.lines {
		if l.Merge >= 0 {
			merged[l.Merge] = append(merged[l.Merge], i)
		}
	}
	marks := dateMarks{}
	now, width := 0, 0
	for i := range stops {
		s := &stops[i]
		line := m.lines[s.Line]
		x := max(now, dotFrom[s.Line])
		if from, ok := at[line.Left]; ok && s.First == 0 {
			x = max(x, stops[from].X+max(leastGap, gap))
		}
		for _, from := range merged[line.Dots[s.Last]] {
			x = max(x, dotFrom[from])
		}
		word := 0
		if !s.Fold() && !s.Beside {
			word = len([]rune(m.names.Above(s.Node)))
		}
		after := 0
		switch {
		case word > 0 && m.names.Centred:
			x = max(x, wordFrom[s.Line]+word/2)
			wordFrom[s.Line] = x + word - word/2 + 2
			after = word - word/2
		case word > 0:
			after = word + 3
		}
		s.X, now = x, x
		dotFrom[s.Line] = x + s.W - 1 + gap
		if after > 0 && !m.names.Centred {
			dotFrom[s.Line] = max(dotFrom[s.Line], x+after+1)
		}
		width = max(width, x+max(s.W, after)+1)
		byLine[s.Line] = append(byLine[s.Line], i)
		if s.Beside {
			at[s.Node] = i
			continue
		}
		for _, n := range line.Dots[s.First : s.Last+1] {
			at[n] = i
		}
		if _, unsaved := m.graph.Unsaved(line.Dots[s.First]); !unsaved {
			marks.add(x, m.graph.Commit(line.Dots[s.First]).At)
		}
	}
	return &Layout{stops: stops, at: at, byLine: byLine, dates: marks.list(), width: width + tailRoom, gap: gap}
}

// dateMarks are the dates above the dots: each new day, and the time where a day is long.
type dateMarks struct {
	out  []DateMark
	free int
	day  string
	last time.Time
}

func (d *dateMarks) list() []DateMark { return d.out }

func (d *dateMarks) add(x int, at time.Time) {
	if at.Before(d.last) || x < d.free {
		return
	}
	text := at.Format("2 Jan")
	if text != d.day {
		d.day = text
	} else {
		if x < d.free+14 {
			return
		}
		text = at.Format("15:04")
	}
	d.last, d.free = at, x+len(text)+2
	d.out = append(d.out, DateMark{X: x, Text: text})
}

// Mirrored is the same picture with the newest at the left. This is the one place that turns it:
// all that draws or moves goes by the columns that stand here.
func (l *Layout) Mirrored() *Layout {
	stops, dates := slices.Clone(l.stops), slices.Clone(l.dates)
	for i := range stops {
		stops[i].X = l.width - stops[i].X - stops[i].W
	}
	for i := range dates {
		dates[i].X = l.width - dates[i].X - len(dates[i].Text)
	}
	return &Layout{stops: stops, at: l.at, byLine: l.byLine, dates: dates, width: l.width, gap: l.gap}
}

// Width is how many columns the whole picture has.
func (l *Layout) Width() int { return l.width }

// Gap is the least distance between two dots of a line.
func (l *Layout) Gap() int { return l.gap }

// Dates are the dates above the dots.
func (l *Layout) Dates() []DateMark { return l.dates }

// Of is the dot or the fold in which a commit is.
func (l *Layout) Of(node int) (Stop, bool) {
	i, ok := l.at[node]
	if !ok {
		return Stop{}, false
	}
	return l.stops[i], true
}

// Line are the stops of a line, the oldest first.
func (l *Layout) Line(line int) []Stop {
	out := make([]Stop, len(l.byLine[line]))
	for i, s := range l.byLine[line] {
		out[i] = l.stops[s]
	}
	return out
}

// Closest is the stop of a line that is nearest to a column.
func (l *Layout) Closest(line, x int) Stop {
	return slices.MinFunc(l.Line(line), func(a, b Stop) int { return cmp.Compare(apart(a.X, x), apart(b.X, x)) })
}

func apart(a, b int) int { return max(a-b, b-a) }

// Scrolled is the first column in sight after a move to a stop using the default 3-dot scrolloff.
func (l *Layout) Scrolled(from, room int, to Stop) int {
	return l.ScrolledWith(from, room, 3, to)
}

// ScrolledWith keeps scrolloff dots (scrolloff * gap columns) ahead of the cursor on both edges
// so horizontal timelines follow the exact same ui.scrolloff margin as lists and dot steppers.
func (l *Layout) ScrolledWith(from, room, scrolloff int, to Stop) int {
	gap := max(leastGap, l.gap)
	margin := min(max(0, scrolloff)*gap, max(0, (room-to.W)/2))
	switch x := to.X - from; {
	case x < margin:
		from = to.X - margin
	case x+to.W > room-margin:
		from = to.X + to.W - (room - margin)
	}
	return max(0, min(from, l.width-room))
}

// ScrolledRows is the same for the rows. One more line than that of the cursor stays in sight.
func ScrolledRows(from, height, lines, rows, line int) int {
	row := line*rows + rows - 1
	from = min(max(from, row+rows+1-height), row-rows-rows+1)
	return max(0, min(from, lines*rows+rows-1-height))
}
