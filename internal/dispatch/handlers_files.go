package dispatch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

func (d *Dispatcher) dispatchFileAction(ctx context.Context, actionID string, args map[string]any) (Result, bool, error) {
	kind, verb, ok := strings.Cut(actionID, ".")
	if !ok || (kind != "file" && kind != "dir") {
		return Result{}, false, nil
	}
	switch verb {
	case "track":
		rawPath := strArg(args, "path")
		if rawPath == "" {
			return Result{}, true, errors.New("path is required")
		}
		_, hasMarked := args["marked"]
		marked := boolArg(args, "marked", false)
		rec, err := d.trackFSPath(ctx, kind, rawPath, hasMarked, marked, strArg(args, "projectId"), strArg(args, "description"))
		if err != nil {
			return Result{}, true, err
		}
		label := "Tracked"
		if hasMarked {
			if marked {
				label = "Marked & tracked"
			} else {
				label = "Unmarked"
			}
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%s %s %s", label, rec.Kind, rec.StringProp("basename")), Done: rec}, true, nil

	case "open_mabuchii":
		fullPath, rec, err := d.resolveFSPath(ctx, kind, args)
		if err != nil {
			return Result{}, true, err
		}
		if rec.Ref().IsZero() {
			info, statErr := os.Stat(fullPath)
			if statErr != nil {
				return Result{}, true, statErr
			}
			rec = domain.BuildFSRecord(fullPath, kind == "dir", info, nil)
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Opened %s in Mabuchii: %s", rec.Kind, rec.StringProp("basename")), Done: rec, UIEffect: "record.show"}, true, nil

	case "open_files":
		if kind != "dir" {
			return Result{}, false, nil
		}
		fullPath, existing, err := d.resolveFSPath(ctx, "dir", args)
		if err != nil {
			return Result{}, true, err
		}
		var data any = fullPath
		if !existing.Ref().IsZero() {
			data = existing
		}
		return Result{ActionID: actionID, Message: "Opened in Files: " + fullPath, Done: data, UIEffect: "files.open_dir", Meta: map[string]any{"path": fullPath}}, true, nil

	case "open_os", "reveal", "copy_path", "copy_dirname", "copy_basename":
		fullPath, _, err := d.resolveFSPath(ctx, kind, args)
		if err != nil {
			return Result{}, true, err
		}
		_, dirName, baseName, _ := domain.FSPathParts(fullPath, kind == "dir")
		val, prefix := fullPath, "Copied path: "
		switch verb {
		case "open_os":
			openOSAsync(fullPath)
			prefix = "Opened in OS: "
		case "reveal":
			revealExternalAsync(fullPath)
			prefix = "Revealed in OS: "
		case "copy_path":
			copyClipboardAsync(fullPath)
		case "copy_dirname":
			val, prefix = dirName, "Copied dirname: "
			copyClipboardAsync(val)
		case "copy_basename":
			val, prefix = baseName, "Copied basename: "
			copyClipboardAsync(val)
		}
		return Result{ActionID: actionID, Message: prefix + val, Done: val}, true, nil
	}
	return Result{}, false, nil
}

func (d *Dispatcher) resolveFSPath(ctx context.Context, kind string, args map[string]any) (string, domain.Record, error) {
	if id := strArg(args, "id"); id != "" {
		lookupKind := kind
		if k := strArg(args, "kind"); k != "" {
			lookupKind = k
		}
		if rec, err := d.store.Get(ctx, domain.Ref{Kind: lookupKind, ID: id}); err == nil {
			p := domain.CleanFSPath(rec.StringProp("path"))
			if p == "" {
				p = domain.CleanFSPath(strArg(args, "path"))
			}
			if p == "" {
				return "", rec, fmt.Errorf("%s:%s has no path", lookupKind, id)
			}
			return p, rec, nil
		}
	}
	rawPath := domain.CleanFSPath(strArg(args, "path"))
	if rawPath == "" {
		return "", domain.Record{}, errors.New("id or path is required")
	}
	recID := domain.FileRecordID(rawPath)
	if kind == "dir" {
		recID = domain.DirRecordID(rawPath)
	}
	if rec, err := d.store.Get(ctx, domain.Ref{Kind: kind, ID: recID}); err == nil {
		return rawPath, rec, nil
	}
	return rawPath, domain.Record{}, nil
}

func (d *Dispatcher) trackFSPath(ctx context.Context, kind, rawPath string, hasMarked, marked bool, projectID, desc string) (domain.Record, error) {
	cleanPath := domain.CleanFSPath(rawPath)
	if cleanPath == "" {
		return domain.Record{}, errors.New("path is required")
	}
	info, statErr := os.Stat(cleanPath)
	isDir := kind == "dir"
	if statErr == nil {
		isDir = info.IsDir()
		kind = "file"
		if isDir {
			kind = "dir"
		}
	}
	id := domain.FileRecordID(cleanPath)
	if isDir {
		id = domain.DirRecordID(cleanPath)
	}
	props := domain.FSRecordProps(cleanPath, isDir, info)
	if existing, err := d.store.Get(ctx, domain.Ref{Kind: kind, ID: id}); err == nil {
		if t := strings.TrimSpace(existing.StringProp("title")); t != "" {
			props["title"] = t
		}
		if d0 := strings.TrimSpace(existing.StringProp("description")); d0 != "" && desc == "" {
			desc = d0
		}
		if p0 := strings.TrimSpace(existing.StringProp("projectId")); p0 != "" && projectID == "" {
			projectID = p0
		}
		if !hasMarked {
			props["marked"] = existing.BoolProp("marked")
		}
	}
	if hasMarked {
		props["marked"] = marked
	} else if _, has := props["marked"]; !has {
		props["marked"] = false
	}
	if !hasMarked || marked {
		props["tracked"] = true
	}
	if desc != "" {
		props["description"] = desc
	}
	if projectID != "" {
		props["projectId"] = projectID
	}

	var parentDirRef domain.Ref
	if !isDir {
		if parentRec, err := d.store.Get(ctx, domain.Ref{Kind: "dir", ID: domain.DirRecordID(filepath.Dir(cleanPath))}); err == nil {
			props["dirId"] = parentRec.ID
			parentDirRef = parentRec.Ref()
			if projectID == "" {
				if pid := strings.TrimSpace(parentRec.StringProp("projectId")); pid != "" {
					projectID = pid
					props["projectId"] = pid
				}
			}
		}
	}
	rec, err := d.store.Upsert(ctx, kind, id, props)
	if err != nil {
		return domain.Record{}, err
	}
	if !parentDirRef.IsZero() {
		_, _ = d.store.Relate(ctx, rec.Ref(), "in_dir", parentDirRef, nil)
	}
	if projectID != "" {
		if proj, err := d.store.Get(ctx, domain.Ref{Kind: "project", ID: projectID}); err == nil {
			_, _ = d.store.Relate(ctx, rec.Ref(), EdgeInProject, proj.Ref(), nil)
		}
	}
	return rec, nil
}
