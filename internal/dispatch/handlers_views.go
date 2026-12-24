package dispatch

import (
	"context"
	"errors"
	"fmt"
	"maps"

	"bright/internal/domain"
)

// useView sets which view draws a noun's records in one shape.
func (d *Dispatcher) useView(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	kind, id := strArg(args, "kind"), strArg(args, "view")
	shape := strArg(args, "shape")
	if shape == "" {
		shape = "show"
	}
	if kind == "" || id == "" {
		return Result{}, errors.New("kind and view are required: the noun, and the view that draws its records")
	}
	noun, err := d.store.Get(ctx, domain.Ref{Kind: "noun", ID: kind})
	if err != nil {
		return Result{}, fmt.Errorf("noun %q: %w", kind, err)
	}
	view, err := d.store.Get(ctx, domain.Ref{Kind: "view", ID: id})
	if err != nil {
		return Result{}, fmt.Errorf("view %q: %w", id, err)
	}
	views := map[string]any{}
	if have, ok := noun.Props["views"].(map[string]any); ok {
		views = maps.Clone(have)
	}
	views[shape] = id
	patch := map[string]any{"views": views}
	if shape == "show" {
		patch["showView"] = id
	}
	rec, err := d.store.Patch(ctx, noun.Ref(), patch)
	if err != nil {
		return Result{}, err
	}
	return Result{ActionID: actionID, Message: fmt.Sprintf("%s %s pages now use %s", kind, shape, view.Title()), Data: rec}, nil
}
