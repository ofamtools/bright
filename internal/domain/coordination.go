package domain

import (
	"cmp"
	"path"
	"slices"
	"strings"
	"time"
)

// The release turn of a repo, on the repo record.
const (
	ReleasePaneProp    = "releasePaneId"
	ReleaseSinceProp   = "releaseSince"
	ReleaseVersionProp = "releaseVersion"
)

// CoordinationPageSetting shows the Coordination page in the page picker and the pins.
const CoordinationPageSetting = "ui.coordination_page"

// WorkGroup says where on the board a line belongs.
type WorkGroup string

const (
	WorkNow     WorkGroup = "now"
	WorkPlanned WorkGroup = "planned"
	WorkNobody  WorkGroup = "nobody" // open, but no agent is on it
	WorkDone    WorkGroup = "done"
)

// NoRepo is the RepoID of the board with the lanes that Bright cannot place in a repo.
const NoRepo = "no-repo"

// doneShown is how much finished work a board shows at first.
const doneShown = 8

// WorkBoard is who works on what in one repo at one moment. Within a group the lines are a tree:
// a lane comes before its child lanes.
type WorkBoard struct {
	RepoID  string      `json:"repoId"`
	Repo    string      `json:"repo"`
	Path    string      `json:"path"`
	Release ReleaseTurn `json:"release"`
	Items   []WorkItem  `json:"items"`
	// DoneMore counts finished lines that ShortDone left out.
	DoneMore int       `json:"doneMore,omitempty"`
	ReadAt   time.Time `json:"readAt"`
}

// ReleaseTurn is who may release now. Without a PaneID it is free.
type ReleaseTurn struct {
	PaneID   string    `json:"paneId,omitempty"`
	Pane     string    `json:"pane,omitempty"`
	PaneOpen bool      `json:"paneOpen,omitempty"`
	Since    time.Time `json:"since,omitzero"`
	Version  string    `json:"version,omitempty"`
}

// Held reports whether somebody has the turn.
func (r ReleaseTurn) Held() bool { return r.PaneID != "" }

// ReleaseTurnTime is how long an open pane can keep the turn to itself.
const ReleaseTurnTime = 45 * time.Minute

// Freeable reports whether anyone may free the turn: its pane is closed, or has had it for so
// long that it is probably stuck. A stuck agent must not stop the releases of a whole night.
func (r ReleaseTurn) Freeable(now time.Time) bool {
	return r.Held() && (!r.PaneOpen || now.Sub(r.Since) > ReleaseTurnTime)
}

// WorkItem is one line of the board: a lane, or without a LaneID a worktree with changes and an
// open pane that no open lane belongs to.
type WorkItem struct {
	Group      WorkGroup     `json:"group"`
	LaneID     string        `json:"laneId,omitempty"`
	ParentID   string        `json:"parentId,omitempty"`
	Parent     string        `json:"parent,omitempty"` // title of the parent lane when it is not in this group
	Depth      int           `json:"depth,omitempty"`  // how deep below other lanes of this group
	RepoBy     string        `json:"repoBy,omitempty"` // what told the repo, when it was not a worktree
	Title      string        `json:"title,omitempty"`
	Status     string        `json:"status,omitempty"`
	Note       string        `json:"note,omitempty"`
	WaitingFor string        `json:"waitingFor,omitempty"`
	PaneID     string        `json:"paneId,omitempty"`
	Pane       string        `json:"pane,omitempty"`
	PaneOpen   bool          `json:"paneOpen"`
	Releasing  bool          `json:"releasing,omitempty"`
	TaskID     string        `json:"taskId,omitempty"`
	WorktreeID string        `json:"worktreeId,omitempty"`
	Path       string        `json:"path,omitempty"`
	Branch     string        `json:"branch,omitempty"`
	Declared   []string      `json:"declared,omitempty"` // files the agent said it will change
	Changed    []string      `json:"changed,omitempty"`  // files git says are changed
	ChangedN   int           `json:"changedCount"`
	Overlaps   []WorkOverlap `json:"overlaps,omitempty"`
	UpdatedAt  time.Time     `json:"updatedAt"`
}

// Ref is the record of the line: its lane, or its worktree when there is no lane yet.
func (w WorkItem) Ref() Ref {
	if w.LaneID != "" {
		return Ref{Kind: "lane", ID: w.LaneID}
	}
	return Ref{Kind: "worktree", ID: w.WorktreeID}
}

// Name is the title as people read it.
func (w WorkItem) Name() string {
	if w.LaneID == "" {
		return "no lane yet"
	}
	return cmp.Or(w.Title, "(lane without a title)")
}

// Who is the agent as people read it.
func (w WorkItem) Who() string {
	switch {
	case w.PaneID == "":
		return "nobody"
	case !w.PaneOpen:
		return cmp.Or(w.Pane, "agent") + " (closed)"
	}
	return cmp.Or(w.Pane, "agent")
}

// State is the lane status, or releasing for the agent that has the release turn.
func (w WorkItem) State() string {
	switch {
	case w.Releasing:
		return "releasing"
	case w.LaneID == "":
		return "-"
	}
	return cmp.Or(w.Status, "planned")
}

