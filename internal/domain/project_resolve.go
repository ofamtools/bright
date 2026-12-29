package domain

import (
	"slices"
	"strings"
)

// ResolvedProject is the resolved project ownership of a record.
type ResolvedProject struct {
	Project   Record
	Inherited bool
	Assigned  bool
}

// ProjectLookup provides read-only lookups for ResolveProject.
type ProjectLookup struct {
	Project   func(id string) (Record, bool)
	Record    func(ref Ref) (Record, bool)
	InProject func(ref Ref) []Record
	TaskLinks func(ref Ref) []string

	viaRepo bool // also ask the repo; only the second look sets it
}

// ResolveProject finds which project rec belongs to, in a single canonical order:
// 1. rec's own projectId (or rec itself when rec.Kind == "project")
// 2. rec's in_project relation
// 3. nearest ancestor by parentId (any depth, cycle-safe)
// 4. rec's task (following the same rule)
// 5. rec's pane (following the same rule)
// 6. only when none of these gives a project: the git repo of rec, its task or its pane, if
// that repo is in exactly one project
func ResolveProject(rec Record, src ProjectLookup) ResolvedProject {
	if rec.Kind == "project" && rec.ID != "" {
		if src.Project != nil {
			if p, ok := src.Project(rec.ID); ok {
				return ResolvedProject{Project: p, Assigned: true}
			}
		}
		return ResolvedProject{Project: rec, Assigned: true}
	}
	if res := resolveProjectRec(rec, 0, map[Ref]bool{}, src); res.Assigned {
		return res
	}
	src.viaRepo = true
	return resolveProjectRec(rec, 0, map[Ref]bool{}, src)
}

// ResolveProjects returns all direct projects of rec if it has any, or else a single-element
// slice containing its inherited project from ResolveProject.
func ResolveProjects(rec Record, src ProjectLookup) []Record {
	if rec.Kind == "project" && rec.ID != "" {
		if res := ResolveProject(rec, src); res.Assigned {
			return []Record{res.Project}
		}
		return nil
	}
	direct := directProjectsOf(rec, src)
	if len(direct) > 0 {
		return direct
	}
	if res := ResolveProject(rec, src); res.Assigned {
		return []Record{res.Project}
	}
	return nil
}

func directProjectsOf(rec Record, src ProjectLookup) []Record {
	var out []Record
	seen := map[string]bool{}
	add := func(p Record) {
		if p.ID == "" || seen[p.ID] {
			return
		}
		seen[p.ID] = true
		out = append(out, p)
	}
	stored := storedFor(rec.Ref(), src)
	if pid := mergedProp(rec, stored, "projectId"); pid != "" {
		if p, ok := lookupProject(pid, src); ok {
			add(p)
		}
	}
	if ref := rec.Ref(); !ref.IsZero() && src.InProject != nil {
		for _, p := range src.InProject(ref) {
			add(p)
		}
	}
	return out
}

func resolveProjectRec(rec Record, depth int, visited map[Ref]bool, src ProjectLookup) ResolvedProject {
	ref := rec.Ref()
	if !ref.IsZero() {
		if visited[ref] {
			return ResolvedProject{}
		}
		visited[ref] = true
	}
	stored := storedFor(ref, src)

	// 1. Own projectId.
	if pid := mergedProp(rec, stored, "projectId"); pid != "" {
		if proj, ok := lookupProject(pid, src); ok {
			return ResolvedProject{Project: proj, Inherited: depth > 0, Assigned: true}
		}
	}

	// 2. Own in_project relation.
	if !ref.IsZero() && src.InProject != nil {
		if projs := src.InProject(ref); len(projs) > 0 {
			return ResolvedProject{Project: projs[0], Inherited: depth > 0, Assigned: true}
		}
	}

	// 3. Nearest ancestor by parentId (any depth, cycle-safe).
	var ancestors []Record
	if rec.Kind != "" {
		ancSeen := map[Ref]bool{}
		if !ref.IsZero() {
			ancSeen[ref] = true
		}
		parentID := mergedProp(rec, stored, "parentId")
		for parentID != "" {
			ancRef := Ref{Kind: rec.Kind, ID: parentID}
			if ancSeen[ancRef] || visited[ancRef] {
				break
			}
			ancSeen[ancRef] = true
			anc := recordOrStub(ancRef, src)
			if direct := directProjectsOf(anc, src); len(direct) > 0 {
				return ResolvedProject{Project: direct[0], Inherited: true, Assigned: true}
			}
			ancestors = append(ancestors, anc)
			parentID = strings.TrimSpace(anc.StringProp("parentId"))
		}
	}

	// 4. Checklist / Task / Pane (following the same rule).
	if res := resolveViaRef(rec, stored, "checklistId", "checklist", depth, visited, src); res.Assigned {
		return res
	}
	if res := resolveViaTask(rec, stored, ref, depth, visited, src); res.Assigned {
		return res
	}
	if res := resolveViaRef(rec, stored, "paneId", "pane", depth, visited, src); res.Assigned {
		return res
	}

	// 6. Repo, on the second look.
	if src.viaRepo {
		if res := resolveViaRepo(rec, stored, src); res.Assigned {
			return res
		}
	}

	// Fallback: ancestor's task or pane (e.g. a side-pane whose parent pane has a task).
	for _, anc := range ancestors {
		ancRef := anc.Ref()
		if visited[ancRef] {
			continue
		}
		visited[ancRef] = true
		if res := resolveViaTask(anc, anc, ancRef, depth+1, visited, src); res.Assigned {
			return res
		}
		if res := resolveViaRef(anc, anc, "paneId", "pane", depth+1, visited, src); res.Assigned {
			return res
		}
	}
	return ResolvedProject{}
}

