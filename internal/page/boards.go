package page

import "bright/internal/domain"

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

func (ShowRepos) intent()     {}
func (ReadingBoards) intent() {}
func (ShowBoards) intent()    {}
