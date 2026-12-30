package catalog

import "slices"

// addPromptLaunchParams attaches optional profileId, model, projectId, and cwd
// parameters to the catalog actions that kick off an agent prompt. task.send_prompt keeps its
// own: to start a pane for a task with these choices, pane.spawn takes the taskId.
func addPromptLaunchParams(c *Catalog) {
	noProject := ParamSpec{Name: "withoutProject", Type: "bool", Description: "Start in no project, not even that of the task or the active one"}
	extra := map[string][]ParamSpec{
		"pane.spawn": {
			{Name: "profileId", Type: "ref", TargetKind: "profile", Description: "Optional model profile preset (sets harness, model, extraArgs, and default cwd)"},
			noProject,
		},
		"task.dispatch_agent": {
			{Name: "profileId", Type: "ref", TargetKind: "profile"},
			{Name: "model", Type: "string"},
			{Name: "projectId", Type: "ref", TargetKind: "project"},
			noProject,
		},
		"checklist.dispatch_agent": {
			{Name: "profileId", Type: "ref", TargetKind: "profile"},
			{Name: "model", Type: "string"},
			{Name: "projectId", Type: "ref", TargetKind: "project"},
			noProject,
			{Name: "cwd", Type: "dir"},
			{Name: "prompt", Type: "string"},
		},
		"pr.review": {
			{Name: "profileId", Type: "ref", TargetKind: "profile"},
			{Name: "model", Type: "string"},
			{Name: "projectId", Type: "ref", TargetKind: "project"},
			noProject,
			{Name: "cwd", Type: "string"},
		},
		"link.summarize": {
			{Name: "profileId", Type: "ref", TargetKind: "profile"},
			{Name: "model", Type: "string"},
			{Name: "projectId", Type: "ref", TargetKind: "project"},
			noProject,
			{Name: "cwd", Type: "string"},
		},
		"turn.reply": {
			{Name: "harness", Type: "ref", TargetKind: "harness", Description: "Program of the new pane, when the pane of the turn is gone"},
			{Name: "profileId", Type: "ref", TargetKind: "profile"},
			{Name: "model", Type: "string"},
			{Name: "projectId", Type: "ref", TargetKind: "project"},
			noProject,
			{Name: "cwd", Type: "string"},
		},
	}
	for id, params := range extra {
		sp, ok := c.Get(id)
		if !ok {
			continue
		}
		changed := false
		for _, p := range params {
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
