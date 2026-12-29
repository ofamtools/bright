package dispatch

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/store/pipesync"
)

func (d *Dispatcher) readPipelineFile(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	path := domain.ResolveCwd(strArg(args, "path"))
	if path == "" {
		return Result{}, errors.New("path is required")
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return Result{}, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return Result{}, err
	}
	file, err := store.ParsePipelineFile(raw)
	if err != nil {
		return Result{}, fmt.Errorf("%s: %w", domain.ShortCwd(path), err)
	}
	if err := checkCommands(store.StepsInFile(file)); err != nil {
		return Result{}, fmt.Errorf("%s: %w", domain.ShortCwd(path), err)
	}
	rep, err := d.store.SyncPipelineFile(ctx, file, boolArg(args, "sync", false))
	if err != nil {
		return Result{}, fmt.Errorf("%s: %w", domain.ShortCwd(path), err)
	}
	return Result{
		ActionID: actionID,
		Message:  pipesync.FormatSummary(rep, func(refs []domain.Ref) string { return d.titlesOf(ctx, refs) }),
		Done: map[string]any{
			"added": refTexts(rep.Added), "updated": refTexts(rep.Updated),
			"unchanged": refTexts(rep.Unchanged), "keptEdited": refTexts(rep.KeptEdited), "kept": refTexts(rep.Kept),
		},
	}, nil
}

var placeholder = regexp.MustCompile(`\{\{([A-Za-z_][A-Za-z0-9_.-]*)\}\}`)

func checkCommands(steps []domain.Record) error {
	for _, step := range pipeline.StepSpecs(steps) {
		raw, err := json.Marshal(step)
		if err != nil {
			return err
		}
		values := map[string]any{}
		for _, found := range placeholder.FindAllSubmatch(raw, -1) {
			values[string(found[1])] = "x"
		}
		if _, err := pipeline.ExpandStep(step, pipeline.Scope{Values: values}); err != nil {
			return fmt.Errorf("the step %q: %w", step.Name, err)
		}
	}
	return nil
}

// titlesOf names records for a message. The steps are only counted.
func (d *Dispatcher) titlesOf(ctx context.Context, refs []domain.Ref) string {
	var out []string
	steps := 0
	for _, ref := range refs {
		if ref.Kind == "step" {
			steps++
		} else if rec, err := d.store.Get(ctx, ref); err == nil {
			out = append(out, rec.Title())
		}
	}
	if steps == 1 {
		out = append(out, "1 step")
	} else if steps > 1 {
		out = append(out, fmt.Sprintf("%d steps", steps))
	}
	return cmp.Or(strings.Join(out, ", "), "nothing")
}

func refTexts(refs []domain.Ref) []string {
	out := make([]string, len(refs))
	for i, ref := range refs {
		out[i] = ref.String()
	}
	return out
}
