package domain

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
)

// NoCommit stands for a commit that is not there, such as the parent of the first one.
const NoCommit = -1

// maxHistories bounds how many histories a graph remembers.
const maxHistories = 512

// GraphCommit is a commit with the hashes of its parents.
type GraphCommit struct {
	Commit  Commit
	Parents []string
}

// GraphBranch is a branch, or a branch of a remote such as origin/main.
type GraphBranch struct {
	Name, Upstream string
	Hash           string
	At             time.Time
	Remote         bool
}

// GraphFolder is a worktree of the repo.
type GraphFolder struct {
	Path, Branch, Head string
	Unsaved            bool // it has work that is in no commit
}

// GraphData is what git says about a repo.
type GraphData struct {
	Commits  []GraphCommit // the oldest first: parents come before their children
	Branches []GraphBranch // the newest first
	Tags     map[string]string
	Folders  []GraphFolder // the main checkout first
	Main     string        // the default branch
	LeftOut  []string      // what was not read, in words
}

// CommitGraph answers questions about the commits of a repo without asking git. A commit is known
// by its place: a parent always has a lower one than its children. After the commits come the
// dots for work that is not saved, one for each worktree that has some.
//
// It never changes, so a page can go on with one while a newer one is read.
type CommitGraph struct {
	data      GraphData
	parents   [][]int
	unsaved   []GraphFolder // of the places after the commits
	place     map[string]int
	names     map[int][]string
	sent      commitSet
	mu        sync.Mutex
	histories map[int]commitSet
}

type commitSet []uint64

func (s commitSet) has(i int) bool { return i >= 0 && s[i/64]&(1<<(i%64)) != 0 }
func (s commitSet) add(i int)      { s[i/64] |= 1 << (i % 64) }

// NewCommitGraph makes the graph from what git said.
func NewCommitGraph(data GraphData) (*CommitGraph, error) {
	if len(data.Commits) == 0 {
		return nil, errors.New("this repo has no commit yet")
	}
	g := &CommitGraph{data: data, place: make(map[string]int, len(data.Commits)), names: map[int][]string{}, histories: map[int]commitSet{}}
	for i, c := range data.Commits {
		var parents []int
		for _, hash := range c.Parents {
			if p, ok := g.place[hash]; ok {
				parents = append(parents, p)
			}
		}
		g.parents = append(g.parents, parents)
		g.place[c.Commit.Hash] = i
	}
	for _, f := range data.Folders {
		if at := g.Find(f.Head); f.Unsaved && at >= 0 {
			g.parents = append(g.parents, []int{at})
			g.unsaved = append(g.unsaved, f)
		}
	}
	for _, b := range data.Branches {
		if at := g.Find(b.Hash); at >= 0 {
			g.names[at] = append(g.names[at], b.Name)
		}
	}
	tags := make([]string, 0, len(data.Tags))
	for tag := range data.Tags {
		tags = append(tags, tag)
	}
	slices.Sort(tags)
	for _, tag := range tags {
		if at := g.Find(data.Tags[tag]); at >= 0 {
			g.names[at] = append(g.names[at], tag)
		}
	}
	g.sent = g.empty()
	for _, b := range data.Branches {
		if at := g.Find(b.Hash); b.Remote && at >= 0 {
			for i, bits := range g.history(at) {
				g.sent[i] |= bits
			}
		}
	}
	if g.MainAt() < 0 {
		return nil, errors.New("this repo has no main branch")
	}
	return g, nil
}

func (g *CommitGraph) empty() commitSet { return make(commitSet, len(g.parents)/64+1) }

// Len is the number of places: the commits, and the work that is not saved.
func (g *CommitGraph) Len() int { return len(g.parents) }

// LeftOut says what was not read, in words.
func (g *CommitGraph) LeftOut() []string { return g.data.LeftOut }

// Find is the place of a full hash, or NoCommit.
func (g *CommitGraph) Find(hash string) int {
	if at, ok := g.place[hash]; ok {
		return at
	}
	return NoCommit
}

// Parents are the places of the parents that were read.
func (g *CommitGraph) Parents(at int) []int { return g.parents[at] }

// Commit is what stands at a place.
func (g *CommitGraph) Commit(at int) Commit {
	if f, ok := g.Unsaved(at); ok {
		return Commit{Subject: "not saved in " + ShortCwd(f.Path), OnlyHere: true}
	}
	c := g.data.Commits[at].Commit
	c.Merge, c.OnlyHere, c.Names = len(g.data.Commits[at].Parents) > 1, !g.sent.has(at), g.names[at]
	return c
}

// Unsaved is the worktree whose unsaved work stands at a place.
func (g *CommitGraph) Unsaved(at int) (GraphFolder, bool) {
	if i := at - len(g.data.Commits); i >= 0 && i < len(g.unsaved) {
		return g.unsaved[i], true
	}
	return GraphFolder{}, false
}

