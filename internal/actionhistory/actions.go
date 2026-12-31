package actionhistory

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
)

// EntryView is the JSON projection returned by history.list.
type EntryView struct {
	ID          string         `json:"id"`
	ActionID    string         `json:"actionId"`
	Args        map[string]any `json:"args,omitempty"`
	ArgsJSON    string         `json:"argsJson"`
	Surface     string         `json:"surface,omitempty"`
	Origin      string         `json:"origin,omitempty"`
	Page        string         `json:"page,omitempty"`
	FromPage    string         `json:"fromPage,omitempty"`
	FocusedKind string         `json:"focusedKind,omitempty"`
	FocusedID   string         `json:"focusedId,omitempty"`
	Status      string         `json:"status"`
	Message     string         `json:"message,omitempty"`
	PaneID      string         `json:"paneId,omitempty"`
	TaskID      string         `json:"taskId,omitempty"`
	ProjectID   string         `json:"projectId,omitempty"`
	RanAt       string         `json:"ranAt"`
	DurationMs  int64          `json:"durationMs"`
}

func ParseArgs(raw string) map[string]any {
	out := map[string]any{}
	if raw = strings.TrimSpace(raw); raw != "" && raw != "{}" {
		_ = json.Unmarshal([]byte(raw), &out)
	}
	return out
}

func FormatArgSummary(argsJSON string) string {
	m := ParseArgs(argsJSON)
	parts := make([]string, 0, len(m))
	for _, k := range slices.Sorted(maps.Keys(m)) {
		if val := strings.Join(strings.Fields(domain.FormatValue(m[k])), " "); val != "" {
			parts = append(parts, k+"="+render.Truncate(val, 24))
		}
	}
	return render.Truncate(strings.Join(parts, " · "), 64)
}

