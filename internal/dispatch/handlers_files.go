package dispatch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"bright/internal/domain"
)

func (d *Dispatcher) dispatchFileAction(ctx context.Context, actionID string, args map[string]any) (Result, bool, error) {
	switch actionID {
	case "file.track", "dir.track":
		kind := "file"
		if actionID == "dir.track" {
			kind = "dir"
		}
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
		verb := "Tracked"
		if hasMarked {
			if marked {
				verb = "Marked & tracked"
			} else {
				verb = "Unmarked"
			}
		}
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("%s %s %s", verb, rec.Kind, rec.StringProp("basename")),
			Done:     rec,
		}, true, nil

	case "file.open_bright", "dir.open_bright":
		kind := "file"
		if actionID == "dir.open_bright" {
			kind = "dir"
		}
		fullPath, existing, err := d.resolveFSPath(ctx, kind, args)
		if err != nil {
			return Result{}, true, err
		}
		rec := existing
		if rec.Ref().IsZero() {
			info, statErr := os.Stat(fullPath)
			if statErr != nil {
				return Result{}, true, statErr
			}
			rec = domain.BuildFSRecord(fullPath, kind == "dir", info, nil)
		}
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("Opened %s in Bright: %s", rec.Kind, rec.StringProp("basename")),
			Done:     rec,
			UIEffect: "record.show",
		}, true, nil

	case "dir.open_files":
		fullPath, existing, err := d.resolveFSPath(ctx, "dir", args)
		if err != nil {
			return Result{}, true, err
		}
		data := any(fullPath)
		if !existing.Ref().IsZero() {
			data = existing
		}
		return Result{
			ActionID: actionID,
			Message:  "Opened in Files: " + fullPath,
			Done:     data,
			UIEffect: "files.open_dir",
			Meta:     map[string]any{"path": fullPath},
		}, true, nil

	case "file.open_os", "dir.open_os":
		kind := "file"
		if actionID == "dir.open_os" {
			kind = "dir"
		}
		fullPath, _, err := d.resolveFSPath(ctx, kind, args)
		if err != nil {
			return Result{}, true, err
		}
		openOSAsync(fullPath)
		return Result{
			ActionID: actionID,
			Message:  "Opened in OS: " + fullPath,
			Done:     fullPath,
		}, true, nil

	case "file.reveal", "dir.reveal":
		kind := "file"
		if actionID == "dir.reveal" {
			kind = "dir"
		}
		fullPath, _, err := d.resolveFSPath(ctx, kind, args)
		if err != nil {
			return Result{}, true, err
		}
		revealExternalAsync(fullPath)
		return Result{
			ActionID: actionID,
			Message:  "Revealed in OS: " + fullPath,
			Done:     fullPath,
		}, true, nil

	case "file.copy_path", "dir.copy_path":
		kind := "file"
		if actionID == "dir.copy_path" {
			kind = "dir"
		}
		fullPath, _, err := d.resolveFSPath(ctx, kind, args)
		if err != nil {
			return Result{}, true, err
		}
		copyClipboardAsync(fullPath)
		return Result{
			ActionID: actionID,
			Message:  "Copied path: " + fullPath,
			Done:     fullPath,
		}, true, nil

	case "file.copy_dirname", "dir.copy_dirname":
		kind := "file"
		if actionID == "dir.copy_dirname" {
			kind = "dir"
		}
		fullPath, _, err := d.resolveFSPath(ctx, kind, args)
		if err != nil {
			return Result{}, true, err
		}
		_, dirName, _, _ := domain.FSPathParts(fullPath, kind == "dir")
		copyClipboardAsync(dirName)
		return Result{
			ActionID: actionID,
			Message:  "Copied dirname: " + dirName,
			Done:     dirName,
		}, true, nil

	case "file.copy_basename", "dir.copy_basename":
		kind := "file"
		if actionID == "dir.copy_basename" {
			kind = "dir"
		}
		fullPath, _, err := d.resolveFSPath(ctx, kind, args)
		if err != nil {
			return Result{}, true, err
		}
		_, _, baseName, _ := domain.FSPathParts(fullPath, kind == "dir")
		copyClipboardAsync(baseName)
		return Result{
			ActionID: actionID,
			Message:  "Copied basename: " + baseName,
			Done:     baseName,
		}, true, nil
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
	var recID string
	if kind == "dir" {
		recID = domain.DirRecordID(rawPath)
	} else {
		recID = domain.FileRecordID(rawPath)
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
		if isDir {
			kind = "dir"
		} else {
			kind = "file"
		}
	}
	id := domain.FileRecordID(cleanPath)
	if isDir {
		id = domain.DirRecordID(cleanPath)
	}

	props := domain.FSRecordProps(cleanPath, isDir, info)
	existing, getErr := d.store.Get(ctx, domain.Ref{Kind: kind, ID: id})
	if getErr == nil {
		if existingTitle := strings.TrimSpace(existing.StringProp("title")); existingTitle != "" {
			props["title"] = existingTitle
		}
		if existingDesc := strings.TrimSpace(existing.StringProp("description")); existingDesc != "" && desc == "" {
			desc = existingDesc
		}
		if existingProj := strings.TrimSpace(existing.StringProp("projectId")); existingProj != "" && projectID == "" {
			projectID = existingProj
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
	if desc != "" {
		props["description"] = desc
	}
	if projectID != "" {
		props["projectId"] = projectID
	}

	// Link tracked files to their tracked parent directory when one exists.
	var parentDirRef domain.Ref
	if !isDir {
		parentPath := filepath.Dir(cleanPath)
		parentID := domain.DirRecordID(parentPath)
		if parentRec, err := d.store.Get(ctx, domain.Ref{Kind: "dir", ID: parentID}); err == nil {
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
