// Package metaactions implements catalog actions for setting, binding, mode, and noun meta-nouns.
package metaactions

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"text/tabwriter"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// Outcome is the dispatch result payload mapped into dispatch.Result.
type Outcome struct {
	Message  string
	Done     any
	Data     any
	Warnings []string
}

// listing is an answer with rows. In --json and over MCP it is its fields, the CLI prints its cells.
type listing struct {
	fields map[string]any
	cells  [][]string
}

func (l listing) MarshalJSON() ([]byte, error) { return json.Marshal(l.fields) }

// Table is the text the CLI prints.
func (l listing) Table() string {
	var b strings.Builder
	w := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
	for _, row := range l.cells {
		fmt.Fprintln(w, strings.Join(row, "\t"))
	}
	_ = w.Flush()
	return strings.TrimRight(b.String(), "\n")
}

func cells(rows []map[string]any, names ...string) [][]string {
	out := [][]string{{}}
	for _, name := range names {
		out[0] = append(out[0], strings.ToUpper(name))
	}
	for _, row := range rows {
		line := make([]string, len(names))
		for i, name := range names {
			line[i] = cmp.Or(strings.Join(strings.Fields(domain.FormatValue(row[name])), " "), "-")
		}
		out = append(out, line)
	}
	return out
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
