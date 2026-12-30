package dispatch

import (
	"context"

	"ofam.dev/mabuchii/internal/dispatch/tailorgit"
	"ofam.dev/mabuchii/internal/dispatch/tailoritems"
	"ofam.dev/mabuchii/internal/dispatch/tailorkit"
	"ofam.dev/mabuchii/internal/dispatch/tailormeta"
	"ofam.dev/mabuchii/internal/dispatch/tailorops"
	"ofam.dev/mabuchii/internal/dispatch/tailorpr"
	"ofam.dev/mabuchii/internal/dispatch/tailorruns"
	"ofam.dev/mabuchii/internal/dispatch/tailorsched"
	"ofam.dev/mabuchii/internal/dispatch/tailorweb"
	"ofam.dev/mabuchii/internal/dispatch/tailorwork"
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
	wire(tailorgit.ActionIDs(), tailorgit.Run)
	wire(tailorpr.ActionIDs(), tailorpr.Run)
	wire(tailorweb.ActionIDs(), tailorweb.Run)
	wire(tailorops.ActionIDs(), tailorops.Run)
	wire(tailorsched.ActionIDs(), tailorsched.Run)
	wire(tailorwork.ActionIDs(), tailorwork.Run)
	wire(tailorruns.ActionIDs(), tailorruns.Run)
	wire(tailormeta.ActionIDs(), tailormeta.Run)
	wire(tailoritems.ActionIDs(), tailoritems.Run)
}
