package domain

import (
	"fmt"
	"time"
)

// WorkPageSetting puts Coordination, Worktrees and Repos on one page with tabs.
const WorkPageSetting = "ui.work_page"

// SomeEdits is the number of edits when only the fact is known that there are some.
const SomeEdits = -1

// WorkPane is a pane that works in a worktree, or one of its subagents.
type WorkPane struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Helper string `json:"subagent,omitempty"`
	Status string `json:"status,omitempty"`
}

// Label is the name of the pane, and of its subagent.
func (p WorkPane) Label() string {
	if p.Helper == "" {
		return p.Name
	}
	return p.Name + " › " + p.Helper
}

// WorkLane is a lane that is worked on in a worktree.
type WorkLane struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status,omitempty"`
}

// WorkTree is one worktree with everything that belongs to it.
type WorkTree struct {
	ID, RepoID, Repo string
	Branch, Path     string
	Main             bool // the folder that the repo itself lives in
	Removed          bool // from disk
	Done, Merged     bool // two facts: neither says anything about the other
	MergedInto       string
	MergedAt         time.Time
	Ahead            int    // commits that the default branch does not have
	Behind           int    // commits of origin that the main folder lacks
	NotMovedOn       string // what keeps the main folder there, in a few words
	Edits            int    // files that are not committed, or SomeEdits
	TaskID           string
	Lanes            []WorkLane
	Panes            []WorkPane
	Since, ChangedAt time.Time
}

// MainText says what the main folder is, or what keeps it from moving on.
func (t WorkTree) MainText() string {
	if t.NotMovedOn != "" {
		return "not moved on: " + t.NotMovedOn
	}
	return "main checkout"
}

// State is the one word for how far the work in a worktree is.
func (t WorkTree) State() string {
	switch {
	case t.Removed:
		return "removed"
	case t.Merged:
		return "merged"
	case t.Done:
		return "review"
	case len(t.Panes) > 0:
		return "running"
	}
	return "idle"
}

// WorkRepo is one repo with its worktrees: the main one first, then the newest.
type WorkRepo struct {
	ID, Name, Path, Branch string
	Release                ReleaseTurn
	Lanes                  []WorkLane // open ones
	Tasks                  []string   // of the open lanes and the worktrees that are not merged
	Trees                  []WorkTree
}

// Panes are the open panes in all worktrees of the repo, each once.
func (r WorkRepo) Panes() []WorkPane {
	var out []WorkPane
	seen := map[string]bool{}
	for _, t := range r.Trees {
		for _, p := range t.Panes {
			if !seen[p.ID] {
				seen[p.ID] = true
				out = append(out, p)
			}
		}
	}
	return out
}

// Fresh reports whether a removed worktree went away so recently that it is still news.
func (t WorkTree) Fresh(now time.Time) bool { return now.Sub(t.ChangedAt) < 24*time.Hour }

// EditsText is the number of uncommitted files as people read it.
func (t WorkTree) EditsText() string {
	switch t.Edits {
	case 0:
		return ""
	case SomeEdits:
		return "uncommitted files"
	case 1:
		return "1 uncommitted file"
	}
	return fmt.Sprintf("%d uncommitted files", t.Edits)
}
