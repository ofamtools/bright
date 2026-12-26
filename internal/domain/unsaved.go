package domain

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	// UnsavedPageSetting shows the tab Unsaved on Work, and its count in the list of pages.
	UnsavedPageSetting = "ui.unsaved_page"
	// UnsavedOnRecordsSetting shows unsaved files on worktree, repo, lane and pane pages.
	UnsavedOnRecordsSetting = "ui.unsaved_on_records"
)

// How sure it is who changed a file.
const (
	WhoLikely  = "likely"  // one agent was at work there at that time
	WhoSeveral = "several" // more than one was
	WhoUnknown = "unknown"
)

// ChangedBy says who changed a file, as far as the times tell it, and why.
type ChangedBy struct {
	Sureness string     `json:"sureness"`
	Panes    []WorkPane `json:"panes,omitempty"`
	Why      string     `json:"why"`
}

// Text names all who can have done it. A guess is never written like a fact.
func (b ChangedBy) Text() string {
	names := paneNames(b.Panes)
	switch {
	case b.Sureness == WhoLikely && len(names) > 0:
		return "likely " + names[0]
	case b.Sureness == WhoSeveral && len(names) > 0:
		return strings.Join(names, " or ")
	}
	return "not known"
}

// Is reports whether a pane is one of those who can have done it.
func (b ChangedBy) Is(paneID string) bool {
	return slices.ContainsFunc(b.Panes, func(p WorkPane) bool { return p.ID == paneID })
}

func paneNames(panes []WorkPane) []string {
	out := make([]string, len(panes))
	for i, p := range panes {
		out[i] = p.Name
	}
	return out
}

// SavedCommit is a commit as a list shows it.
type SavedCommit struct {
	Hash    string    `json:"hash"`
	Subject string    `json:"subject"`
	At      time.Time `json:"at"`
}

// SetAside is a bundle of changes that git keeps out of sight (git: stash).
type SetAside struct {
	Title string    `json:"title"`
	Files int       `json:"files"`
	ByGit bool      `json:"byGit,omitempty"` // a pull or a rebase made it, not a person
	At    time.Time `json:"at"`
}

// UnsavedTree is one worktree with all in it that is not saved, or is only on this Mac.
type UnsavedTree struct {
	WorktreeID string        `json:"worktreeId"`
	RepoID     string        `json:"repoId"`
	Repo       string        `json:"repo"`
	Branch     string        `json:"branch"`
	Path       string        `json:"path"`
	Main       bool          `json:"mainCheckout,omitempty"`
	Temporary  bool          `json:"temporaryFolder,omitempty"` // macOS may empty it
	Problem    string        `json:"problem,omitempty"`         // why git could not be read
	TaskID     string        `json:"taskId,omitempty"`
	Lanes      []WorkLane    `json:"lanes,omitempty"`
	Panes      []WorkPane    `json:"panes,omitempty"`  // open ones
	AtWork     []WorkPane    `json:"atWork,omitempty"` // those of them with a turn running
	WorkSince  time.Time     `json:"workSince,omitzero"`
	LastWork   time.Time     `json:"lastWork,omitzero"`         // the end of the last turn there
	List       FileList      `json:"list"`                      // the oldest change first
	Commits    []SavedCommit `json:"commitsOnlyHere,omitempty"` // the newest first
	CommitsN   int           `json:"commitsOnlyHereCount"`
	NoRemote   bool          `json:"noRemote,omitempty"` // the repo has no other place at all
	Aside      []SetAside    `json:"setAside,omitempty"`
}

// WorkedOn reports whether an open pane uses the worktree.
func (t UnsavedTree) WorkedOn() bool { return len(t.Panes) > 0 }

// OnlyThisMac reports whether the worktree has something saved that is nowhere else.
func (t UnsavedTree) OnlyThisMac() bool { return t.CommitsN > 0 || len(t.Aside) > 0 }

func (t UnsavedTree) oldest() time.Time {
	var at time.Time
	for _, f := range t.List.Files {
		if !f.ChangedAt.IsZero() && (at.IsZero() || f.ChangedAt.Before(at)) {
			at = f.ChangedAt
		}
	}
	return at
}

// AgentText says who is in the worktree, in a few words.
func (t UnsavedTree) AgentText(now time.Time) string {
	switch {
	case len(t.AtWork) > 0:
		return joinAnd(paneNames(t.AtWork)) + ", at work for " + strings.Replace(ShortAge(now.Sub(t.WorkSince)), "now", "less than 1m", 1)
	case t.WorkedOn() && t.LastWork.IsZero():
		return joinAnd(paneNames(t.Panes)) + ", not at work now"
	case t.WorkedOn():
		return joinAnd(paneNames(t.Panes)) + ", last at work " + Ago(t.LastWork, now)
	case !t.LastWork.IsZero():
		return "last agent at work " + Ago(t.LastWork, now)
	}
	return "no agent that Bright knows of"
}

// Ago is how long ago a time was, as part of a sentence.
func Ago(at, now time.Time) string {
	if age := ShortAge(now.Sub(at)); age != "now" {
		return age + " ago"
	}
	return "just now"
}

func joinAnd(names []string) string {
	if len(names) > 3 {
		return fmt.Sprintf("%s and %d more", strings.Join(names[:2], ", "), len(names)-2)
	}
	return strings.Join(names, " and ")
}

// UnsavedBoard is all of that for the worktrees that Bright knows, at one moment. Worktrees where
// all is saved are only counted.
type UnsavedBoard struct {
	Trees  []UnsavedTree `json:"worktrees"`
	Looked int           `json:"worktreesRead"`
	ReadAt time.Time     `json:"readAt"`
	Took   time.Duration `json:"-"`
}

