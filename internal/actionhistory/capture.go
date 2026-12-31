package actionhistory

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/callerpane"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
)

type surfaceKey struct{}
type windowContextKey struct{}
type windowAfterKey struct{}

// WindowContext carries live UI context (active/previous page, focused record, and origin)
// through context.Context so action_history records where and why an action ran.
type WindowContext struct {
	Page        string
	FromPage    string
	FocusedKind string
	FocusedID   string
	Origin      string
}

func WithSurface(ctx context.Context, surface string) context.Context {
	return context.WithValue(ctx, surfaceKey{}, strings.TrimSpace(surface))
}

func SurfaceFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	s, _ := ctx.Value(surfaceKey{}).(string)
	return s
}

func WithWindowContext(ctx context.Context, wc WindowContext) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, windowContextKey{}, wc)
}

func WindowContextFrom(ctx context.Context) WindowContext {
	if ctx == nil {
		return WindowContext{}
	}
	wc, _ := ctx.Value(windowContextKey{}).(WindowContext)
	return wc
}

// WithWindowAfter attaches an optional synchronous post-execution reader invoked when Track
// finishes so actions that transition pages capture FromPage -> Page accurately.
func WithWindowAfter(ctx context.Context, fn func() WindowContext) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if fn == nil {
		return ctx
	}
	return context.WithValue(ctx, windowAfterKey{}, fn)
}

func windowAfterFrom(ctx context.Context) func() WindowContext {
	if ctx == nil {
		return nil
	}
	fn, _ := ctx.Value(windowAfterKey{}).(func() WindowContext)
	return fn
}

var (
	navExcludedActions = []string{
		"ui.motion", "ui.readline", "ui.search.open", "ui.search.step",
		"ui.search_style.toggle", "ui.filter_mode.cycle",
		"ui.palette.open", "ui.actions.open", "ui.help.open",
		"picker.open", "picker.cycle_start_mode", "picker.toggle_noun_view",
	}
	navExcludedPrefixes = []string{"ui.cursor.", "ui.scroll.", "ui.input.", "input."}
	sensitiveKeyParts   = []string{"secret", "token", "password", "passwd", "apikey", "api_key", "credential", "private_key", "cookie", "authorization", "authkey", "auth_key", "authheader", "auth_header", "bearer"}
)

func ShouldRecord(actionID string, includeNavigation bool) bool {
	id := strings.TrimSpace(actionID)
	if id == "" {
		return false
	}
	if strings.HasPrefix(id, "history.") {
		return false
	}
	if includeNavigation {
		return true
	}
	if slices.ContainsFunc(navExcludedPrefixes, func(p string) bool { return strings.HasPrefix(id, p) }) {
		return false
	}
	return !slices.Contains(navExcludedActions, id)
}

// isSensitiveKey finds "auth" only at the end of a key: "author" is an ordinary argument.
func isSensitiveKey(key string) bool {
	low := strings.ToLower(strings.TrimSpace(key))
	return strings.HasSuffix(low, "auth") || slices.ContainsFunc(sensitiveKeyParts, func(p string) bool { return strings.Contains(low, p) })
}

func sanitizeValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = sanitizeValue(val)
			if isSensitiveKey(k) {
				out[k] = "[REDACTED]"
			}
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = sanitizeValue(item)
		}
		return out
	default:
		return v
	}
}

func SanitizeArgs(args map[string]any) (map[string]any, string) {
	if len(args) == 0 {
		return map[string]any{}, "{}"
	}
	clean, _ := sanitizeValue(args).(map[string]any)
	raw, err := json.Marshal(clean)
	if err != nil {
		return clean, "{}"
	}
	return clean, string(raw)
}

// Track starts timing an action and returns a deferred finisher that records its outcome.
func Track(ctx context.Context, st Store, actionID string, args map[string]any, ownerHand bool, msg *string, err *error) func() {
	started := time.Now()
	return func() {
		surface := cmp.Or(SurfaceFromContext(ctx), "cli")
		if SurfaceFromContext(ctx) == "" && ownerHand {
			surface = "tui"
		}
		recordCtx := resolveTrackContext(ctx, surface, ownerHand)
		var m string
		var e error
		if msg != nil {
			m = *msg
		}
		if err != nil {
			e = *err
		}
		RecordCall(recordCtx, st, actionID, args, surface, e, m, started, "", "", "")
	}
}

