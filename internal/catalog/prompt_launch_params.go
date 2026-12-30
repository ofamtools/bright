package catalog

import "slices"

// StandardLaunchParams are the canonical override parameters accepted by every
// catalog action that starts an agent or pane (Launch != "").
func StandardLaunchParams() []ParamSpec {
	return []ParamSpec{
		{Name: "profileId", Type: "ref", TargetKind: "profile", Description: "Optional model profile preset (sets harness, model, extraArgs, and default cwd)"},
		{Name: "harness", Type: "ref", TargetKind: "harness", Description: "Agent or shell harness to launch"},
		{Name: "model", Type: "string", Description: "Optional model override"},
		{Name: "projectId", Type: "ref", TargetKind: "project", Description: "Project to associate with the spawned pane"},
		{Name: "withoutProject", Type: "bool", Description: "Start in no project, not even that of the task or the active one"},
		{Name: "cwd", Type: "dir", Description: "Working directory for the spawned pane"},
	}
}

// addPromptLaunchParams attaches standard launch parameters to every catalog action
// marked with Launch != "", plus turn.reply and task.send_prompt (which spawn a pane
// on demand when no live target pane exists).
func addPromptLaunchParams(c *Catalog) {
	standard := StandardLaunchParams()
	for _, sp := range c.All() {
		if sp.Launch == "" && sp.ID != "turn.reply" && sp.ID != "task.send_prompt" {
			continue
		}
		changed := false
		for _, p := range standard {
			exists := slices.ContainsFunc(sp.Params, func(cur ParamSpec) bool { return cur.Name == p.Name })
			if !exists {
				sp.Params = append(sp.Params, p)
				changed = true
			}
		}
		if changed {
			_ = c.Register(sp)
		}
	}
}
