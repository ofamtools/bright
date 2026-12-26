package page

import "bright/internal/domain"

// ReadingBoards says that the shell started to read the Coordination boards.
type ReadingBoards struct{}

// ShowBoards hands over the Coordination boards, or why they could not be read. Only the board
// of the shown repo has its changed files.
type ShowBoards struct {
	Boards []domain.WorkBoard
	Err    error
}

func (ReadingBoards) intent() {}
func (ShowBoards) intent()    {}
