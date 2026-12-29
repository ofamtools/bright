package app

import (
	"cmp"
	"slices"
	"sort"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

const noProjectLabel = "NO PROJECT"

// projectEdges are the links that put a record into a project.
var projectEdges = []string{"in_project", "projectId"}

type projectResolveKey struct {
	ref       domain.Ref
	projectID string
	parentID  string
	taskID    string
	paneID    string
	worktree  string
	repo      string
}

type projectMarkKey struct {
	resolve   projectResolveKey
	palette   string
	noProject vt.Color
}

// projectIndex resolves record project ownership using domain.ResolveProject and caches
// results per data version so per-frame page drawing stays O(1) per row.
type projectIndex struct {
	version   int64
	projects  map[string]domain.Record
	records   map[domain.Ref]domain.Record
	inProject map[domain.Ref][]domain.Record
	taskLinks *taskIndex
	resolved  map[projectResolveKey]domain.ResolvedProject
	marks     map[projectMarkKey]page.ProjectMark
}

// load takes the records as they are now. moved says whether a project or a link to one may be
// another; without that, who is in which project by a link stays.
func (x *projectIndex) load(version int64, moved bool, projects []domain.Record, records map[domain.Ref]domain.Record, rels []domain.Relation, tasks *taskIndex) {
	x.version = version
	x.records = records
	x.taskLinks = tasks
	x.resolved = map[projectResolveKey]domain.ResolvedProject{}
	x.marks = map[projectMarkKey]page.ProjectMark{}
	if moved {
		x.link(projects, rels)
	}
}

func (x *projectIndex) link(projects []domain.Record, rels []domain.Relation) {
	x.projects = make(map[string]domain.Record, len(projects))
	for _, p := range projects {
		x.projects[p.ID] = p
	}
	for _, rec := range x.records {
		if rec.Kind == "project" {
			if _, ok := x.projects[rec.ID]; !ok {
				x.projects[rec.ID] = rec
			}
		}
	}
	x.inProject = make(map[domain.Ref][]domain.Record)
	seen := map[domain.Ref]map[string]bool{}
	for _, rel := range rels {
		if !slices.Contains(projectEdges, rel.Edge) {
			continue
		}
		var pid string
		var item domain.Ref
		switch {
		case rel.To.Kind == "project":
			pid, item = rel.To.ID, rel.From
		case rel.From.Kind == "project":
			pid, item = rel.From.ID, rel.To
		default:
			continue
		}
		proj, ok := x.projects[pid]
		if !ok || item.Kind == "project" {
			continue
		}
		if seen[item] == nil {
			seen[item] = map[string]bool{}
		}
		if !seen[item][pid] {
			seen[item][pid] = true
			x.inProject[item] = append(x.inProject[item], proj)
		}
	}
	for ref := range x.inProject {
		sort.SliceStable(x.inProject[ref], func(i, j int) bool {
			return strings.ToLower(x.inProject[ref][i].Title()) < strings.ToLower(x.inProject[ref][j].Title())
		})
	}
}

func (x *projectIndex) lookup() domain.ProjectLookup {
	return domain.ProjectLookup{
		Project: func(id string) (domain.Record, bool) {
			p, ok := x.projects[id]
			return p, ok
		},
		Record: func(ref domain.Ref) (domain.Record, bool) {
			r, ok := x.records[ref]
			return r, ok
		},
		InProject: func(ref domain.Ref) []domain.Record {
			return x.inProject[ref]
		},
		TaskLinks: func(ref domain.Ref) []string {
			if x.taskLinks == nil {
				return nil
			}
			return x.taskLinks.of(ref)
		},
	}
}

func resolveKeyFor(rec domain.Record) projectResolveKey {
	return projectResolveKey{
		ref:       rec.Ref(),
		projectID: strings.TrimSpace(rec.StringProp("projectId")),
		parentID:  strings.TrimSpace(rec.StringProp("parentId")),
		taskID:    strings.TrimSpace(rec.StringProp("taskId")),
		paneID:    strings.TrimSpace(rec.StringProp("paneId")),
		worktree:  strings.TrimSpace(rec.StringProp("worktreeId")),
		repo:      strings.TrimSpace(rec.StringProp("repoId")),
	}
}

func (x *projectIndex) resolve(rec domain.Record) domain.ResolvedProject {
	key := resolveKeyFor(rec)
	if x.resolved != nil {
		if got, ok := x.resolved[key]; ok {
			return got
		}
	}
	res := domain.ResolveProject(rec, x.lookup())
	if x.resolved != nil {
		x.resolved[key] = res
	}
	return res
}

func (x *projectIndex) projectsFor(ref domain.Ref) []domain.Record {
	rec, ok := x.records[ref]
	if !ok {
		rec = domain.Record{Kind: ref.Kind, ID: ref.ID}
	}
	return domain.ResolveProjects(rec, x.lookup())
}

func (x *projectIndex) mark(rec domain.Record, pal render.Palette) page.ProjectMark {
	key := projectMarkKey{
		resolve:   resolveKeyFor(rec),
		palette:   pal.Name,
		noProject: pal.NoProject,
	}
	if x.marks != nil {
		if got, ok := x.marks[key]; ok {
			return got
		}
	}
	res := x.resolve(rec)
	var m page.ProjectMark
	if res.Assigned {
		colName := cmp.Or(strings.TrimSpace(res.Project.StringProp("color")), "cyan")
		m = page.ProjectMark{
			Title:     res.Project.Title(),
			Color:     pal.SemanticColor(colName),
			Inherited: res.Inherited,
			Assigned:  true,
		}
	} else {
		m = page.ProjectMark{
			Title:     noProjectLabel,
			Color:     pal.NoProject,
			Inherited: false,
			Assigned:  false,
		}
	}
	if x.marks != nil {
		x.marks[key] = m
	}
	return m
}

// belongsTo is whether rec is in the project. With keepUnassigned, what is in no project is too.
func (x *projectIndex) belongsTo(rec domain.Record, projectID string, keepUnassigned bool) bool {
	if projectID == "" {
		return true
	}
	projects := domain.ResolveProjects(rec, x.lookup())
	if len(projects) == 0 {
		return keepUnassigned && domain.RecordHasNoProject(rec, nil)
	}
	return slices.ContainsFunc(projects, func(p domain.Record) bool { return p.ID == projectID })
}
