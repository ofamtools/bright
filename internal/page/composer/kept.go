package composer

import "maps"

// Kept is what the saved draft does not hold: the choices, the caret and the drafts of panes.
type Kept struct {
	Target  string            `json:"target,omitempty"`
	Task    string            `json:"task,omitempty"`
	Profile string            `json:"profile,omitempty"`
	Caret   int               `json:"caret,omitempty"`
	Drafts  map[string]string `json:"drafts,omitempty"`
}

func (b *Box) Keep() Kept {
	return Kept{Target: b.target, Task: b.task, Profile: b.profile, Caret: b.buf.Cursor(), Drafts: maps.Clone(b.drafts)}
}

func (b *Box) Return(to Kept) {
	b.target, b.task, b.profile = to.Target, to.Task, to.Profile
	b.buf.SetCursor(to.Caret)
	maps.Copy(b.drafts, to.Drafts)
}
