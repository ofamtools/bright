package dispatch

import (
	"context"

	"ofam.dev/mabuchii/internal/dispatch/agenttasks"
	"ofam.dev/mabuchii/internal/dispatch/nounactions"
	"ofam.dev/mabuchii/internal/dispatch/nouncontent"
	"ofam.dev/mabuchii/internal/dispatch/tailorkit"
)

func init() {
	wire := func(ids []string, run func(context.Context, tailorkit.Env, string, map[string]any) (tailorkit.Outcome, error)) {
		fn := func(d *Dispatcher, ctx context.Context, actionID string, args map[string]any) (Result, error) {
			out, err := run(ctx, d.tailorEnv(), actionID, args)
			return mapTailorOutcome(actionID, out, err)
		}
		for _, id := range ids {
			routedActions[id] = fn
		}
	}
	wire(agenttasks.ActionIDs(), agenttasks.Run)
	wire(nounactions.ActionIDs(), nounactions.Run)
	wire(nouncontent.ActionIDs(), nouncontent.Run)
}
