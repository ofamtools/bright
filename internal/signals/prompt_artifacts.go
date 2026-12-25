package signals

import (
	"context"
	"slices"
	"sort"
	"strings"

	"bright/internal/domain"
)

// ScanUserPrompt parses text submitted by the user (via agent hooks or Bright's
// prompt composer), captures any referenced artifacts (PRs, links, documents/files,
// code snippets, services, questions), attaches them to both the active task and
// resolved project(s), and—unless setting `signals.pin_prompt_artifacts` is false—
// automatically stars and pins them (including promoting pre-existing artifacts) so
// they float to the top of Hub & project context and are immediately reusable.
func (e *Extractor) ScanUserPrompt(ctx context.Context, paneID, taskID, promptText string) ScanReport {
	cleaned := typedPrompt(promptText)
	if e.store == nil || strings.TrimSpace(cleaned) == "" {
		return ScanReport{}
	}
	return e.scan(ctx, paneID, taskID, cleaned, scanOptions{
		fromUserPrompt: true,
		promote:        e.pinPromptArtifactsEnabled(ctx),
	})
}

func (e *Extractor) lookupExistingArtifact(ctx context.Context, kind, defaultID, value string) (domain.Record, bool) {
	if e.store == nil {
		return domain.Record{}, false
	}
	if defaultID != "" {
		if rec, err := e.store.Get(ctx, domain.Ref{Kind: kind, ID: defaultID}); err == nil {
			return rec, true
		}
	}
	return e.findExistingArtifact(ctx, kind, value)
}

func (e *Extractor) findExistingArtifact(ctx context.Context, kind, value string) (domain.Record, bool) {
	if e.store == nil || strings.TrimSpace(value) == "" {
		return domain.Record{}, false
	}
	var keyProp string
	switch kind {
	case "pr", "link", "service":
		keyProp = "url"
	case "document":
		keyProp = "path"
	case "snippet":
		keyProp = "code"
	default:
		return domain.Record{}, false
	}
	recs, err := e.store.List(ctx, domain.Query{
		Kind:    kind,
		Filters: map[string]string{keyProp: value},
	})
	if err != nil || len(recs) == 0 {
		return domain.Record{}, false
	}
	return recs[0], true
}

func (e *Extractor) promoteExistingArtifact(ctx context.Context, existing domain.Record, paneID, taskID string) (domain.Record, bool, error) {
	patch := map[string]any{}
	if !existing.BoolProp("starred") {
		patch["starred"] = true
	}
	if !existing.BoolProp("pinned") {
		patch["pinned"] = true
	}
	if !existing.BoolProp("fromUserPrompt") {
		patch["fromUserPrompt"] = true
	}
	if existing.StringProp("captureSource") != "user_prompt" {
		patch["captureSource"] = "user_prompt"
	}
	if paneID != "" && strings.TrimSpace(existing.StringProp("paneId")) == "" {
		patch["paneId"] = paneID
	}
	if taskID != "" && strings.TrimSpace(existing.StringProp("taskId")) == "" {
		patch["taskId"] = taskID
	}
	rec := existing
	patched := false
	if len(patch) > 0 {
		var err error
		rec, err = e.store.Patch(ctx, existing.Ref(), patch)
		if err != nil {
			return domain.Record{}, false, err
		}
		patched = true
	}
	wiredNew := e.wire(ctx, rec.Ref(), paneID, taskID)
	return rec, patched || wiredNew, nil
}

