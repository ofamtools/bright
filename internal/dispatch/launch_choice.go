package dispatch

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// withoutProject starts a pane, or creates a record, in no project. Without it, one without a
// projectId takes the project of its task, its lane or its parent, or else the active one.
const withoutProject = "withoutProject"

// launchHarness is the program to start: the one that was asked for, that of the chosen
// profile, the fallback, or the default.
func (d *Dispatcher) launchHarness(ctx context.Context, args map[string]any, fallback string) string {
	if h := strArg(args, "harness"); h != "" {
		return h
	}
	if id := strArg(args, "profileId"); id != "" {
		if prof, err := d.store.Get(ctx, domain.Ref{Kind: "profile", ID: id}); err == nil && prof.StringProp("harness") != "" {
			return prof.StringProp("harness")
		}
	}
	return cmp.Or(fallback, d.store.DefaultHarness(ctx))
}

// passLaunchChoice hands what was chosen for a new pane on to pane.spawn.
func passLaunchChoice(spawn, args map[string]any) {
	for _, name := range []string{"profileId", "model", "projectId", "cwd"} {
		if v := strArg(args, name); v != "" {
			spawn[name] = v
		}
	}
	if boolArg(args, withoutProject, false) {
		spawn[withoutProject] = true
	}
}

// createRecord files a new folder under the ID of its path, where projects and launches look for
// it. A folder that is known already comes back as it is, and known says so.
func (d *Dispatcher) createRecord(ctx context.Context, kind, id string, props map[string]any) (rec domain.Record, known bool, err error) {
	path := domain.CleanFSPath(domain.FormatValue(props["path"]))
	if kind != "dir" || id != "" || path == "" {
		rec, err = d.store.Create(ctx, kind, id, props)
		return rec, false, err
	}
	id = domain.DirRecordID(path)
	dirs, err := d.store.List(ctx, domain.Query{Kind: kind, IncludeArchived: true})
	if err != nil {
		return domain.Record{}, false, err
	}
	for _, dir := range dirs {
		if domain.CleanFSPath(dir.StringProp("path")) == path && (!known || dir.ID == id) {
			rec, known = dir, true
		}
	}
	if known {
		return rec, true, nil
	}
	if slices.ContainsFunc(dirs, func(dir domain.Record) bool { return dir.ID == id }) {
		id = "" // that folder has another path by now
	}
	_, dirName, baseName, _ := domain.FSPathParts(path, true)
	props["path"], props["dirname"], props["basename"] = path, dirName, baseName
	if strings.TrimSpace(domain.FormatValue(props["title"])) == "" {
		props["title"] = cmp.Or(baseName, path)
	}
	rec, err = d.store.Create(ctx, kind, id, props)
	return rec, false, err
}

// reuseFolder puts a known folder in the projects that were named and changes nothing on it.
func (d *Dispatcher) reuseFolder(ctx context.Context, dir domain.Record, projects []string) (Result, error) {
	path := domain.CleanFSPath(dir.StringProp("path"))
	for _, name := range projects {
		if strings.TrimSpace(name) == "" {
			continue
		}
		proj, err := d.ensureProjectRecord(ctx, name)
		if err != nil {
			return Result{}, err
		}
		if err := d.listFolderInProject(ctx, proj, dir.Ref(), path, false); err != nil {
			return Result{}, err
		}
	}
	return Result{
		ActionID: "record.create",
		Message:  "This folder is there already and keeps its details: " + path,
		Done:     dir,
	}, nil
}
