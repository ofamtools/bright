package page

import "ofam.dev/mabuchii/internal/domain"

// Change changes a record from what it is at that moment. Make gets it freshly read and answers
// the properties to write; when somebody else writes those in between, Make is asked again, so
// that no change gets lost. Said is shown when it is saved.
type Change struct {
	Ref  domain.Ref
	Make func(now domain.Record) (map[string]any, error)
	Said string
}

func (Change) effect() {}

// AskFirst shows what an action would do, with every argument and the command that it runs, and
// runs it only when the owner says yes. It is for actions that somebody else wrote down, such as
// the author of a page. Label is what they call it, and Fill opens its form after the yes.
type AskFirst struct {
	Action, Label string
	Args          map[string]any
	Fill          bool
}

func (AskFirst) effect() {}
