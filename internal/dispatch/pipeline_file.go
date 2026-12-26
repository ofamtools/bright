package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"bright/internal/domain"
	"bright/internal/store"
)

// readPipelineFile adds what a file describes and Bright does not have.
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
	added, kept, err := d.store.AddPipelineFile(ctx, file)
	if err != nil {
		return Result{}, fmt.Errorf("%s: %w", domain.ShortCwd(path), err)
	}
	return Result{
		ActionID: actionID,
		Message:  fmt.Sprintf("Added %s. Kept as they are: %s", d.titlesOf(ctx, added), d.titlesOf(ctx, kept)),
		Data:     map[string]any{"added": refTexts(added), "kept": refTexts(kept)},
	}, nil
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
	switch steps {
	case 0:
	case 1:
		out = append(out, "1 step")
	default:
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