// NewUnsavedBoard puts the worktrees in their order (nobody is working on it, then being worked
// on, each with the oldest change first) and marks files that are unsaved in two worktrees.
func NewUnsavedBoard(trees []UnsavedTree, now time.Time) UnsavedBoard {
	b := UnsavedBoard{Looked: len(trees), ReadAt: now}
	for _, t := range trees {
		if t.List.Count > 0 || t.OnlyThisMac() || t.Problem != "" {
			t.List.OldestFirst()
			b.Trees = append(b.Trees, t)
		}
	}
	slices.SortStableFunc(b.Trees, func(x, y UnsavedTree) int {
		if x.WorkedOn() != y.WorkedOn() {
			if y.WorkedOn() {
				return -1
			}
			return 1
		}
		return cmp.Or(oldFirst(x.oldest(), y.oldest()), strings.Compare(x.Path, y.Path))
	})
	b.markSame()
	return b
}

// oldFirst orders two times. One that is not known comes last.
func oldFirst(x, y time.Time) int {
	switch {
	case x.IsZero() == y.IsZero():
		return x.Compare(y)
	case x.IsZero():
		return 1
	}
	return -1
}

func (b UnsavedBoard) markSame() {
	type place struct{ tree, file int }
	at := map[string][]place{}
	for i, t := range b.Trees {
		for j, f := range t.List.Files {
			key := t.RepoID + "\x00" + f.Path
			at[key] = append(at[key], place{i, j})
		}
	}
	for _, places := range at {
		for _, mine := range places {
			for _, other := range places {
				if mine != other {
					t := b.Trees[other.tree]
					f := &b.Trees[mine.tree].List.Files[mine.file]
					f.Also = append(f.Also, SamePath{WorktreeID: t.WorktreeID, Branch: t.Branch, By: t.List.Files[other.file].By})
				}
			}
		}
	}
}

// Tree finds a worktree. It is missing when all in it is saved.
func (b UnsavedBoard) Tree(id string) (UnsavedTree, bool) {
	i := slices.IndexFunc(b.Trees, func(t UnsavedTree) bool { return t.WorktreeID == id })
	if i < 0 {
		return UnsavedTree{}, false
	}
	return b.Trees[i], true
}

// UnsavedCounts are the numbers over a whole board.
type UnsavedCounts struct {
	Nobody  int `json:"filesNobodyIsWorkingOn"`
	Worked  int `json:"filesBeingWorkedOn"`
	Commits int `json:"commitsOnlyOnThisMac"`
	Aside   int `json:"setAside"`
	Unread  int `json:"worktreesNotRead"`
}

// Counts adds the board up. A commit that two worktrees have counts once.
func (b UnsavedBoard) Counts() UnsavedCounts {
	var n UnsavedCounts
	seen := map[string]bool{}
	for _, t := range b.Trees {
		if t.WorkedOn() {
			n.Worked += t.List.Count
		} else {
			n.Nobody += t.List.Count
		}
		n.Aside += len(t.Aside)
		if t.Problem != "" {
			n.Unread++
		}
		n.Commits += t.CommitsN - len(t.Commits)
		for _, c := range t.Commits {
			if !seen[c.Hash] {
				seen[c.Hash] = true
				n.Commits++
			}
		}
	}
	return n
}

// Text is the board in one line.
func (n UnsavedCounts) Text() string {
	return strings.Join(slices.DeleteFunc([]string{n.NobodyText(), n.RestText()}, func(s string) bool { return s == "" }), " · ")
}

// NobodyText is the part that can be lost while nobody looks.
func (n UnsavedCounts) NobodyText() string {
	switch n.Nobody {
	case 0:
		return ""
	case 1:
		return "1 file that nobody is working on"
	}
	return fmt.Sprintf("%d files that nobody is working on", n.Nobody)
}

// RestText is all the others.
func (n UnsavedCounts) RestText() string {
	var out []string
	add := func(n int, one, many string) {
		if n == 1 {
			out = append(out, "1 "+one)
		} else if n > 1 {
			out = append(out, fmt.Sprintf("%d %s", n, many))
		}
	}
	add(n.Worked, "being worked on", "being worked on")
	add(n.Commits, "commit only on this Mac", "commits only on this Mac")
	add(n.Aside, "bundle set aside", "bundles set aside")
	add(n.Unread, "worktree could not be read", "worktrees could not be read")
	if len(out) == 0 && n.Nobody == 0 {
		return "Everything is saved"
	}
	return strings.Join(out, " · ")
}

// Of is the part of a board that belongs to a record: a worktree, a repo, a lane, a task or a
// pane. ok is false for a record that has no worktrees.
func (b UnsavedBoard) Of(ref Ref) (out []UnsavedTree, ok bool) {
	for _, t := range b.Trees {
		mine := false
		switch ref.Kind {
		case "worktree":
			mine = t.WorktreeID == ref.ID
		case "repo":
			mine = t.RepoID == ref.ID
		case "lane":
			mine = slices.ContainsFunc(t.Lanes, func(l WorkLane) bool { return l.ID == ref.ID })
		case "task":
			mine = t.TaskID == ref.ID
		case "pane":
			t, mine = t.ofPane(ref.ID)
		default:
			return nil, false
		}
		if mine {
			out = append(out, t)
		}
	}
	return out, true
}

// ofPane leaves the files that a pane can have changed. Where it works now that is also a file of
// which nobody knows who changed it.
func (t UnsavedTree) ofPane(id string) (UnsavedTree, bool) {
	here := slices.ContainsFunc(t.Panes, func(p WorkPane) bool { return p.ID == id })
	t.List = t.List.Only(func(f ChangedFile) bool { return f.By.Is(id) || here && f.By.Sureness == WhoUnknown })
	return t, t.List.Count > 0 || here && t.OnlyThisMac()
}
