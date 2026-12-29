// Package metaactions implements catalog actions for setting, binding, mode, and noun meta-nouns.
package metaactions

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// Outcome is the dispatch result payload mapped into dispatch.Result.
type Outcome struct {
	Message string
	Done    any
	Data    any
}

// Run executes one meta-noun action against st and cat.
func Run(ctx context.Context, st *store.Store, cat *catalog.Catalog, id string, args map[string]any) (Outcome, error) {
	if st == nil {
		return Outcome{}, fmt.Errorf("%s: store is nil", id)
	}
	handlers := map[string]func(context.Context, *store.Store, *catalog.Catalog, map[string]any) (Outcome, error){
		"setting.toggle": runSettingToggle, "setting.reset": runSettingReset,
		"setting.reset_all": runSettingResetAll, "setting.diff": runSettingDiff, "setting.for_page": runSettingForPage,
		"binding.bind": runBindingBind, "binding.unbind": runBindingUnbind, "binding.reset": runBindingReset,
		"binding.conflicts": runBindingConflicts, "binding.where_is": runBindingWhereIs,
		"mode.list": runModeList, "mode.inspect": runModeInspect, "mode.toggle": runModeToggle, "mode.audit_overlaps": runModeAuditOverlaps,
		"noun.add_field": runNounAddField, "noun.remove_field": runNounRemoveField, "noun.inspect": runNounInspect,
	}
	fn, ok := handlers[id]
	if !ok {
		return Outcome{}, fmt.Errorf("unknown meta action %q", id)
	}
	return fn(ctx, st, cat, args)
}

func strArg(args map[string]any, key string) string {
	if v, ok := args[key]; ok && v != nil {
		return strings.TrimSpace(domain.FormatValue(v))
	}
	return ""
}

func reqArg(action string, args map[string]any, key string) (string, error) {
	if v := strArg(args, key); v != "" {
		return v, nil
	}
	return "", fmt.Errorf("%s: %s is required", action, key)
}

func intArg(args map[string]any, key string) (int, bool) {
	switch n := args[key].(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		return int(n), true
	case string:
		i, err := strconv.Atoi(strings.TrimSpace(n))
		return i, err == nil
	}
	return 0, false
}
