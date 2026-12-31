package composer

import ocomposer "ofam.dev/o-tui/composer"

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
	k := b.core.Keep()
	return Kept{
		Target: k.Meta["target"], Task: k.Meta["task"], Profile: k.Meta["profile"],
		Project: k.Meta["project"], ProjectCleared: k.Cleared["project"], Cwd: k.Meta["cwd"],
		Caret: k.Caret, Drafts: k.Drafts,
	}
}

func (b *Box) Return(to Kept) {
	meta := map[string]string{}
	for k, v := range map[string]string{
		"target": to.Target, "task": to.Task, "profile": to.Profile,
		"project": to.Project, "cwd": to.Cwd,
	} {
		if v != "" {
			meta[k] = v
		}
	}
	var cleared map[string]bool
	if to.ProjectCleared {
		cleared = map[string]bool{"project": true}
	}
	b.core.Return(ocomposer.Kept{
		Meta: meta, Cleared: cleared, Caret: to.Caret, Drafts: to.Drafts,
	})
}