// UnsavedOf is the place of the unsaved work of a branch, or NoCommit.
func (g *CommitGraph) UnsavedOf(branch string) int {
	i := slices.IndexFunc(g.unsaved, func(f GraphFolder) bool { return f.Branch == branch })
	if i < 0 || branch == "" {
		return NoCommit
	}
	return len(g.data.Commits) + i
}

// Branches are all branches, the newest first.
func (g *CommitGraph) Branches() []GraphBranch { return g.data.Branches }

// Branch finds a branch by its name.
func (g *CommitGraph) Branch(name string) (GraphBranch, bool) {
	i := slices.IndexFunc(g.data.Branches, func(b GraphBranch) bool { return b.Name == name })
	if i < 0 {
		return GraphBranch{}, false
	}
	return g.data.Branches[i], true
}

// Tip is the place of the last commit of a branch, or NoCommit.
func (g *CommitGraph) Tip(branch string) int {
	if b, ok := g.Branch(branch); ok {
		return g.Find(b.Hash)
	}
	return NoCommit
}

// Main is the name of the default branch.
func (g *CommitGraph) Main() string { return g.data.Main }

// MainAt is where the default branch is on origin, or here when there is no origin.
func (g *CommitGraph) MainAt() int {
	if at := g.Tip("origin/" + g.data.Main); at >= 0 {
		return at
	}
	return g.Tip(g.data.Main)
}

// Folder is the worktree that a folder is in. Without one it is the main checkout.
func (g *CommitGraph) Folder(path string) GraphFolder {
	best := GraphFolder{}
	for _, f := range g.data.Folders {
		if len(f.Path) > len(best.Path) && (path == f.Path || strings.HasPrefix(path, f.Path+"/")) {
			best = f
		}
	}
	if best.Path == "" && len(g.data.Folders) > 0 {
		best = g.data.Folders[0]
	}
	return best
}

// history is a commit and all before it.
func (g *CommitGraph) history(at int) commitSet {
	g.mu.Lock()
	defer g.mu.Unlock()
	if s, ok := g.histories[at]; ok {
		return s
	}
	s := g.empty()
	if at >= 0 {
		s.add(at)
	}
	for i := at; i >= 0; i-- {
		if s.has(i) {
			for _, p := range g.parents[i] {
				s.add(p)
			}
		}
	}
	if len(g.histories) >= maxHistories {
		clear(g.histories)
	}
	g.histories[at] = s
	return s
}

// Has reports whether a commit is in the history of another, or is that one.
func (g *CommitGraph) Has(tip, at int) bool { return g.history(tip).has(at) }

// Between is what one commit has and the other lacks, the newest first.
func (g *CommitGraph) Between(without, with int) []int {
	a, b := g.history(without), g.history(with)
	var out []int
	for i := with; i >= 0; i-- {
		if b.has(i) && !a.has(i) {
			out = append(out, i)
		}
	}
	return out
}

// Parted is the last commit that both have, or NoCommit.
func (g *CommitGraph) Parted(a, b int) int {
	ha, hb := g.history(a), g.history(b)
	for i := min(a, b); i >= 0; i-- {
		if ha.has(i) && hb.has(i) {
			return i
		}
	}
	return NoCommit
}

// AheadBehind counts what a commit has more than another, and what it lacks.
func (g *CommitGraph) AheadBehind(at, than int) (ahead, behind int) {
	return len(g.Between(than, at)), len(g.Between(at, than))
}

// Resolve finds a commit by what people type: HEAD, a branch, a tag, or the start of a hash. folder
// says whose HEAD it is.
func (g *CommitGraph) Resolve(name, folder string) (int, error) {
	name = strings.TrimSpace(name)
	at := NoCommit
	switch b, isBranch := g.Branch(name); {
	case name == "HEAD":
		at = g.Find(g.Folder(folder).Head)
	case isBranch:
		at = g.Find(b.Hash)
	case g.data.Tags[name] != "":
		at = g.Find(g.data.Tags[name])
	default:
		at = g.byStart(name)
	}
	switch {
	case at == ambiguous:
		return NoCommit, errors.New("more than one commit starts with " + name)
	case at < 0:
		return NoCommit, errors.New(strings.Join(append([]string{"there is no branch, tag or commit " + name}, g.data.LeftOut...), "; "))
	}
	return at, nil
}

const ambiguous = -2

func (g *CommitGraph) byStart(hash string) int {
	if at := g.Find(hash); at >= 0 {
		return at
	}
	found := NoCommit
	if len(hash) < 4 {
		return found
	}
	for i, c := range g.data.Commits {
		if strings.HasPrefix(c.Commit.Hash, strings.ToLower(hash)) {
			if found >= 0 {
				return ambiguous
			}
			found = i
		}
	}
	return found
}
