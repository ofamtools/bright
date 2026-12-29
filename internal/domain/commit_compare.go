package domain

import (
	"cmp"
	"errors"
	"slices"
	"strings"
)

// Settings of the Compare and flat Branches pages.
const (
	BranchesPageSetting        = "ui.branches_page"
	FlatBranchesPageSetting    = "ui.flat_branches_page"
	BranchesLinesSetting       = "branches.lines"
	BranchesDirectionSetting   = "branches.direction"
	BranchesComparisonsSetting = "branches.comparisons"
)

// Which way the commits of a branch go on the screen.
const (
	OldestLeft = "oldest left"
	NewestLeft = "newest left"
)

// DefaultBranchLines is how many branches are shown before the rest is folded.
const DefaultBranchLines = 8

// Points that a branch can be compared with. Any other word is a branch, a tag or a commit.
const (
	PointFork   = "fork point" // where it left the default branch
	PointMain   = "main"       // the default branch here, whatever it is called
	PointOrigin = "origin/main"
	PointRemote = "remote" // the branch itself, as its remote has it
)

const hasMore = " has more"

// Comparison is a point, and which side of it is asked for.
type Comparison struct {
	Point string `json:"point"`
	Other bool   `json:"other,omitempty"` // what the point has and the branch lacks
}

// DefaultComparisons are the five. The fork point has one way only: a branch lacks nothing of it.
const DefaultComparisons = "fork point, main, main has more, origin/main, origin/main has more"

// ParseComparisons reads such a list. A row that nobody can use is left out.
func ParseComparisons(list string) []Comparison {
	var out []Comparison
	for row := range strings.SplitSeq(cmp.Or(strings.TrimSpace(list), DefaultComparisons), ",") {
		point, other := strings.CutSuffix(strings.Join(strings.Fields(row), " "), hasMore)
		c := Comparison{Point: point, Other: other}
		if point != "" && !(point == PointFork && other) && !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	return out
}

// Name is the comparison as the setting has it.
func (c Comparison) Name() string {
	if c.Other {
		return c.Point + hasMore
	}
	return c.Point
}

// CommitRange is what To has and From lacks. The commit From is not in it, as in git.
type CommitRange struct {
	From, To int
	Base     int   // where they parted: files are compared from here
	Commits  []int // the newest first
	Other    int   // how many commits From has and To lacks
}

// Range works out what lies between two commits.
func (g *CommitGraph) Range(from, to int) CommitRange {
	return CommitRange{From: from, To: to, Base: g.Parted(from, to), Commits: g.Between(from, to), Other: len(g.Between(to, from))}
}

// ForkPoint is the last commit that a branch and the default branch have in common.
func (g *CommitGraph) ForkPoint(tip int) int { return g.Parted(g.MainAt(), tip) }

// PointAt is the commit of a point, for the branch with this name and this last commit.
func (g *CommitGraph) PointAt(point, branch string, tip int) int {
	switch point {
	case PointFork:
		return g.ForkPoint(tip)
	case PointMain:
		return g.Tip(g.Main())
	case PointOrigin:
		return g.Tip("origin/" + g.Main())
	case PointRemote:
		b, _ := g.Branch(branch)
		return g.Tip(cmp.Or(b.Upstream, "origin/"+branch))
	}
	if at, err := g.Resolve(point, ""); err == nil {
		return at
	}
	return NoCommit
}

// Point is PointAt for a word that somebody typed: HEAD is that of folder, and it says what is wrong.
func (g *CommitGraph) Point(word, branch string, tip int, folder string) (int, error) {
	if at := g.PointAt(word, branch, tip); word != "HEAD" && at >= 0 {
		return at, nil
	}
	if word == PointRemote {
		return NoCommit, errors.New(cmp.Or(branch, "this commit") + " has no branch on a remote")
	}
	return g.Resolve(word, folder)
}

// Compare is the range of a comparison. ok is false when the repo does not have the point.
func (g *CommitGraph) Compare(c Comparison, branch string, tip int) (r CommitRange, ok bool) {
	at := g.PointAt(c.Point, branch, tip)
	switch {
	case at < 0 || tip < 0:
		return CommitRange{}, false
	case c.Other:
		return g.Range(tip, at), true
	}
	return g.Range(at, tip), true
}

// List is a range as a list of commits. limit 0 means all.
func (g *CommitGraph) List(r CommitRange, limit int) CommitList {
	places, leftOut := r.Commits, slices.Clone(g.data.LeftOut)
	if limit > 0 && len(places) > limit {
		places = places[:limit]
		leftOut = append(leftOut, "only the newest commits are listed")
	}
	commits := make([]Commit, len(places))
	for i, at := range places {
		commits[i] = g.Commit(at)
	}
	return NewCommitList(g.SourceOf(r), commits, len(r.Commits), leftOut)
}

// SourceOf names a range, as changed_file.list takes it: compare:<from>..<to>. Files are compared
// from where the two parted.
func (g *CommitGraph) SourceOf(r CommitRange) string {
	return "compare:" + g.pointName(r.From) + ".." + g.pointName(r.To)
}

func (g *CommitGraph) pointName(at int) string {
	if at < 0 {
		return ""
	}
	if f, ok := g.Unsaved(at); ok {
		return f.Path
	}
	return g.Commit(at).Hash
}