// WorkOverlap is another line that touches the same files.
type WorkOverlap struct {
	With       Ref      `json:"with"`
	Name       string   `json:"name"`
	PaneID     string   `json:"paneId,omitempty"`
	Who        string   `json:"who"`
	Files      []string `json:"files,omitempty"`
	FilesN     int      `json:"fileCount"`
	SameFolder bool     `json:"sameFolder,omitempty"` // both work in one checkout, so git cannot tell them apart
}

// OpenLaneStatus reports whether a lane with this status is still open work.
func OpenLaneStatus(status string) bool {
	switch status {
	case "done", "merged", "cancelled", "parked":
		return false
	}
	return true
}

// ParsePaths reads the files property: paths split by commas or lines, below top when they are
// absolute. "none" is the empty list.
func ParsePaths(text, top string) []string {
	var out []string
	for _, p := range strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == '\n' }) {
		p = strings.TrimSpace(p)
		if p == "" || strings.EqualFold(p, "none") {
			continue
		}
		if top != "" && p != top {
			p = strings.TrimPrefix(p, strings.TrimSuffix(top, "/")+"/")
		} else if p == top {
			p = "."
		}
		if star := strings.IndexByte(p, '*'); star >= 0 {
			p = p[:strings.LastIndexByte(p[:star], '/')+1] // the folder that holds the matches
		}
		p = path.Clean(p)
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

func covers(folder, file string) bool {
	return folder == "." || folder == file || strings.HasPrefix(file, folder+"/")
}

// SharedPaths are the paths that two agents both touch. A declared folder covers what is in it.
func SharedPaths(declaredA, changedA, declaredB, changedB []string) []string {
	var out []string
	inB := make(map[string]bool, len(changedB))
	for _, f := range changedB {
		inB[f] = true
	}
	for _, f := range changedA {
		if inB[f] || slices.ContainsFunc(declaredB, func(d string) bool { return covers(d, f) }) {
			out = append(out, f)
		}
	}
	for _, f := range changedB {
		if slices.ContainsFunc(declaredA, func(d string) bool { return covers(d, f) }) {
			out = append(out, f)
		}
	}
	for _, a := range declaredA {
		for _, b := range declaredB {
			if covers(a, b) {
				out = append(out, b)
			} else if covers(b, a) {
				out = append(out, a)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// competes reports whether a line takes part in overlaps. Work that nobody is on counts only
// when it waits to be merged, and a plan only when it names files.
func (w WorkItem) competes() bool {
	switch w.Group {
	case WorkNow:
		return true
	case WorkNobody:
		return w.Status == "review"
	case WorkPlanned:
		return len(w.Declared) > 0
	}
	return false
}

// MarkOverlaps fills in the overlaps between all lines. One pane can have several lines, for its
// subagents, and those can overlap too.
func MarkOverlaps(items []WorkItem) {
	for i := range items {
		items[i].Overlaps = nil
	}
	for i := range items {
		for j := i + 1; j < len(items); j++ {
			a, b := &items[i], &items[j]
			if !a.competes() || !b.competes() {
				continue
			}
			same := a.WorktreeID != "" && a.WorktreeID == b.WorktreeID
			if same && (a.PaneID == b.PaneID || a.ParentID != "" && a.ParentID == b.LaneID || b.ParentID != "" && b.ParentID == a.LaneID) {
				continue // one agent, or a lane and its own part
			}
			var files []string
			if same {
				files = SharedPaths(a.Declared, nil, b.Declared, nil)
			} else {
				files = SharedPaths(a.Declared, a.Changed, b.Declared, b.Changed)
			}
			if same || len(files) > 0 {
				a.Overlaps = append(a.Overlaps, b.overlapFor(files, same))
				b.Overlaps = append(b.Overlaps, a.overlapFor(files, same))
			}
		}
	}
}

func (w WorkItem) overlapFor(files []string, same bool) WorkOverlap {
	return WorkOverlap{With: w.Ref(), Name: w.Name(), PaneID: w.PaneID, Who: w.Who(), Files: files, FilesN: len(files), SameFolder: same}
}

// ShortDone leaves out all finished lines but the first few, and counts them.
func (b WorkBoard) ShortDone() WorkBoard {
	first := slices.IndexFunc(b.Items, func(it WorkItem) bool { return it.Group == WorkDone })
	if first < 0 || len(b.Items) <= first+doneShown {
		return b
	}
	b.DoneMore += len(b.Items) - first - doneShown
	b.Items = b.Items[:first+doneShown]
	return b
}

// Trim shortens the finished work and long file lists for reading. The counts stay.
func (b WorkBoard) Trim(limit int) WorkBoard {
	b = b.ShortDone()
	cut := func(files []string) []string { return files[:min(limit, len(files))] }
	b.Items = slices.Clone(b.Items)
	for i := range b.Items {
		it := &b.Items[i]
		it.Changed = cut(it.Changed)
		it.Overlaps = slices.Clone(it.Overlaps)
		for j := range it.Overlaps {
			it.Overlaps[j].Files = cut(it.Overlaps[j].Files)
		}
	}
	return b
}

// Group returns the lines of one group.
func (b WorkBoard) Group(g WorkGroup) []WorkItem {
	var out []WorkItem
	for _, it := range b.Items {
		if it.Group == g {
			out = append(out, it)
		}
	}
	return out
}

// AgeSince is how long ago a time was, and nothing for a time that is not known.
func AgeSince(since, now time.Time) string {
	if since.IsZero() {
		return ""
	}
	return ShortAge(now.Sub(since))
}
