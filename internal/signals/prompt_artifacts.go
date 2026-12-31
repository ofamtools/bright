package signals

import (
	"context"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/review"
)

// ScanUserPrompt parses text submitted by the user (via agent hooks or Mabuchii's
// prompt composer), captures any referenced artifacts (PRs, links, documents/files,
// code snippets, services, questions), attaches them to both the active task and
// resolved project(s), and—unless setting `signals.pin_prompt_artifacts` is false—
// automatically stars and pins them (including promoting pre-existing artifacts) so
// they float to the top of Hub & project context and are immediately reusable.
func (e *Extractor) ScanUserPrompt(ctx context.Context, paneID, taskID, promptText string) ScanReport {
	ctx = domain.WithBackgroundOrigin(ctx, "Signals")
	cleaned := typedPrompt(promptText)
	if e.store == nil || strings.TrimSpace(cleaned) == "" {
		return ScanReport{}
	}
	report := e.scan(ctx, paneID, taskID, cleaned, scanOptions{
		fromUserPrompt: true,
		promote:        e.pinPromptArtifactsEnabled(ctx),
	})
	e.endTyping(strings.TrimSpace(paneID))
	return report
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
	case "document", domain.CodeFileKind:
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
	ctx = domain.WithBackgroundOrigin(ctx, "Signals")
	if review.IsIgnoredRecord(ctx, e.store, existing, e.resolveProjectIDs(ctx, paneID, taskID)) {
		return domain.Record{}, false, nil
	}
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
	ctx = domain.WithBackgroundOrigin(ctx, "Signals")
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

// resolvePaneTaskID returns the task ID associated with paneID, checking pane.taskId
// first and then falling back through pane.laneId -> lane.taskId (or lane tracks edge).
func (e *Extractor) resolvePaneTaskID(ctx context.Context, paneID string) string {
	paneID = strings.TrimSpace(paneID)
	if e.store == nil || paneID == "" {
		return ""
	}
	pRec, err := e.store.Get(ctx, domain.Ref{Kind: "pane", ID: paneID})
	if err != nil {
		return ""
	}
	if tid := strings.TrimSpace(pRec.StringProp("taskId")); tid != "" {
		return tid
	}
	laneID := strings.TrimSpace(pRec.StringProp("laneId"))
	if laneID == "" {
		return ""
	}
	return e.resolveLaneTaskID(ctx, laneID)
}

func (e *Extractor) resolveLaneTaskID(ctx context.Context, laneID string) string {
	laneID = strings.TrimSpace(laneID)
	if e.store == nil || laneID == "" {
		return ""
	}
	laneRef := domain.Ref{Kind: "lane", ID: laneID}
	if lRec, err := e.store.Get(ctx, laneRef); err == nil {
		if tid := strings.TrimSpace(lRec.StringProp("taskId")); tid != "" {
			return tid
		}
	}
	if rels, err := e.store.Related(ctx, laneRef, ""); err == nil {
		for _, rel := range rels {
			if rel.Edge != "tracks" && rel.Edge != "taskId" {
				continue
			}
			other := rel.To
			if other == laneRef {
				other = rel.From
			}
			if other.Kind == "task" && strings.TrimSpace(other.ID) != "" {
				return strings.TrimSpace(other.ID)
			}
		}
	}
	return ""
}

// resolveProjectIDs resolves all active project IDs from the source pane, its lane,
// and task (walking ancestor tasks/panes via parentId or child_of, works_on links,
// single-project repos, matching pane/task cwd against project dirs, and finally
// falling back to setting:project.active).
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
	var paneCwd, laneID string
	if paneID != "" {
		for _, pid := range e.directProjectIDs(ctx, domain.Ref{Kind: "pane", ID: paneID}) {
			add(pid)
		}
		if pRec, err := e.store.Get(ctx, domain.Ref{Kind: "pane", ID: paneID}); err == nil {
			paneCwd = strings.TrimSpace(pRec.StringProp("cwd"))
			laneID = strings.TrimSpace(pRec.StringProp("laneId"))
			if resolvedTaskID == "" {
				resolvedTaskID = strings.TrimSpace(pRec.StringProp("taskId"))
			}
		}
	}

	if laneID != "" {
		for _, pid := range e.directProjectIDs(ctx, domain.Ref{Kind: "lane", ID: laneID}) {
			add(pid)
		}
		if resolvedTaskID == "" {
			resolvedTaskID = e.resolveLaneTaskID(ctx, laneID)
		}
	}

	var taskCwd string
	if resolvedTaskID != "" {
		for _, pid := range e.taskChainProjectIDs(ctx, resolvedTaskID) {
			add(pid)
		}
		if tRec, err := e.store.Get(ctx, domain.Ref{Kind: "task", ID: resolvedTaskID}); err == nil {
			taskCwd = strings.TrimSpace(tRec.StringProp("cwd"))
		}
	}

	// Consult the canonical domain.ResolveProjects resolver for pane, lane, and task to
	// cover parent panes/lanes, works_on links, and single-project repo/worktree inheritance.
	lookup := e.projectLookup(ctx)
	for _, ref := range []domain.Ref{
		{Kind: "pane", ID: paneID},
		{Kind: "lane", ID: laneID},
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

	// Before falling back to setting:project.active, match pane.cwd (then task.cwd)
	// against all project records' cwd, dirs, and linked dir records using longest
	// path-boundary-safe prefix match.
	if len(out) == 0 {
		for _, cwd := range []string{paneCwd, taskCwd} {
			if cwd == "" {
				continue
			}
			for _, pid := range e.matchProjectsByCwd(ctx, cwd) {
				add(pid)
			}
			if len(out) > 0 {
				break
			}
		}
	}

	// Fallback to the active project setting if neither pane, lane, task, nor cwd resolved a project.
	if len(out) == 0 {
		if pid := e.store.SettingString(ctx, "project.active", ""); pid != "" {
			if _, perr := e.store.Get(ctx, domain.Ref{Kind: "project", ID: pid}); perr == nil {
				add(pid)
			}
		}
	}
	return out
}

func normalizeMatchPath(raw string) string {
	p := strings.TrimSpace(domain.ResolveCwd(raw))
	if p == "" {
		return ""
	}
	return filepath.Clean(p)
}

func pathMatchesDir(target, base string) bool {
	if target == "" || base == "" {
		return false
	}
	if target == base {
		return true
	}
	if base == string(filepath.Separator) {
		return strings.HasPrefix(target, base)
	}
	return strings.HasPrefix(target, base+string(filepath.Separator))
}

func (e *Extractor) projectDirsForMatch(ctx context.Context, proj domain.Record) []string {
	var dirs []string
	add := func(raw string) {
		p := normalizeMatchPath(raw)
		if p != "" && !slices.Contains(dirs, p) {
			dirs = append(dirs, p)
		}
	}
	add(proj.StringProp("cwd"))
	for _, p := range domain.Strings(proj.Props["dirs"]) {
		add(p)
	}
	if rels, err := e.store.Related(ctx, proj.Ref(), ""); err == nil {
		for _, rel := range rels {
			if rel.Edge != "in_project" && rel.Edge != "projectId" {
				continue
			}
			other := rel.To
			if other == proj.Ref() {
				other = rel.From
			}
			if other.Kind != "dir" {
				continue
			}
			if dRec, gerr := e.store.Get(ctx, other); gerr == nil && !dRec.BoolProp("archived") {
				add(dRec.StringProp("path"))
			}
		}
	}
	return dirs
}

func (e *Extractor) matchProjectsByCwd(ctx context.Context, cwd string) []string {
	target := normalizeMatchPath(cwd)
	if e.store == nil || target == "" {
		return nil
	}
	projects, err := e.store.List(ctx, domain.Query{Kind: "project"})
	if err != nil || len(projects) == 0 {
		return nil
	}
	bestLen := 0
	var matched []string
	for _, proj := range projects {
		if proj.BoolProp("archived") {
			continue
		}
		projBest := 0
		for _, dir := range e.projectDirsForMatch(ctx, proj) {
			if pathMatchesDir(target, dir) && len(dir) > projBest {
				projBest = len(dir)
			}
		}
		if projBest == 0 {
			continue
		}
		if projBest > bestLen {
			bestLen = projBest
			matched = []string{proj.ID}
		} else if projBest == bestLen && !slices.Contains(matched, proj.ID) {
			matched = append(matched, proj.ID)
		}
	}
	sort.Strings(matched)
	return matched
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
