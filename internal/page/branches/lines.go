// Package branches shows the commits of a repo as lines of dots, one line for each branch, and
// holds a range of commits between two pins. What is here so far is worked out without drawing:
// which commit is on which line, where each dot stands, and where a key goes.
package branches

import (
	"cmp"
	"slices"

	"ofam.dev/mabuchii/internal/domain"
)

const none = domain.NoCommit

// Line is a branch as a row of dots, the oldest first.
type Line struct {
	Name   string
	Branch domain.GraphBranch
	Dots   []int // places in the graph
	Parent int   // the line it left, or none
	Left   int   // the commit where it left, or none
	Into   int   // the line it was merged into, or none
	Merge  int   // the commit that merged it, or none
	// Beside is work that is not saved, by the commit that it stands beside. Only the main line has
	// it. Another branch has its unsaved work as its last dot.
	Beside map[int]int
}

// Lines are the branches that are shown, main first.
type Lines struct {
	Shown  []Line
	Older  int // branches with work of their own that are folded
	Folded int // branches that are in main, or only on a remote
}

// lineMaker gives each commit to one line.
type lineMaker struct {
	graph *domain.CommitGraph
	lines []Line
	owner map[int]int
}

// MakeLines gives the main line its commits first, then the branches with work that main lacks,
// the newest first. keep is how many lines are shown; 0 shows all. The branch head is always shown.
func MakeLines(graph *domain.CommitGraph, keep int, head string) Lines {
	m := &lineMaker{graph: graph, owner: map[int]int{}}
	m.addMain()
	open, closed := m.sorted()
	out := Lines{}
	for i, b := range baseFirst(graph, open) {
		if keep > 0 && i >= keep && b.Name != head {
			out.Older++
			continue
		}
		m.add(b.Name, b, m.end(b))
	}
	for _, b := range closed {
		// While there is room, the newest that came back to main are shown too.
		if keep > 0 && (m.count() >= keep || b.Remote) || !m.add(b.Name, b, m.end(b)) {
			out.Folded++
		}
	}
	m.findMerges()
	out.Shown = m.ordered()
	return out
}

func (m *lineMaker) count() int { return len(m.lines) }

// addMain makes the first line: main as it is on origin. Local main stands on it too, and so does
// its unsaved work.
func (m *lineMaker) addMain() {
	main := m.graph.Main()
	b, _ := m.graph.Branch(main)
	name := "origin/" + main
	if _, ok := m.graph.Branch(name); !ok {
		name = main
	}
	m.add(name, b, m.graph.MainAt())
	at, n := m.graph.Tip(main), m.graph.UnsavedOf(main)
	if _, onLine := m.owner[at]; onLine && n >= 0 {
		m.lines[0].Beside = map[int]int{at: n}
	}
}

// sorted are the branches with work that main lacks, and those that are in main or only on a remote.
func (m *lineMaker) sorted() (open, closed []domain.GraphBranch) {
	for _, b := range m.graph.Branches() {
		at := m.graph.Find(b.Hash)
		_, onMain := m.owner[at]
		if at < 0 || b.Remote && at == m.graph.MainAt() || b.Name == m.graph.Main() && onMain {
			continue
		}
		_, here := m.graph.Branch(localName(b.Name))
		switch {
		case b.Remote && here:
		case b.Remote || m.graph.Has(m.graph.MainAt(), m.end(b)):
			closed = append(closed, b)
		default:
			open = append(open, b)
		}
	}
	return open, closed
}

// localName is the name of a remote's branch without the remote.
func localName(remote string) string {
	for i, r := range remote {
		if r == '/' {
			return remote[i+1:]
		}
	}
	return remote
}

// baseFirst puts a branch that another one stands on before that one, so it keeps its own commits.
func baseFirst(graph *domain.CommitGraph, branches []domain.GraphBranch) []domain.GraphBranch {
	var out []domain.GraphBranch
	done := map[string]bool{}
	var put func(b domain.GraphBranch)
	put = func(b domain.GraphBranch) {
		if done[b.Name] {
			return
		}
		done[b.Name] = true
		tip := graph.Find(b.Hash)
		for _, base := range branches {
			if at := graph.Find(base.Hash); at != tip && graph.Has(tip, at) {
				put(base)
			}
		}
		out = append(out, b)
	}
	for _, b := range branches {
		put(b)
	}
	return out
}

// end is the last dot of a branch: its unsaved work, or its last commit.
func (m *lineMaker) end(b domain.GraphBranch) int {
	if n := m.graph.UnsavedOf(b.Name); n >= 0 && !b.Remote {
		return n
	}
	return m.graph.Find(b.Hash)
}

// add follows the first parents back to a commit that is on a line already.
func (m *lineMaker) add(name string, b domain.GraphBranch, tip int) bool {
	var dots []int
	at := tip
	for at >= 0 {
		if _, taken := m.owner[at]; taken {
			break
		}
		dots = append(dots, at)
		m.owner[at] = len(m.lines)
		if p := m.graph.Parents(at); len(p) > 0 {
			at = p[0]
		} else {
			at = none
		}
	}
	if len(dots) == 0 {
		return false
	}
	slices.Reverse(dots)
	l := Line{Name: name, Branch: b, Dots: dots, Parent: none, Left: at, Into: none, Merge: none}
	if at >= 0 {
		l.Parent = m.owner[at]
	}
	m.lines = append(m.lines, l)
	return true
}

// findMerges finds where a line came back into another one.
func (m *lineMaker) findMerges() {
	ends := map[int]int{}
	for i, l := range m.lines {
		if i > 0 {
			ends[l.Dots[len(l.Dots)-1]] = i
		}
	}
	for at := range m.graph.Len() {
		parents := m.graph.Parents(at)
		to, shown := m.owner[at]
		if len(parents) < 2 || !shown {
			continue
		}
		for _, p := range parents[1:] {
			if i, ok := ends[p]; ok && to != i && m.lines[i].Merge < 0 {
				m.lines[i].Into, m.lines[i].Merge = to, at
			}
		}
	}
}

// ordered puts a line below the one it left, the one that left last first. Then the start of a line
// crosses no other line.
func (m *lineMaker) ordered() []Line {
	children := map[int][]int{}
	for i, l := range m.lines {
		children[l.Parent] = append(children[l.Parent], i)
	}
	var out []Line
	moved := map[int]int{none: none}
	var walk func(parent int)
	walk = func(parent int) {
		slices.SortStableFunc(children[parent], func(a, b int) int {
			if parent < 0 {
				return cmp.Compare(a, b)
			}
			return cmp.Compare(m.lines[b].Left, m.lines[a].Left)
		})
		for _, i := range children[parent] {
			moved[i] = len(out)
			out = append(out, m.lines[i])
			walk(i)
		}
	}
	walk(none)
	for i := range out {
		out[i].Parent, out[i].Into = moved[out[i].Parent], moved[out[i].Into]
	}
	return out
}
