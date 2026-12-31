package dispatch

import (
	"context"

	"ofam.dev/mabuchii/internal/dispatch/metaactions"
)

func (d *Dispatcher) dispatchMetaAction(ctx context.Context, id string, args map[string]any) (Result, error) {
	out, err := metaactions.Run(ctx, d.store, d.catalog, id, args)
	return Result{ActionID: id, Message: out.Message, Done: out.Done, Data: out.Data, Warnings: out.Warnings}, err
}
