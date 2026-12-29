// Package cleanup runs the actions that tidy saved data.
package cleanup

import (
	"context"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/dispatch/stopidle"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
)

// Run executes a cleanup catalog action through the unified dispatcher entry point.
func Run(ctx context.Context, st *store.Store, m mux.Backend, actionID string, args map[string]any) (string, any, error) {
	switch actionID {
	case "pane.stop_idle":
		return stopidle.StopIdlePanes(ctx, st, m, args)
	case "task.consolidate_whitespace":
		return ConsolidateTaskWhitespace(ctx, st, args)
	case "checklist.consolidate_whitespace":
		return ConsolidateChecklistWhitespace(ctx, st, args)
	default:
		return "", nil, fmt.Errorf("unknown cleanup action %q", actionID)
	}
}

func pluralWord(n int, singular, plural string) string {
	if n == 1 {
		return singular
	}
	return plural
}

func strArg(args map[string]any, key string) string {
	v, ok := args[key]
	if !ok || v == nil {
		return ""
	}
	return strings.TrimSpace(domain.FormatValue(v))
}

func boolArg(args map[string]any, key string, def bool) bool {
	v, ok := args[key]
	if !ok || v == nil {
		return def
	}
	switch t := v.(type) {
	case bool:
		return t
	case string:
		switch strings.ToLower(strings.TrimSpace(t)) {
		case "true", "1", "yes":
			return true
		case "false", "0", "no":
			return false
		}
	}
	return def
}
