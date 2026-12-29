package gittrack

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// projectsOf are the IDs of the projects a record is linked to.
func (r *Reconciler) projectsOf(ctx context.Context, ref domain.Ref) []string {
	var ids []string
	rels, _ := r.store.Related(ctx, ref, "")
	for _, rel := range rels {
		if rel.From == ref && rel.To.Kind == "project" && !slices.Contains(ids, rel.To.ID) {
			ids = append(ids, rel.To.ID)
		}
	}
	return ids
}

// linkWorktreeProjects puts a worktree in its repo's projects, once.
func (l *linker) linkWorktreeProjects(ctx context.Context, wt domain.Record) {
	if len(l.rec.projectsOf(ctx, wt.Ref())) > 0 {
		return
	}
	for _, id := range l.rec.projectsOf(ctx, l.repo.Ref()) {
		l.link(ctx, wt.Ref(), EdgeInProject, domain.Ref{Kind: "project", ID: id})
	}
}

// linkRepoProjects links the repo to every project that has its folder. With no project at all,
// it makes one named after the repo.
func (l *linker) linkRepoProjects(ctx context.Context, create bool, list []checkout) error {
	st, path := l.store, l.repo.StringProp("path")
	projects, err := st.List(ctx, domain.Query{Kind: "project"})
	if err != nil {
		return err
	}
	home, _ := os.UserHomeDir()
	home = canonical(home)
	holds := func(dir string) bool {
		if dir = canonical(domain.ResolveCwd(strings.TrimSpace(dir))); !filepath.IsAbs(dir) || within(home, dir) {
			return false // a project on the whole home folder does not own every repo in it
		}
		return within(path, dir) || slices.ContainsFunc(list, func(c checkout) bool { return within(dir, c.path) })
	}
	for _, p := range projects {
		if slices.ContainsFunc(projectFolders(p), holds) {
			l.link(ctx, l.repo.Ref(), EdgeInProject, p.Ref())
		}
	}
	if !create || len(l.rec.projectsOf(ctx, l.repo.Ref())) > 0 {
		return nil
	}
	return l.createProject(ctx, projects, path)
}

func projectFolders(p domain.Record) []string {
	return append(domain.Strings(p.Props["dirs"]), p.StringProp("cwd"))
}

func (l *linker) createProject(ctx context.Context, projects []domain.Record, path string) error {
	st := l.store
	name := filepath.Base(path)
	folders := map[string]any{"cwd": path, "dirs": []string{path}}
	same := func(title string) int {
		return slices.IndexFunc(projects, func(p domain.Record) bool { return strings.EqualFold(p.Title(), title) })
	}
	if i := same(name); i >= 0 {
		if !slices.ContainsFunc(projectFolders(projects[i]), func(d string) bool { return d != "" }) {
			// A project of this name that has no folder yet is the one that was meant.
			if _, err := st.Patch(ctx, projects[i].Ref(), folders); err != nil {
				return err
			}
			l.link(ctx, l.repo.Ref(), EdgeInProject, projects[i].Ref())
			return nil
		}
		name += " (" + filepath.Base(filepath.Dir(path)) + ")"
	}
	folders["title"], folders["icon"], folders["status"] = name, "◈", "active"
	id := domain.ProjectSlugID(name)
	if _, err := st.Get(ctx, domain.Ref{Kind: "project", ID: id}); err == nil {
		id = "" // taken by a project with another title
	} else if deleted, err := st.WasDeleted(ctx, domain.Ref{Kind: "project", ID: id}); err != nil || deleted {
		return err // the user deleted this project: do not make it again
	}
	rec, err := st.Create(ctx, "project", id, folders)
	if err != nil {
		return err
	}
	l.added++
	l.link(ctx, l.repo.Ref(), EdgeInProject, rec.Ref())
	return nil
}
