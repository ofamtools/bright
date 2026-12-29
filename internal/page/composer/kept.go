package composer

import "maps"

// Kept is what the saved draft does not hold: the choices, the caret and the drafts of panes.
type Kept struct {
	Target         string            `json:"target,omitempty"`
	Task           string            `json:"task,omitempty"`
	Profile        string            `json:"profile,omitempty"`
	Project        string            `json:"project,omitempty"`
	ProjectCleared bool              `json:"projectCleared,omitempty"`
	Cwd            string            `json:"cwd,omitempty"`
	Caret          int               `json:"caret,omitempty"`
	Drafts         map[string]string `json:"drafts,omitempty"`
}

func (b *Box) Keep() Kept {
	return Kept{
		Target: b.target, Task: b.task, Profile: b.profile,
		Project: b.project, ProjectCleared: b.projectCleared, Cwd: b.cwd,
		Caret: b.buf.Cursor(), Drafts: maps.Clone(b.drafts),
	}
}

func (b *Box) Return(to Kept) {
	b.target, b.task, b.profile = to.Target, to.Task, to.Profile
	b.project, b.projectCleared, b.cwd = to.Project, to.ProjectCleared, to.Cwd
	b.buf.SetCursor(to.Caret)
	maps.Copy(b.drafts, to.Drafts)
}