func RelativeTime(t, now time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := max(now.Sub(t), 0)
	switch {
	case d < 5*time.Second:
		return "just now"
	case d < time.Minute:
		return fmt.Sprintf("%ds ago", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 7*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	default:
		return t.Local().Format("Jan 2")
	}
}

func ResolveReplay(ctx context.Context, st Store, args map[string]any) (domain.ActionHistoryEntry, map[string]any, error) {
	if st == nil {
		return domain.ActionHistoryEntry{}, nil, errors.New("store not configured")
	}
	entry, err := loadEntryOrLatest(ctx, st, argStr(args, "id"))
	if err != nil {
		return domain.ActionHistoryEntry{}, nil, err
	}
	merged := ParseArgs(entry.ArgsJSON)
	switch v := args["args"].(type) {
	case map[string]any:
		maps.Copy(merged, v)
	case string:
		maps.Copy(merged, ParseArgs(v))
	}
	return entry, merged, nil
}

func loadEntryOrLatest(ctx context.Context, st Store, id string) (domain.ActionHistoryEntry, error) {
	if id == "" {
		recent, err := st.ListActionHistory(ctx, "", 1)
		if err != nil || len(recent) == 0 {
			return domain.ActionHistoryEntry{}, cmp.Or(err, errors.New("no action history entries found"))
		}
		return recent[0], nil
	}
	entry, ok, err := st.GetActionHistory(ctx, id)
	if err != nil || !ok {
		return domain.ActionHistoryEntry{}, cmp.Or(err, fmt.Errorf("action history entry %q not found", id))
	}
	return entry, nil
}

// Handle dispatches backend history.* actions (history.list, history.replay, history.save_verb).
func Handle[R any](ctx context.Context, st Store, cat *catalog.Catalog, actionID string, args map[string]any, exec func(context.Context, string, map[string]any) (R, error), wrap func(id, msg string, data, done any) R) (R, error) {
	var zero R
	if st == nil {
		return zero, errors.New("store not configured")
	}
	switch actionID {
	case "history.list":
		msg, data, err := handleList(ctx, st, args)
		return wrap(actionID, msg, data, nil), err
	case "history.replay":
		entry, replayArgs, err := ResolveReplay(ctx, st, args)
		if err != nil {
			return zero, err
		}
		return exec(WithSurface(ctx, cmp.Or(SurfaceFromContext(ctx), "cli")), entry.ActionID, replayArgs)
	case "history.save_verb":
		msg, done, err := handleSaveVerb(ctx, st, cat, args)
		return wrap(actionID, msg, nil, done), err
	default:
		return zero, fmt.Errorf("unknown history action %q", actionID)
	}
}

func handleList(ctx context.Context, st Store, args map[string]any) (string, []EntryView, error) {
	limit := domain.Record{Props: args}.IntProp("limit")
	if limit <= 0 {
		limit = DefaultListLimit
	}
	entries, err := st.ListActionHistoryFiltered(ctx, domain.ActionHistoryFilter{
		Query:   argStr(args, "query"),
		Surface: argStr(args, "surface"),
		Page:    argStr(args, "page"),
		Origin:  argStr(args, "origin"),
		Limit:   limit,
	})
	if err != nil {
		return "", nil, err
	}
	views, now := make([]EntryView, 0, len(entries)), time.Now()
	lines := append(make([]string, 0, len(entries)+1), fmt.Sprintf("%d recent action(s)", len(entries)))
	for _, e := range entries {
		views = append(views, EntryView{
			ID: e.ID, ActionID: e.ActionID, Args: ParseArgs(e.ArgsJSON), ArgsJSON: e.ArgsJSON,
			Surface: e.Surface, Origin: e.Origin, Page: e.Page, FromPage: e.FromPage,
			FocusedKind: e.FocusedKind, FocusedID: e.FocusedID,
			Status: e.Status, Message: e.Message,
			PaneID: e.PaneID, TaskID: e.TaskID, ProjectID: e.ProjectID,
			RanAt: e.RanAt.UTC().Format(time.RFC3339Nano), DurationMs: e.DurationMs,
		})
		mark := "✓"
		if e.Status == "mark" || e.ActionID == "history.mark" {
			mark = "⚑"
		} else if e.Status != "ok" {
			mark = "✗"
		}
		line := fmt.Sprintf("  %s %s  %s", mark, e.ID, e.ActionID)
		if e.FromPage != "" && e.Page != "" && e.FromPage != e.Page {
			line += "  [" + e.FromPage + " → " + e.Page + "]"
		} else if e.Page != "" {
			line += "  [" + e.Page + "]"
		}
		if summary := FormatArgSummary(e.ArgsJSON); summary != "" {
			line += "  (" + summary + ")"
		}
		lines = append(lines, line+"  "+RelativeTime(e.RanAt, now))
	}
	return strings.Join(lines, "\n"), views, nil
}

func handleSaveVerb(ctx context.Context, st Store, cat *catalog.Catalog, args map[string]any) (string, any, error) {
	ids := parseIDList(args["ids"], argStr(args, "id"))
	if len(ids) == 0 {
		ids = []string{""}
	}
	entries := make([]domain.ActionHistoryEntry, 0, len(ids))
	for _, id := range ids {
		e, err := loadEntryOrLatest(ctx, st, id)
		if err != nil {
			return "", nil, err
		}
		entries = append(entries, e)
	}
	title := argStr(args, "title")
	actionID, noun, verbName := splitVerbID(cmp.Or(argStr(args, "slug"), slugify(title), slugify(entries[0].ActionID)+"_saved"))
	if cat != nil {
		if _, builtin := cat.Get(actionID); builtin {
			return "", nil, fmt.Errorf("verb %q collides with a built-in catalog action", actionID)
		}
	}
	if title == "" {
		title = fmt.Sprintf("Saved workflow (%d steps)", len(entries))
		if len(entries) == 1 {
			title = "Replay " + entries[0].ActionID
		}
	}
	steps, sourceIDs := make([]map[string]any, 0, len(entries)), make([]string, 0, len(entries))
	for i, e := range entries {
		sourceIDs = append(sourceIDs, e.ID)
		step := map[string]any{"id": fmt.Sprintf("step-%d", i+1), "name": e.ActionID, "kind": "record", "action": e.ActionID}
		if parsed := ParseArgs(e.ArgsJSON); len(parsed) > 0 {
			step["args"] = parsed
		}
		steps = append(steps, step)
	}
	key := argStr(args, "key")
	props := map[string]any{
		"title": title, "actionId": actionID, "noun": noun, "verb": verbName,
		"description": fmt.Sprintf("Saved from %d action history entry/entries", len(entries)),
		"tier":        "high", "mode": "normal", "enabled": true, "steps": steps, "sourceHistoryIds": sourceIDs,
	}
	if key != "" {
		props["defaultKey"] = key
	}
	verbRec, err := st.Upsert(ctx, "verb", actionID, props)
	if err != nil || key == "" {
		return fmt.Sprintf("Saved verb %s (%d step(s))", actionID, len(steps)), verbRec, err
	}
	bindRec, err := st.Upsert(ctx, "binding", "bind.verb."+slugify(actionID), map[string]any{
		"key": key, "mode": "normal", "action": actionID, "label": title,
		"enabled": true, "builtin": false, "priority": 80, "archived": false,
	})
	return fmt.Sprintf("Saved verb %s (%d step(s)) bound to %s", actionID, len(steps), key), map[string]any{"verb": verbRec, "binding": bindRec}, err
}

func parseIDList(raw any, single string) []string {
	var out []string
	add := func(s string) {
		if s = strings.TrimSpace(s); s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	switch v := raw.(type) {
	case []string:
		for _, s := range v {
			add(s)
		}
	case []any:
		for _, item := range v {
			add(domain.FormatValue(item))
		}
	case string:
		var arr []string
		if s := strings.TrimSpace(v); strings.HasPrefix(s, "[") && json.Unmarshal([]byte(s), &arr) == nil {
			for _, item := range arr {
				add(item)
			}
		} else {
			for part := range strings.SplitSeq(v, ",") {
				add(part)
			}
		}
	}
	add(single)
	return out
}

func splitVerbID(raw string) (string, string, string) {
	if n, v, ok := strings.Cut(strings.TrimSpace(raw), "."); ok {
		if n, v = slugify(n), slugify(v); n != "" && v != "" {
			return n + "." + v, n, v
		}
	}
	v := cmp.Or(slugify(raw), "saved_action")
	return "verb." + v, "verb", v
}

func slugify(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		} else if b.Len() > 0 && b.String()[b.Len()-1] != '_' {
			b.WriteByte('_')
		}
	}
	return strings.Trim(b.String(), "_")
}
