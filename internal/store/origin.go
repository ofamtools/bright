package store

import (
	"context"

	"ofam.dev/mabuchii/internal/actionhistory"
	"ofam.dev/mabuchii/internal/callerpane"
	"ofam.dev/mabuchii/internal/domain"
)

type userKey struct{}

// ByUser marks writes made with the returned context as originating from a direct user action
// (TUI or Web UI) so background writer goroutines preserve user attribution even if app.send
// toggles remote state concurrently.
func ByUser(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(context.WithValue(ctx, agentKey{}, false), userKey{}, true)
}

// IsByUser reports whether ctx was explicitly marked as user-originated via ByUser.
func IsByUser(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(userKey{}).(bool)
	return v
}

func resolveOrigin(ctx context.Context) (origin, detail string) {
	if ctx == nil {
		return domain.MutationOriginSystem, ""
	}
	paneID, _ := callerpane.Of(ctx)
	return domain.ResolveMutationOrigin(
		domain.Origin(ctx),
		IsByUser(ctx),
		IsByAgent(ctx),
		actionhistory.SurfaceFromContext(ctx),
		paneID,
	)
}

func markOrigin(ctx context.Context, payload map[string]any) {
	if payload == nil {
		return
	}
	origin, detail := resolveOrigin(ctx)
	payload["origin"] = origin
	if detail != "" {
		payload["originDetail"] = detail
	}
}