// wire connects a captured artifact to its source pane, active task, and all resolved
// projects (matching `project.assign`'s `in_project` edge and `projectId` prop semantics).
// Returns true if any new task or project attachment was added.
func (e *Extractor) wire(ctx context.Context, ref domain.Ref, paneID, taskID string) bool {
	if e.store == nil || ref.IsZero() {
		return false
	}
	paneID = strings.TrimSpace(paneID)
	taskID = strings.TrimSpace(taskID)

	existingProjs := map[string]bool{}
	hasTaskEdge := false
	if rels, err := e.store.Related(ctx, ref, ""); err == nil {
		for _, rel := range rels {
			other := rel.To
			if other == ref {
				other = rel.From
			}
			if (rel.Edge == "in_project" || rel.Edge == "projectId") && other.Kind == "project" {
				existingProjs[other.ID] = true
			}
			if rel.Edge == "has_artifact" && other.Kind == "task" && other.ID == taskID {
				hasTaskEdge = true
			}
		}
	}

	wiredNew := false
	if paneID != "" {
		_, _ = e.store.Relate(ctx, domain.Ref{Kind: "pane", ID: paneID}, "captured", ref, nil)
	}
	if taskID != "" {
		_, _ = e.store.Relate(ctx, domain.Ref{Kind: "task", ID: taskID}, "has_artifact", ref, nil)
		if !hasTaskEdge {
			wiredNew = true
		}
	}

	projIDs := e.resolveProjectIDs(ctx, paneID, taskID)
	for _, pid := range projIDs {
		_, _ = e.store.Relate(ctx, ref, "in_project", domain.Ref{Kind: "project", ID: pid}, nil)
		if !existingProjs[pid] {
			wiredNew = true
		}
	}
	if len(projIDs) > 0 {
		if rec, err := e.store.Get(ctx, ref); err == nil {
			if strings.TrimSpace(rec.StringProp("projectId")) == "" && e.recordSupportsProjectIDProp(ctx, rec) {
				_, _ = e.store.SetProperty(ctx, ref, "projectId", projIDs[0])
				wiredNew = true
			}
		}
	}
	return wiredNew
}

// resolveProjectIDs resolves all active project IDs from the source pane and task
// (including walking up ancestor tasks/panes via parentId or child_of, works_on links,
// single-project repos, and finally falling back to setting:project.active).
func (e *Extractor) resolveProjectIDs(ctx context.Context, paneID, taskID string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(pid string) {
		pid = strings.TrimSpace(pid)
		if pid != "" && !seen[pid] {
			seen[pid] = true
			out = append(out, pid)
		}
	}

	resolvedTaskID := strings.TrimSpace(taskID)
	if paneID != "" {
		for _, pid := range e.directProjectIDs(ctx, domain.Ref{Kind: "pane", ID: paneID}) {
			add(pid)
		}
		if pRec, err := e.store.Get(ctx, domain.Ref{Kind: "pane", ID: paneID}); err == nil {
			if resolvedTaskID == "" {
				resolvedTaskID = strings.TrimSpace(pRec.StringProp("taskId"))
			}
		}
	}

	if resolvedTaskID != "" {
		for _, pid := range e.taskChainProjectIDs(ctx, resolvedTaskID) {
			add(pid)
		}
	}

	// Consult the canonical domain.ResolveProjects resolver for both pane and task to
	// cover parent panes, works_on links, and single-project repo/worktree inheritance.
	lookup := e.projectLookup(ctx)
	for _, ref := range []domain.Ref{
		{Kind: "pane", ID: paneID},
		{Kind: "task", ID: resolvedTaskID},
	} {
		if ref.ID == "" {
			continue
		}
		rec, err := e.store.Get(ctx, ref)
		if err != nil {
			rec = domain.Record{Kind: ref.Kind, ID: ref.ID}
		}
		for _, p := range domain.ResolveProjects(rec, lookup) {
			add(p.ID)
		}
	}

	// Fallback to the active project setting if neither pane nor task resolved a project.
	if len(out) == 0 {
		if sRec, err := e.store.Get(ctx, domain.Ref{Kind: "setting", ID: "project.active"}); err == nil {
			if pid := strings.TrimSpace(sRec.StringProp("value")); pid != "" {
				if _, perr := e.store.Get(ctx, domain.Ref{Kind: "project", ID: pid}); perr == nil {
					add(pid)
				}
			}
		}
	}
	return out
}

