package domain

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	// DirtyPageSetting shows the tab Dirty on Work, and its count in the list of pages.
	DirtyPageSetting = "ui.dirty_page"
	// DirtyOnRecordsSetting shows dirty files on worktree, repo, lane and pane pages.
	DirtyOnRecordsSetting = "ui.dirty_on_records"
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
func (b ChangedBy) Text() string { return b.named(paneNames(b.Panes)) }

// Short is Text for a narrow column: a subagent goes without the name of its pane.
func (b ChangedBy) Short() string {
	names := make([]string, len(b.Panes))
	for i, p := range b.Panes {
		names[i] = cmp.Or(p.Helper, p.Name)
	}
	return b.named(names)
}

func (b ChangedBy) named(names []string) string {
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

// Pane is the pane to go to. Subagents of one pane are in that pane.
func (b ChangedBy) Pane() (WorkPane, bool) {
	if len(b.Panes) == 0 || slices.ContainsFunc(b.Panes, func(p WorkPane) bool { return p.ID != b.Panes[0].ID }) {
		return WorkPane{}, false
	}
	return b.Panes[0], true
}

func paneNames(panes []WorkPane) []string {
	out := make([]string, len(panes))
	for i, p := range panes {
		out[i] = p.Label()
	}
	return out
}

// SavedCommit is a commit as a list shows it.
type SavedCommit struct {
	Hash    string    `json:"hash"`
	Subject string    `json:"subject"`
	At      time.Time `json:"at"`
}

// Stash is one entry of git stash: changes that git keeps out of sight.
type Stash struct {
	Title string    `json:"title"`
	Files int       `json:"files"`
	ByGit bool      `json:"byGit,omitempty"` // a pull or a rebase made it, not a person
	At    time.Time `json:"at"`
}

// DirtyTree is one worktree with all in it that is dirty or not pushed.
type DirtyTree struct {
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
	AtWork     []WorkPane    `json:"atWork,omitempty"` // who works there now, also subagents
	WorkSince  time.Time     `json:"workSince,omitzero"`
	LastWork   time.Time     `json:"lastWork,omitzero"`          // the last time that an agent was at work there
	Somebody   time.Time     `json:"somebodyWroteAt,omitzero"`   // a change a moment ago, and it is not known whose
	List       FileList      `json:"list"`                       // the oldest change first
	Commits    []SavedCommit `json:"commitsNotPushed,omitempty"` // the newest first
	CommitsN   int           `json:"commitsNotPushedCount"`
	NoRemote   bool          `json:"noRemote,omitempty"` // the repo has no other place at all
	Stashes    []Stash       `json:"stashes,omitempty"`
}

// WorkedOn reports whether somebody works in the worktree: an open pane uses it, an agent is at
// work there, or files changed a moment ago.
func (t DirtyTree) WorkedOn() bool {
	return len(t.Panes) > 0 || t.Busy()
}

// Busy reports whether somebody works there right now. An open pane alone does not say that.
func (t DirtyTree) Busy() bool { return len(t.AtWork) > 0 || !t.Somebody.IsZero() }

// NotPushed reports whether the worktree has commits or stashes that are only on this Mac.
func (t DirtyTree) NotPushed() bool { return t.CommitsN > 0 || len(t.Stashes) > 0 }

func (t DirtyTree) oldest() time.Time {
	var at time.Time
	for _, f := range t.List.Files {
		if !f.ChangedAt.IsZero() && (at.IsZero() || f.ChangedAt.Before(at)) {
			at = f.ChangedAt
		}
	}
	return at
}

// AgentText says who is in the worktree, in a few words.
func (t DirtyTree) AgentText(now time.Time) string {
	switch {
	case len(t.AtWork) > 0:
		return joinAnd(paneNames(t.AtWork)) + ", at work for " + strings.Replace(ShortAge(now.Sub(t.WorkSince)), "now", "less than 1m", 1)
	case !t.Somebody.IsZero():
		return "somebody, not known who, " + Ago(t.Somebody, now)
	case t.WorkedOn() && t.LastWork.IsZero():
		return joinAnd(paneNames(t.Panes)) + ", not at work now"
	case t.WorkedOn():
		return joinAnd(paneNames(t.Panes)) + ", last at work " + Ago(t.LastWork, now)
	case !t.LastWork.IsZero():
		return "last agent at work " + Ago(t.LastWork, now)
	}
	return "no agent that Mabuchii knows of"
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
	if last := len(names) - 1; last > 0 {
		return strings.Join(names[:last], ", ") + " and " + names[last]
	}
	return strings.Join(names, "")
}

// DirtyBoard is all of that for the worktrees that Mabuchii knows, at one moment. Worktrees where
// nothing is dirty are only counted.
type DirtyBoard struct {
	Trees  []DirtyTree   `json:"worktrees"`
	Looked int           `json:"worktreesRead"`
	ReadAt time.Time     `json:"readAt"`
	Took   time.Duration `json:"-"`
}

// NewDirtyBoard puts the worktrees in their order (nobody is working on it, then being worked
// on, each with the oldest change first) and marks files that are dirty in two worktrees.
func NewDirtyBoard(trees []DirtyTree, now time.Time) DirtyBoard {
	b := DirtyBoard{Looked: len(trees), ReadAt: now}
	for _, t := range trees {
		if t.List.Count > 0 || t.NotPushed() || t.Problem != "" {
			t.List.OldestFirst()
			b.Trees = append(b.Trees, t)
		}
	}
	slices.SortStableFunc(b.Trees, func(x, y DirtyTree) int {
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

func (b DirtyBoard) markSame() {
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

// Tree finds a worktree. It is missing when nothing in it is dirty or waits for a push.
func (b DirtyBoard) Tree(id string) (DirtyTree, bool) {
	i := slices.IndexFunc(b.Trees, func(t DirtyTree) bool { return t.WorktreeID == id })
	if i < 0 {
		return DirtyTree{}, false
	}
	return b.Trees[i], true
}

// DirtyCounts are the numbers over a whole board.
type DirtyCounts struct {
	Nobody  int `json:"filesNobodyIsWorkingOn"`
	Worked  int `json:"filesBeingWorkedOn"`
	Commits int `json:"commitsNotPushed"`
	Stashes int `json:"stashes"`
	Unread  int `json:"worktreesNotRead"`
}

// Counts adds the board up. A commit that two worktrees have counts once.
func (b DirtyBoard) Counts() DirtyCounts {
	var n DirtyCounts
	seen := map[string]bool{}
	for _, t := range b.Trees {
		if t.WorkedOn() {
			n.Worked += t.List.Count
		} else {
			n.Nobody += t.List.Count
		}
		n.Stashes += len(t.Stashes)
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
func (n DirtyCounts) Text() string {
	return strings.Join(slices.DeleteFunc([]string{n.NobodyText(), n.RestText()}, func(s string) bool { return s == "" }), " · ")
}

// NobodyText is the part that can be lost while nobody looks.
func (n DirtyCounts) NobodyText() string {
	switch n.Nobody {
	case 0:
		return ""
	case 1:
		return "1 dirty file that nobody is working on"
	}
	return fmt.Sprintf("%d dirty files that nobody is working on", n.Nobody)
}

// RestText is all the others.
func (n DirtyCounts) RestText() string {
	var out []string
	add := func(n int, one, many string) {
		if n == 1 {
			out = append(out, "1 "+one)
		} else if n > 1 {
			out = append(out, fmt.Sprintf("%d %s", n, many))
		}
	}
	add(n.Worked, "being worked on", "being worked on")
	add(n.Commits, "commit not pushed", "commits not pushed")
	add(n.Stashes, "stash", "stashes")
	add(n.Unread, "worktree could not be read", "worktrees could not be read")
	if len(out) == 0 && n.Nobody == 0 {
		return "Nothing is dirty and everything is pushed"
	}
	return strings.Join(out, " · ")
}

// Of is the part of a board that belongs to a record: a worktree, a repo, a lane, a task or a
// pane. ok is false for a record that has no worktrees.
func (b DirtyBoard) Of(ref Ref) (out []DirtyTree, ok bool) {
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
func (t DirtyTree) ofPane(id string) (DirtyTree, bool) {
	here := slices.ContainsFunc(slices.Concat(t.Panes, t.AtWork), func(p WorkPane) bool { return p.ID == id })
	t.List = t.List.Only(func(f ChangedFile) bool { return f.By.Is(id) || here && f.By.Sureness == WhoUnknown })
	return t, t.List.Count > 0 || here && t.NotPushed()
}
