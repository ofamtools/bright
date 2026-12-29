package dispatch

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/domain"
)

// dispatchChange runs the actions of the What's new entries.
func (d *Dispatcher) dispatchChange(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	if actionID == "change.check" {
		return checkChanges(actionID, strArg(args, "version"), buildinfo.Changelog())
	}
	if d.store == nil {
		return Result{}, fmt.Errorf("%s: store is nil", actionID)
	}
	return d.markChange(ctx, actionID, args)
}

// checkChanges names the changes of a version that nobody can try from their text alone.
func checkChanges(actionID, version string, log []buildinfo.ChangelogEntry) (Result, error) {
	if len(log) == 0 {
		return Result{}, fmt.Errorf("the changelog is empty")
	}
	at := 0
	if version != "" {
		at = slices.IndexFunc(log, func(e buildinfo.ChangelogEntry) bool { return e.Version == version })
		if at < 0 {
			return Result{}, fmt.Errorf("the changelog has no version %s", version)
		}
	}
	entry := log[at]
	missing := entry.WithoutSteps()
	if len(missing) == 0 {
		return Result{ActionID: actionID, Message: fmt.Sprintf("%s: all %d changes say how to try them", entry.Version, len(entry.Details)), Data: []string{}}, nil
	}
	return Result{}, fmt.Errorf("%s: %d of %d changes have no steps and no \"look\" line in internal/buildinfo/changelog.json:\n- %s\nGive each one steps (key and what happens), or a \"look\" line that says what to look at instead",
		entry.Version, len(missing), len(entry.Details), strings.Join(missing, "\n- "))
}

func (d *Dispatcher) markChange(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	ref := domain.Ref{Kind: "change", ID: strArg(args, "id")}
	rec, err := d.store.Get(ctx, ref)
	if err != nil {
		if ver := builtInChangeVersion(ref.ID); ver != "" {
			if saved, serr := d.store.SavedBy(ctx); serr == nil && saved != "" && buildinfo.Newer(ver, saved) {
				return Result{}, fmt.Errorf("the change %s needs %s; the saved data are of %s until the daemon moves them on; g U does it now, or right after a release that runs", ref.ID, ver, saved)
			}
		}
		return Result{}, fmt.Errorf("no change %q: %w", ref.ID, err)
	}
	state, note := strArg(args, "state"), strings.TrimSpace(strArg(args, "note"))
	if !slices.Contains(domain.ChangeStates(), state) {
		return Result{}, fmt.Errorf("state must be one of %s", strings.Join(domain.ChangeStates(), ", "))
	}
	patch := map[string]any{"state": state}
	if note != "" {
		patch["note"] = note
	}
	message := rec.Title() + ": " + state
	if state == domain.ChangeBroken {
		if note == "" {
			return Result{}, fmt.Errorf("say in a note what is broken")
		}
		res, err := d.Execute(ctx, "task.create", map[string]any{
			"title": "Fix: " + note,
			"body":  fmt.Sprintf("Fix: %s\n\nFound while trying %s (%s): %s", note, rec.StringProp("version"), ref.ID, rec.Title()),
		})
		if err != nil {
			return Result{}, err
		}
		if task, ok := res.Data.(domain.Record); ok {
			patch["taskId"] = task.ID
			message += ", task made: " + task.Title()
		}
	}
	out, err := d.store.Patch(ctx, ref, patch)
	if err != nil {
		return Result{}, err
	}
	return Result{ActionID: actionID, Message: message, Done: out}, nil
}

func builtInChangeVersion(id string) string {
	for _, entry := range buildinfo.Changelog() {
		for i := range entry.Details {
			if domain.ChangeID(entry.Version, i) == id {
				return entry.Version
			}
		}
	}
	return ""
}
