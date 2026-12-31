package domain

import (
	"cmp"
	"context"
	"strings"
)

type originKey struct{}

// OriginWebPage is the origin of what is done on the web page.
const OriginWebPage = "Web page"

// Canonical mutation origins persisted on audit events and undo tree nodes.
const (
	MutationOriginUser     = "user"
	MutationOriginAgent    = "agent"
	MutationOriginCLI      = "cli"
	MutationOriginMCP      = "mcp"
	MutationOriginPipeline = "pipeline"
	MutationOriginSystem   = "system"
)

// UndoUserOnlySetting restricts default record.undo to user-triggered mutations.
// Off: record.undo reverts any mutation regardless of origin.
const UndoUserOnlySetting = "undo.user_only"

// WithOrigin names the machinery that runs an action by itself: a schedule, a pipeline or a
// rule. The outermost name wins, because that is what the user recognizes.
func WithOrigin(ctx context.Context, name string) context.Context {
	if Origin(ctx) != "" {
		return ctx
	}
	return context.WithValue(ctx, originKey{}, name)
}

// WithBackgroundOrigin tags background/system machinery (such as signal extraction or daemon/
// scheduler syncs) so it never inherits a user-facing OriginWebPage context, while still
// preserving an outermost machinery origin like a schedule or pipeline.
func WithBackgroundOrigin(ctx context.Context, name string) context.Context {
	if cur := Origin(ctx); cur != "" && cur != OriginWebPage {
		return ctx
	}
	return context.WithValue(ctx, originKey{}, name)
}

// Origin is empty for an action that somebody ran directly.
func Origin(ctx context.Context) string {
	name, _ := ctx.Value(originKey{}).(string)
	return name
}

// IsUserMutationOrigin reports whether an undo/event origin represents an explicit
// user-triggered mutation. Bare or empty origins are never treated as user-triggered.
func IsUserMutationOrigin(origin string) bool {
	return strings.ToLower(strings.TrimSpace(origin)) == MutationOriginUser
}

// NormalizeMutationOrigin validates and normalizes a canonical mutation origin value.
// Returns "" for unrecognized or empty inputs.
func NormalizeMutationOrigin(origin string) string {
	switch strings.ToLower(strings.TrimSpace(origin)) {
	case MutationOriginUser:
		return MutationOriginUser
	case MutationOriginAgent:
		return MutationOriginAgent
	case MutationOriginCLI:
		return MutationOriginCLI
	case MutationOriginMCP:
		return MutationOriginMCP
	case MutationOriginPipeline:
		return MutationOriginPipeline
	case MutationOriginSystem:
		return MutationOriginSystem
	default:
		return ""
	}
}

// ResolveMutationOrigin classifies a store write into its canonical origin
// (user, agent, cli, mcp, pipeline, system) and optional human-readable detail.
func ResolveMutationOrigin(originName string, byUser, byAgent bool, surface, callerPane string) (origin, detail string) {
	originName = strings.TrimSpace(originName)
	surface = strings.ToLower(strings.TrimSpace(surface))
	callerPane = strings.TrimSpace(callerPane)

	if originName != "" {
		if originName == OriginWebPage && !byAgent {
			return MutationOriginUser, cmp.Or(surface, "web")
		}
		lower := strings.ToLower(originName)
		switch {
		case lower == MutationOriginUser || lower == TurnInitiatedByOwner || lower == "you":
			return MutationOriginUser, surface
		case lower == "app.send":
			return MutationOriginSystem, "app.send"
		case lower == MutationOriginPipeline || lower == "queue" || strings.HasPrefix(lower, "pipeline") || strings.HasPrefix(lower, "release"):
			return MutationOriginPipeline, originName
		case lower == MutationOriginAgent || strings.HasPrefix(lower, "agent"):
			return MutationOriginAgent, cmp.Or(callerPane, originName)
		case lower == MutationOriginCLI:
			if callerPane != "" {
				return MutationOriginAgent, callerPane
			}
			return MutationOriginCLI, ""
		case lower == MutationOriginMCP:
			if callerPane != "" {
				return MutationOriginAgent, callerPane
			}
			return MutationOriginMCP, ""
		default:
			return MutationOriginSystem, originName
		}
	}

	if byUser {
		return MutationOriginUser, surface
	}
	if callerPane != "" {
		return MutationOriginAgent, callerPane
	}
	switch surface {
	case MutationOriginMCP:
		return MutationOriginMCP, ""
	case MutationOriginCLI:
		return MutationOriginCLI, ""
	}
	if byAgent {
		return MutationOriginAgent, surface
	}
	switch surface {
	case "tui", "picker", "web":
		return MutationOriginUser, surface
	}
	return MutationOriginSystem, surface
}