func (e *Extractor) directProjectIDs(ctx context.Context, ref domain.Ref) []string {
	if ref.IsZero() {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	add := func(pid string) {
		pid = strings.TrimSpace(pid)
		if pid != "" && !seen[pid] {
			seen[pid] = true
			out = append(out, pid)
		}
	}
	if rec, err := e.store.Get(ctx, ref); err == nil {
		add(rec.StringProp("projectId"))
	}
	if rels, err := e.store.Related(ctx, ref, ""); err == nil {
		for _, rel := range rels {
			if rel.Edge != "in_project" && rel.Edge != "projectId" {
				continue
			}
			other := rel.To
			if other == ref {
				other = rel.From
			}
			if other.Kind == "project" {
				add(other.ID)
			}
		}
	}
	return out
}

// taskChainProjectIDs walks from startTaskID up ancestor tasks (parentId or child_of,
// cycle-safe) and returns all direct project IDs on the nearest task that has them.
func (e *Extractor) taskChainProjectIDs(ctx context.Context, startTaskID string) []string {
	visited := map[string]bool{}
	curID := strings.TrimSpace(startTaskID)
	for curID != "" && !visited[curID] {
		visited[curID] = true
		ref := domain.Ref{Kind: "task", ID: curID}
		if pids := e.directProjectIDs(ctx, ref); len(pids) > 0 {
			return pids
		}
		nextID := ""
		if rec, err := e.store.Get(ctx, ref); err == nil {
			nextID = strings.TrimSpace(rec.StringProp("parentId"))
		}
		if nextID == "" {
			if rels, err := e.store.Related(ctx, ref, "child_of"); err == nil {
				for _, rel := range rels {
					if rel.From == ref && rel.To.Kind == "task" && rel.To.ID != "" {
						nextID = rel.To.ID
						break
					}
				}
			}
		}
		curID = nextID
	}
	return nil
}

func (e *Extractor) projectLookup(ctx context.Context) domain.ProjectLookup {
	return domain.ProjectLookup{
		Project: func(id string) (domain.Record, bool) {
			if strings.TrimSpace(id) == "" {
				return domain.Record{}, false
			}
			if p, err := e.store.Get(ctx, domain.Ref{Kind: "project", ID: id}); err == nil {
				return p, true
			}
			// Allow lightweight references to projectId strings even if the project record
			// wasn't explicitly created first.
			return domain.Record{Kind: "project", ID: id}, true
		},
		Record: func(r domain.Ref) (domain.Record, bool) {
			got, err := e.store.Get(ctx, r)
			return got, err == nil
		},
		InProject: func(r domain.Ref) []domain.Record {
			rels, err := e.store.Related(ctx, r, "")
			if err != nil {
				return nil
			}
			var out []domain.Record
			seen := map[string]bool{}
			for _, rel := range rels {
				if rel.Edge != "in_project" && rel.Edge != "projectId" {
					continue
				}
				other := rel.To
				if other == r {
					other = rel.From
				}
				if other.Kind != "project" || seen[other.ID] {
					continue
				}
				seen[other.ID] = true
				if p, perr := e.store.Get(ctx, other); perr == nil {
					out = append(out, p)
				} else {
					out = append(out, domain.Record{Kind: "project", ID: other.ID})
				}
			}
			sort.SliceStable(out, func(i, j int) bool {
				return strings.ToLower(out[i].Title()) < strings.ToLower(out[j].Title())
			})
			return out
		},
		TaskLinks: func(r domain.Ref) []string {
			rels, err := e.store.Related(ctx, r, "")
			if err != nil {
				return nil
			}
			var ids []string
			for _, rel := range rels {
				switch rel.Edge {
				case "has_artifact", "references", "tracks", "asks", "relates_to", "taskId", "works_on", "claims", "attached_to", "promoted_from":
					other := rel.To
					if other == r {
						other = rel.From
					}
					if other.Kind == "task" && other.ID != "" && !slices.Contains(ids, other.ID) {
						ids = append(ids, other.ID)
					}
				}
			}
			return ids
		},
	}
}

func (e *Extractor) recordSupportsProjectIDProp(ctx context.Context, rec domain.Record) bool {
	if _, has := rec.Props["projectId"]; has {
		return true
	}
	if nounRec, err := e.store.Get(ctx, domain.Ref{Kind: "noun", ID: rec.Kind}); err == nil {
		if _, ok := nounRec.NounSchema().PropertySpec("projectId"); ok {
			return true
		}
	}
	return false
}