func resolveTrackContext(ctx context.Context, surface string, ownerHand bool) context.Context {
	wc := WindowContextFrom(ctx)
	if afterFn := windowAfterFrom(ctx); afterFn != nil {
		after := afterFn()
		if after.Page != "" && wc.Page != "" && after.Page != wc.Page {
			if wc.FromPage == "" {
				wc.FromPage = wc.Page
			}
			wc.Page = after.Page
		} else if wc.Page == "" && after.Page != "" {
			wc.Page = after.Page
		}
		if wc.FocusedKind == "" && after.FocusedKind != "" {
			wc.FocusedKind = after.FocusedKind
			wc.FocusedID = after.FocusedID
		}
		if wc.Origin == "" && after.Origin != "" {
			wc.Origin = after.Origin
		}
	}
	if norm := domain.NormalizeMutationOrigin(wc.Origin); norm != "" {
		wc.Origin = norm
	} else {
		callerPane, _ := callerpane.Of(ctx)
		wc.Origin, _ = domain.ResolveMutationOrigin(domain.Origin(ctx), ownerHand, !ownerHand, surface, callerPane)
	}
	return WithWindowContext(ctx, wc)
}

func RecordCall(ctx context.Context, st Store, actionID string, args map[string]any, surface string, runErr error, msg string, started time.Time, fallbackPane, fallbackTask, fallbackProject string) {
	if st == nil || !TrackEnabled(ctx, st) || !ShouldRecord(actionID, IncludeNavigation(ctx, st)) {
		return
	}
	_, argsJSON := SanitizeArgs(args)
	callerPane, _ := callerpane.Of(ctx)
	paneID := cmp.Or(argStr(args, "paneId"), callerPane, strings.TrimSpace(fallbackPane))
	taskID := argStr(args, "taskId")
	if taskID == "" && strings.HasPrefix(actionID, "task.") {
		taskID = argStr(args, "id")
	}
	projectID := argStr(args, "projectId")
	if projectID == "" && strings.HasPrefix(actionID, "project.") {
		projectID = argStr(args, "id")
	}
	if projectID = cmp.Or(projectID, strings.TrimSpace(fallbackProject)); projectID == "" {
		if rec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: "project.active"}); err == nil {
			projectID = strings.TrimSpace(rec.StringProp("value"))
		}
	}
	wc := WindowContextFrom(ctx)
	cleanSurface := strings.TrimSpace(surface)
	origin := domain.NormalizeMutationOrigin(wc.Origin)
	if origin == "" {
		byUser := cleanSurface == "tui" || cleanSurface == "picker" || cleanSurface == "web"
		origin, _ = domain.ResolveMutationOrigin(domain.Origin(ctx), byUser, !byUser, cleanSurface, callerPane)
	}
	status, outMsg := "ok", strings.TrimSpace(msg)
	if runErr != nil {
		status, outMsg = "error", cmp.Or(outMsg, runErr.Error())
	}
	var dur int64
	if !started.IsZero() {
		dur = time.Since(started).Milliseconds()
	}
	_ = st.RecordActionHistory(ctx, domain.ActionHistoryEntry{
		ActionID: actionID, ArgsJSON: argsJSON, Surface: cleanSurface,
		Status: status, Message: render.Truncate(strings.Join(strings.Fields(outMsg), " "), 200),
		PaneID: paneID, TaskID: cmp.Or(taskID, strings.TrimSpace(fallbackTask)), ProjectID: projectID,
		Page: strings.TrimSpace(wc.Page), FromPage: strings.TrimSpace(wc.FromPage),
		FocusedKind: strings.TrimSpace(wc.FocusedKind), FocusedID: strings.TrimSpace(wc.FocusedID),
		Origin: origin, RanAt: time.Now().UTC(), DurationMs: dur,
	})
}

func argStr(args map[string]any, key string) string {
	if len(args) == 0 || args[key] == nil {
		return ""
	}
	return strings.TrimSpace(domain.FormatValue(args[key]))
}
