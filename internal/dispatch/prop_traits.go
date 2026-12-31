package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

func (d *Dispatcher) schemaFor(ctx context.Context, kind string) domain.NounSchema {
	if d.store == nil || strings.TrimSpace(kind) == "" {
		return domain.NounSchema{}
	}
	rec, err := d.store.Get(ctx, domain.Ref{Kind: "noun", ID: kind})
	if err != nil {
		return domain.NounSchema{}
	}
	return rec.NounSchema()
}

func (d *Dispatcher) yankText(ctx context.Context, reg, label, text string, rec domain.Record) {
	if d.registers != nil {
		entry := domain.RegisterEntry{
			Kind:  domain.RegisterText,
			Text:  text,
			Label: cmp.Or(label, rec.Title()),
		}
		if !rec.Ref().IsZero() {
			cloned := rec.Clone()
			entry.Record = &cloned
		}
		d.storeRegister(ctx, reg, entry)
	}
	if reg != domain.RegBlackHole {
		copyClipboardAsync(text)
	}
}

func primaryRecordPlace(rec domain.Record, sc domain.NounSchema) (string, bool) {
	if places := sc.PathsOf(rec); len(places) > 0 {
		first := places[0]
		isDir := false
		if ps, ok := sc.PropertySpec(first.Prop); ok && (ps.Type == domain.PropDir || ps.ListOf == domain.ListOfFolders) {
			isDir = true
		} else if info, err := os.Stat(first.Path); err == nil {
			isDir = info.IsDir()
		}
		return first.Path, isDir
	}
	for _, prop := range []string{"path", "cwd"} {
		if p := domain.ResolveCwd(rec.StringProp(prop)); p != "" {
			isDir := prop == "cwd" || rec.Kind == "dir"
			if !isDir {
				if info, err := os.Stat(p); err == nil {
					isDir = info.IsDir()
				}
			}
			return p, isDir
		}
	}
	return "", false
}

func recordDirPlace(rec domain.Record, sc domain.NounSchema) string {
	if cwd := domain.ResolveCwd(rec.StringProp("cwd")); cwd != "" {
		return cwd
	}
	for _, rp := range sc.PathsOf(rec) {
		if ps, ok := sc.PropertySpec(rp.Prop); ok && (ps.Type == domain.PropDir || ps.ListOf == domain.ListOfFolders) {
			return rp.Path
		}
	}
	if p, isDir := primaryRecordPlace(rec, sc); p != "" {
		if isDir {
			return p
		}
		return filepath.Dir(p)
	}
	return ""
}

func recordCommandText(rec domain.Record, sc domain.NounSchema) string {
	for _, ps := range sc.Properties {
		if ps.Type == domain.PropCommand {
			if v := strings.TrimSpace(rec.StringProp(ps.Name)); v != "" {
				return v
			}
		}
	}
	return strings.TrimSpace(rec.StringProp("command"))
}

func (d *Dispatcher) loadPropTraitTarget(ctx context.Context, args map[string]any, allowVirtualPath bool) (domain.Record, domain.NounSchema, error) {
	kind := strings.TrimSpace(strArg(args, "kind"))
	id := strings.TrimSpace(strArg(args, "id"))
	if kind == "" || id == "" {
		if allowVirtualPath {
			if p := domain.ResolveCwd(strArg(args, "path")); p != "" {
				return domain.Record{Kind: cmp.Or(kind, "file"), ID: id, Props: map[string]any{"path": p}}, d.schemaFor(ctx, kind), nil
			}
		}
		return domain.Record{}, domain.NounSchema{}, errors.New("kind and id are required")
	}
	rec, err := d.store.Get(ctx, domain.Ref{Kind: kind, ID: id})
	if err != nil {
		if allowVirtualPath {
			if p := domain.ResolveCwd(strArg(args, "path")); p != "" {
				return domain.Record{Kind: kind, ID: id, Props: map[string]any{"path": p}}, d.schemaFor(ctx, kind), nil
			}
		}
		return domain.Record{}, domain.NounSchema{}, err
	}
	return rec, d.schemaFor(ctx, rec.Kind), nil
}

