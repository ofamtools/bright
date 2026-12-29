package page

import "ofam.dev/mabuchii/internal/domain"

// ReadingBoards says that the shell started to read the boards or the repos.
type ReadingBoards struct{}

// ShowBoards hands over the Coordination boards, or why they could not be read. Only the board
// of the shown repo has its changed files.
type ShowBoards struct {
	Boards []domain.WorkBoard
	Err    error
}

// ShowRepos hands over all repos with their worktrees, or why they could not be read.
type ShowRepos struct {
	Repos []domain.WorkRepo
	Err   error
}

// ShowDirty hands over what is dirty in all worktrees, or why it could not be read.
type ShowDirty struct {
	Board domain.DirtyBoard
	Err   error
}

// ShowDiff hands over what is different in one file, and the commits of its worktree that are not
// merged.
type ShowDiff struct {
	Worktree string
	Diff     domain.FileDiff
	Commits  []domain.SavedCommit
	Err      error
}

// OpenFile asks the page to show a file of a list with its diff, or without a path the whole list.
type OpenFile struct {
	Source domain.FileSource
	Path   string
	Away   bool // it was asked for on another page, and esc goes back there
}

func (ShowDirty) intent()     {}
func (ShowDiff) intent()      {}
func (OpenFile) intent()      {}
func (ShowRepos) intent()     {}
func (ReadingBoards) intent() {}
func (ShowBoards) intent()    {}
