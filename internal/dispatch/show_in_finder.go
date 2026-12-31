package dispatch

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// openerWait is how long an opener has to say what went wrong. Some of them keep running.
const openerWait = time.Second

func (d *Dispatcher) showInFinder(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	path, err := d.placeToShow(ctx, args)
	if err != nil {
		return Result{}, err
	}
	there, err := domain.OnDisk(path)
	if err != nil {
		return Result{}, err
	}
	if !there {
		return Result{}, fmt.Errorf("%s is gone: nothing is there on the disk", domain.ShortCwd(path))
	}
	did, err := openPlace(runtime.GOOS, path)
	if err != nil {
		return Result{}, err
	}
	if !d.ownersHand(ctx) {
		who, _ := d.sender(ctx)
		d.tellOwner(who + ": " + did)
	}
	return Result{ActionID: actionID, Message: did, Done: map[string]any{"path": path}}, nil
}

// tellOwner shows a line in the open windows, if the daemon knows of one.
func (d *Dispatcher) tellOwner(text string) {
	if post, ok := d.mux.(interface{ SendNotice(string) error }); ok {
		_ = post.SendNotice(strings.Join(strings.Fields(cleanText(text)), " "))
	}
}

// placeToShow is the full path that the arguments ask for.
func (d *Dispatcher) placeToShow(ctx context.Context, args map[string]any) (string, error) {
	kind, id := strArg(args, "kind"), strArg(args, "id")
	path, prop := domain.ResolveCwd(strArg(args, "path")), strArg(args, "property")
	if kind == "" || id == "" {
		if path == "" {
			return "", errors.New("say what to show: a record (kind and id) or a path")
		}
		return filepath.Abs(path)
	}
	if filepath.IsAbs(path) {
		return filepath.Clean(path), nil
	}
	rec, err := d.store.Get(ctx, domain.Ref{Kind: kind, ID: id})
	if err != nil {
		return "", err
	}
	kinds, err := d.nounKinds(ctx)
	if err != nil {
		return "", err
	}
	if path != "" {
		return d.wholePath(ctx, kinds, []domain.Record{rec}, path)
	}
	for _, place := range kinds[kind].PathsOf(rec) {
		if prop != "" && place.Prop != prop {
			continue
		}
		if filepath.IsAbs(place.Path) {
			return filepath.Clean(place.Path), nil
		}
		return d.wholePath(ctx, kinds, d.belongsTo(ctx, kinds, rec), place.Path)
	}
	name := kind + " " + cmp.Or(rec.Title(), id)
	if prop != "" {
		return "", fmt.Errorf("%s has no place on the disk in %s", name, prop)
	}
	return "", fmt.Errorf("%s has no place on the disk", name)
}

func (d *Dispatcher) nounKinds(ctx context.Context) (map[string]domain.NounSchema, error) {
	schemas, err := d.store.NounSchemas(ctx)
	kinds := make(map[string]domain.NounSchema, len(schemas))
	for _, sc := range schemas {
		kinds[sc.Kind] = sc
	}
	return kinds, err
}

// wholePath finds a relative path in the folders of these records, or else of the records that
// they belong to.
func (d *Dispatcher) wholePath(ctx context.Context, kinds map[string]domain.NounSchema, near []domain.Record, path string) (string, error) {
	for range 2 {
		var next []domain.Record
		for _, rec := range near {
			for _, place := range kinds[rec.Kind].PathsOf(rec) {
				if !filepath.IsAbs(place.Path) {
					continue
				}
				whole := filepath.Join(place.Path, path)
				if there, _ := domain.OnDisk(whole); there {
					return whole, nil
				}
			}
			next = append(next, d.belongsTo(ctx, kinds, rec)...)
		}
		near = next
	}
	return "", fmt.Errorf("%s is not in a folder that Mabuchii knows for this record", path)
}

// belongsTo are the records that the references of a record name, in the order of its noun.
func (d *Dispatcher) belongsTo(ctx context.Context, kinds map[string]domain.NounSchema, rec domain.Record) []domain.Record {
	var out []domain.Record
	for _, p := range kinds[rec.Kind].Properties {
		if p.Type != domain.PropRef || p.TargetKind == "" || rec.StringProp(p.Name) == "" {
			continue
		}
		if to, err := d.store.Get(ctx, domain.Ref{Kind: p.TargetKind, ID: rec.StringProp(p.Name)}); err == nil {
			out = append(out, to)
		}
	}
	return out
}

// openPlace shows a full path in the file window of the computer and says what it did. There is
// no shell in between, and a full path never looks like an option.
func openPlace(goos, path string) (string, error) {
	did, name, args := "Shown in Finder: "+domain.ShortCwd(path), "open", []string{"-R", path}
	switch goos {
	case "darwin":
	case "linux":
		if info, err := os.Stat(path); err != nil || !info.IsDir() {
			path = filepath.Dir(path)
		}
		did, name, args = "Opened the folder "+domain.ShortCwd(path), "xdg-open", []string{path}
	default:
		return "", fmt.Errorf("Mabuchii cannot show a file on %s", goos)
	}
	if noExec() {
		return did, nil
	}
	if _, err := exec.LookPath(name); err != nil {
		return "", fmt.Errorf("%s is not on this computer, so the folder cannot be opened", name)
	}
	var said bytes.Buffer
	cmd := exec.Command(name, args...)
	cmd.Stderr = &said
	if err := cmd.Start(); err != nil {
		return "", err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			return "", fmt.Errorf("%s could not show it: %s", name, cmp.Or(strings.TrimSpace(said.String()), err.Error()))
		}
	case <-time.After(openerWait):
	}
	return did, nil
}
