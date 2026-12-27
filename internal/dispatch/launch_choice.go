package dispatch

import (
	"cmp"
	"context"
	"errors"
	"path/filepath"
	"strings"

	"bright/internal/domain"
	"bright/internal/store"
)

// withoutProject starts a pane in no project. Without it, a pane without a projectId takes the
// project of its task, its lane or its parent, or else the active one.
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

// createRecord files a folder under the ID of its path, where projects and launches look for
// it. A folder that is known already gets what was filled in and keeps the rest.
func (d *Dispatcher) createRecord(ctx context.Context, kind, id string, props map[string]any) (domain.Record, error) {
	path := strings.TrimSpace(domain.FormatValue(props["path"]))
	if kind != "dir" || id != "" || path == "" {
		return d.store.Create(ctx, kind, id, props)
	}
	path = filepath.Clean(domain.ResolveCwd(path))
	id = "dir-" + shortIDHash(path)
	_, dirName, baseName, _ := domain.FSPathParts(path, true)
	props["path"], props["dirname"], props["basename"] = path, dirName, baseName
	_, err := d.store.Get(ctx, domain.Ref{Kind: kind, ID: id})
	if errors.Is(err, store.ErrNotFound) {
		if strings.TrimSpace(domain.FormatValue(props["title"])) == "" {
			props["title"] = cmp.Or(baseName, path)
		}
		return d.store.Create(ctx, kind, id, props)
	}
	if err != nil {
		return domain.Record{}, err
	}
	var schema domain.NounSchema
	if noun, err := d.store.Get(ctx, domain.Ref{Kind: "noun", ID: kind}); err == nil {
		schema = noun.NounSchema()
	}
	for name, v := range props {
		text := strings.TrimSpace(domain.FormatValue(v))
		spec, known := schema.PropertySpec(name)
		if text == "" || known && spec.Default != nil && text == domain.FormatValue(spec.Default) {
			delete(props, name)
		}
	}
	return d.store.Patch(ctx, domain.Ref{Kind: kind, ID: id}, props)
}
