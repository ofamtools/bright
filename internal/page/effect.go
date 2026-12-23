package page

// Effect is a request to the shell, which carries them out in order.
type Effect interface{ effect() }

// Run executes a catalog action. The page then receives Finished.
type Run struct {
	Action string
	Args   map[string]any
}

// Mode switches between insert and normal.
type Mode struct{ Insert bool }

// Status shows a message in the bottom bar.
type Status struct {
	Text  string
	IsErr bool
}

func (Run) effect()    {}
func (Mode) effect()   {}
func (Status) effect() {}
