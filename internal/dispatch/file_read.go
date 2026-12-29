package dispatch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/view"
)

// readFile finds the file of a record or a path. The window that asked opens it to read.
func (d *Dispatcher) readFile(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	path, err := d.fileToRead(ctx, args)
	if err != nil {
		return Result{}, err
	}
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return Result{}, fmt.Errorf("%s is gone: nothing is there on the disk", domain.ShortCwd(path))
	}
	if err != nil {
		return Result{}, err
	}
	format, size := "folder", ""
	if !info.IsDir() {
		format, size = view.FormatOf(path), " · "+domain.FormatFileSize(info.Size())
	}
	return Result{
		ActionID: actionID,
		Message:  fmt.Sprintf("%s · %s%s", domain.ShortCwd(path), format, size),
		Done:     map[string]any{"path": path, "format": format, "sizeBytes": info.Size()},
		UIEffect: actionID,
		Meta:     map[string]any{"path": path},
	}, nil
}

// fileToRead is the first place of a record that is a file, or else its first place.
func (d *Dispatcher) fileToRead(ctx context.Context, args map[string]any) (string, error) {
	kind, id := strArg(args, "kind"), strArg(args, "id")
	if kind != "" && id != "" && strArg(args, "path") == "" && strArg(args, "property") == "" {
		rec, err := d.store.Get(ctx, domain.Ref{Kind: kind, ID: id})
		if err != nil {
			return "", err
		}
		kinds, err := d.nounKinds(ctx)
		if err != nil {
			return "", err
		}
		for _, place := range kinds[kind].PathsOf(rec) {
			if info, err := os.Stat(place.Path); err == nil && filepath.IsAbs(place.Path) && info.Mode().IsRegular() {
				return filepath.Clean(place.Path), nil
			}
		}
	}
	return d.placeToShow(ctx, args)
}
