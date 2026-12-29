package page

import "ofam.dev/mabuchii/internal/domain"

// ShowGraph hands the Compare and Branches pages a repo: its commits, whose HEAD is meant, and the
// settings. Without a graph it is still being read, or Problem says why it cannot be.
type ShowGraph struct {
	RepoID, Repo string
	Place, Repos int // which of the repos that is, from 1 on
	Folder       string
	Graph        *domain.CommitGraph
	Problem      string
	Lines        int
	NewestLeft   bool
	Comparisons  []domain.Comparison
	Trees        map[string]string // the worktree of a branch
	Folders      map[string]string // and its folder
	AtWork       map[string]string // who works on a branch, in a few words
	FocusBranch  string            // when set with a new FocusSeq, jump directly to this branch
	FocusSeq     int
}

// ShowRange hands over the files of a commit or a range. Its Source says which one that is.
type ShowRange struct {
	Files   domain.FileList
	Problem string
}

func (ShowGraph) intent() {}
func (ShowRange) intent() {}