func (d *Dispatcher) dispatchPropTraitAction(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	switch actionID {
	case "place.copy_path", "place.copy_dirname", "place.open", "place.reveal":
		rec, sc, err := d.loadPropTraitTarget(ctx, args, true)
		if err != nil {
			return Result{}, err
		}
		path, isDir := primaryRecordPlace(rec, sc)
		if override := domain.ResolveCwd(strArg(args, "path")); override != "" && path == "" {
			path = override
			if info, statErr := os.Stat(path); statErr == nil {
				isDir = info.IsDir()
			}
		}
		if path == "" {
			return Result{}, fmt.Errorf("%s has no filesystem path", rec.Ref())
		}
		reg := strArg(args, "register")
		switch actionID {
		case "place.copy_path":
			d.yankText(ctx, reg, "path", path, rec)
			return Result{ActionID: actionID, Message: "Copied path: " + path, Done: path}, nil
		case "place.copy_dirname":
			dir := path
			if !isDir {
				dir = filepath.Dir(path)
			}
			d.yankText(ctx, reg, "dirname", dir, rec)
			return Result{ActionID: actionID, Message: "Copied dirname: " + dir, Done: dir}, nil
		case "place.open":
			openOSAsync(path)
			return Result{ActionID: actionID, Message: "Opened in OS: " + path, Done: path}, nil
		case "place.reveal":
			revealExternalAsync(path)
			return Result{ActionID: actionID, Message: "Revealed in OS: " + path, Done: path}, nil
		}

	case "cwd.open_pane":
		rec, sc, err := d.loadPropTraitTarget(ctx, args, false)
		if err != nil {
			return Result{}, err
		}
		dir := recordDirPlace(rec, sc)
		if dir == "" {
			return Result{}, fmt.Errorf("%s has no working directory", rec.Ref())
		}
		title := cmp.Or(rec.Title(), filepath.Base(dir))
		if boolArg(args, "shell", false) {
			runArgs := map[string]any{"cwd": dir, "title": title}
			for _, k := range []string{"taskId", "projectId"} {
				if v := strings.TrimSpace(rec.StringProp(k)); v != "" {
					runArgs[k] = v
				}
			}
			res, err := d.Execute(ctx, "pane.run_shell", runArgs)
			res.ActionID = actionID
			if err == nil && res.UIEffect == "" {
				res.UIEffect = "focus_agents"
			}
			return res, err
		}
		spawnArgs := map[string]any{"cwd": dir, "title": title}
		copyNonEmptyArgs(spawnArgs, args, "harness", "prompt")
		for _, k := range []string{"taskId", "projectId"} {
			if v := strings.TrimSpace(rec.StringProp(k)); v != "" {
				spawnArgs[k] = v
			}
		}
		if rec.Kind == "task" {
			spawnArgs["taskId"] = rec.ID
		} else if rec.Kind == "project" {
			spawnArgs["projectId"] = rec.ID
		}
		res, err := d.Execute(ctx, "pane.spawn", spawnArgs)
		res.ActionID = actionID
		if err == nil && res.UIEffect == "" {
			res.UIEffect = "focus_agents"
		}
		return res, err

	case "branch.copy":
		rec, _, err := d.loadPropTraitTarget(ctx, args, false)
		if err != nil {
			return Result{}, err
		}
		branch := strings.TrimSpace(rec.StringProp("branch"))
		if branch == "" {
			return Result{}, fmt.Errorf("%s has no branch", rec.Ref())
		}
		d.yankText(ctx, strArg(args, "register"), "branch", branch, rec)
		return Result{ActionID: actionID, Message: "Copied branch: " + branch, Done: branch}, nil

	case "commit.copy_sha":
		rec, _, err := d.loadPropTraitTarget(ctx, args, false)
		if err != nil {
			return Result{}, err
		}
		sha := cmp.Or(strings.TrimSpace(rec.StringProp("commit")), strings.TrimSpace(rec.StringProp("headCommit")))
		if sha == "" {
			return Result{}, fmt.Errorf("%s has no commit SHA", rec.Ref())
		}
		d.yankText(ctx, strArg(args, "register"), "commit", sha, rec)
		return Result{ActionID: actionID, Message: "Copied commit: " + sha, Done: sha}, nil

	case "cmd.copy":
		rec, sc, err := d.loadPropTraitTarget(ctx, args, false)
		if err != nil {
			return Result{}, err
		}
		cmdText := recordCommandText(rec, sc)
		if cmdText == "" {
			return Result{}, fmt.Errorf("%s has no command", rec.Ref())
		}
		d.yankText(ctx, strArg(args, "register"), "command", cmdText, rec)
		return Result{ActionID: actionID, Message: "Copied command: " + cmdText, Done: cmdText}, nil

	case "cmd.run_in_pane":
		rec, sc, err := d.loadPropTraitTarget(ctx, args, false)
		if err != nil {
			return Result{}, err
		}
		cmdText := recordCommandText(rec, sc)
		if cmdText == "" {
			return Result{}, fmt.Errorf("%s has no command", rec.Ref())
		}
		runArgs := map[string]any{"command": cmdText, "title": cmp.Or(rec.Title(), cmdText)}
		if cwd := cmp.Or(domain.ResolveCwd(strArg(args, "cwd")), recordDirPlace(rec, sc)); cwd != "" {
			runArgs["cwd"] = cwd
		}
		for _, k := range []string{"taskId", "projectId"} {
			if v := strings.TrimSpace(rec.StringProp(k)); v != "" {
				runArgs[k] = v
			}
		}
		if runArgs["projectId"] == nil {
			if pids := d.projectsOfRecord(ctx, rec.Ref()); len(pids) > 0 {
				runArgs["projectId"] = pids[0]
			}
		}
		res, err := d.Execute(ctx, "pane.run_shell", runArgs)
		res.ActionID = actionID
		if err == nil && res.UIEffect == "" {
			res.UIEffect = "focus_agents"
		}
		return res, err

	case "pane_ref.open":
		rec, _, err := d.loadPropTraitTarget(ctx, args, false)
		if err != nil {
			return Result{}, err
		}
		paneID := strings.TrimSpace(rec.StringProp("paneId"))
		if paneID == "" {
			return Result{}, fmt.Errorf("%s has no paneId", rec.Ref())
		}
		return Result{
			ActionID: actionID,
			Message:  "Focused pane -> " + paneID,
			Done:     paneID,
			UIEffect: "pane.jump",
			Meta:     map[string]any{"paneId": paneID},
		}, nil
	}
	return Result{}, fmt.Errorf("unknown prop-trait action %q", actionID)
}
