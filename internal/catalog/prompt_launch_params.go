package catalog

import "slices"

// addPromptLaunchParams attaches optional profileId, model, projectId, and cwd
// parameters to every catalog action that kicks off an agent prompt.
func addPromptLaunchParams(c *Catalog) {
	extra := map[string][]ParamSpec{
		"pane.spawn": {
			{Name: "profileId", Type: "ref", TargetKind: "profile", Description: "Optional model profile preset (sets harness, model, extraArgs, and default cwd)"},
		},
		"task.dispatch_agent": {
			{Name: "profileId", Type: "ref", TargetKind: "profile"},
			{Name: "model", Type: "string"},
			{Name: "projectId", Type: "ref", TargetKind: "project"},
		},
		"task.send_prompt": {
			{Name: "profileId", Type: "ref", TargetKind: "profile"},
			{Name: "model", Type: "string"},
			{Name: "projectId", Type: "ref", TargetKind: "project"},
			{Name: "cwd", Type: "string"},
		},
		"pr.review": {
			{Name: "profileId", Type: "ref", TargetKind: "profile"},
			{Name: "model", Type: "string"},
			{Name: "projectId", Type: "ref", TargetKind: "project"},
			{Name: "cwd", Type: "string"},
		},
		"link.summarize": {
			{Name: "profileId", Type: "ref", TargetKind: "profile"},
			{Name: "model", Type: "string"},
			{Name: "projectId", Type: "ref", TargetKind: "project"},
			{Name: "cwd", Type: "string"},
		},
		"turn.reply": {
			{Name: "profileId", Type: "ref", TargetKind: "profile"},
			{Name: "model", Type: "string"},
			{Name: "projectId", Type: "ref", TargetKind: "project"},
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