func resolveViaTask(rec, stored Record, ref Ref, depth int, visited map[Ref]bool, src ProjectLookup) ResolvedProject {
	var taskIDs []string
	if tid := mergedProp(rec, stored, "taskId"); tid != "" {
		taskIDs = append(taskIDs, tid)
	}
	if rec.Kind != "task" && !ref.IsZero() && src.TaskLinks != nil {
		for _, tid := range src.TaskLinks(ref) {
			if tid != "" && !slices.Contains(taskIDs, tid) {
				taskIDs = append(taskIDs, tid)
			}
		}
	}
	for _, tid := range taskIDs {
		taskRec := recordOrStub(Ref{Kind: "task", ID: tid}, src)
		if res := resolveProjectRec(taskRec, depth+1, visited, src); res.Assigned {
			res.Inherited = true
			return res
		}
	}
	return ResolvedProject{}
}

func resolveViaRef(rec, stored Record, prop, kind string, depth int, visited map[Ref]bool, src ProjectLookup) ResolvedProject {
	if id := mergedProp(rec, stored, prop); id != "" {
		if res := resolveProjectRec(recordOrStub(Ref{Kind: kind, ID: id}, src), depth+1, visited, src); res.Assigned {
			res.Inherited = true
			return res
		}
	}
	return ResolvedProject{}
}

// resolveViaRepo takes the project of the repo that rec names, itself or through its worktree.
// A repo shared by several projects says nothing about which one is meant.
func resolveViaRepo(rec, stored Record, src ProjectLookup) ResolvedProject {
	repoID := mergedProp(rec, stored, "repoId")
	if wtID := mergedProp(rec, stored, "worktreeId"); repoID == "" && wtID != "" {
		repoID = strings.TrimSpace(recordOrStub(Ref{Kind: "worktree", ID: wtID}, src).StringProp("repoId"))
	}
	if repoID == "" {
		return ResolvedProject{}
	}
	if projs := directProjectsOf(Record{Kind: "repo", ID: repoID}, src); len(projs) == 1 {
		return ResolvedProject{Project: projs[0], Inherited: true, Assigned: true}
	}
	return ResolvedProject{}
}

func storedFor(ref Ref, src ProjectLookup) Record {
	if ref.IsZero() || src.Record == nil {
		return Record{}
	}
	r, _ := src.Record(ref)
	return r
}

func recordOrStub(ref Ref, src ProjectLookup) Record {
	if src.Record != nil {
		if r, ok := src.Record(ref); ok {
			return r
		}
	}
	return Record{Kind: ref.Kind, ID: ref.ID}
}

func lookupProject(id string, src ProjectLookup) (Record, bool) {
	if id == "" || src.Project == nil {
		return Record{}, false
	}
	return src.Project(id)
}

func mergedProp(rec, stored Record, name string) string {
	if v := strings.TrimSpace(rec.StringProp(name)); v != "" {
		return v
	}
	return strings.TrimSpace(stored.StringProp(name))
}
