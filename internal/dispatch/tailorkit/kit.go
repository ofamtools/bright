// Package tailorkit provides shared helpers and callbacks for tailored noun action packages.
package tailorkit

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
)

// Outcome is the dispatch result payload mapped into dispatch.Result.
type Outcome struct {
	Message  string
	Data     any
	Done     any
	UIEffect string
	Meta     map[string]any
	Warnings []string
}

// WorktreeCreated describes a newly created git worktree directory and branch.
type WorktreeCreated struct {
	Path      string
	Branch    string
	BeginSays string
}

// Env supplies store, mux, and Dispatcher callbacks without circular imports.
type Env struct {
	Store          *store.Store
	Mux            mux.Backend
	Execute        func(ctx context.Context, actionID string, args map[string]any) (Outcome, error)
	CopyClipboard  func(text string)
	StoreRegister  func(text, label string)
	OpenExternal   func(target string)
	WebBaseURL     func(ctx context.Context) string
	CallerPaneID   func(ctx context.Context, args map[string]any) string
	ProjectCwd     func(ctx context.Context, projectIDs []string) string
	RecordProjects func(ctx context.Context, ref domain.Ref) []string
	InheritProjs   func(ctx context.Context, rec domain.Record, explicit []string, parents ...domain.Ref)
	CreateWorktree func(ctx context.Context, repoDir, wtPath, branch string) (WorktreeCreated, error)
}

// Listing is a table-friendly Data payload that marshals as JSON for --json/MCP
// and formats cleanly as aligned columns for CLI users.
type Listing struct {
	Fields map[string]any
	Cells  [][]string
}

// MarshalJSON encodes the structured fields.
func (l Listing) MarshalJSON() ([]byte, error) { return json.Marshal(l.Fields) }

// Table formats the rows into aligned text columns.
func (l Listing) Table() string {
	var b strings.Builder
	w := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
	for _, row := range l.Cells {
		fmt.Fprintln(w, strings.Join(row, "\t"))
	}
	_ = w.Flush()
	return strings.TrimRight(b.String(), "\n")
}

// StrArg extracts a trimmed string argument.
func StrArg(args map[string]any, key string) string {
	if v, ok := args[key]; ok && v != nil {
		return strings.TrimSpace(domain.FormatValue(v))
	}
	return ""
}

// PassLaunchChoice forwards standard agent-launch overrides (profileId, model,
// harness, projectId, cwd, withoutProject) from an action's args into pane.spawn args.
func PassLaunchChoice(spawn, args map[string]any) {
	if spawn == nil || args == nil {
		return
	}
	for _, name := range []string{"profileId", "model", "harness", "projectId", "cwd"} {
		if v := StrArg(args, name); v != "" {
			spawn[name] = v
		}
	}
	if BoolArg(args, "withoutProject", false) {
		delete(spawn, "projectId")
		spawn["withoutProject"] = true
	}
}

// ReqArg extracts a required trimmed string argument.
func ReqArg(action string, args map[string]any, key string) (string, error) {
	if v := StrArg(args, key); v != "" {
		return v, nil
	}
	return "", fmt.Errorf("%s: %s is required", action, key)
}

// BoolArg extracts a boolean argument with fallback default.
func BoolArg(args map[string]any, key string, def bool) bool {
	switch t := args[key].(type) {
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

// IntArg extracts an integer argument with fallback default.
func IntArg(args map[string]any, key string, def int) int {
	switch t := args[key].(type) {
	case int:
		return t
	case int64:
		return int(t)
	case float64:
		return int(t)
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(t)); err == nil {
			return n
		}
	}
	return def
}

// ListArg extracts a string slice from a slice, JSON array, or comma-separated string.
func ListArg(raw any) []string {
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
			if item != nil {
				add(domain.FormatValue(item))
			}
		}
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			return nil
		}
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			var arr []string
			if err := json.Unmarshal([]byte(trimmed), &arr); err == nil {
				for _, s := range arr {
					add(s)
				}
				return out
			}
		}
		for _, part := range strings.Split(trimmed, ",") {
			add(part)
		}
	}
	return out
}

// JSONMapArg extracts a map[string]any from a map or JSON object string.
func JSONMapArg(args map[string]any, key string) map[string]any {
	raw, ok := args[key]
	if !ok || raw == nil {
		return map[string]any{}
	}
	if m, ok := raw.(map[string]any); ok {
		return m
	}
	if s, ok := raw.(string); ok {
		s = strings.TrimSpace(s)
		if s != "" {
			var m map[string]any
			if err := json.Unmarshal([]byte(s), &m); err == nil && m != nil {
				return m
			}
		}
	}
	return map[string]any{}
}

// ParseSnoozeUntil parses a human snooze target (tomorrow, next_week, +3d, 2h, YYYY-MM-DD, RFC3339).
func ParseSnoozeUntil(raw string, now time.Time, defaultSpec string) (time.Time, error) {
	spec := strings.TrimSpace(raw)
	if spec == "" {
		spec = defaultSpec
	}
	low := strings.ToLower(spec)
	loc := now.Location()
	morning := func(y int, m time.Month, d int) time.Time {
		return time.Date(y, m, d, 9, 0, 0, 0, loc)
	}
	switch low {
	case "tomorrow", "+1d", "1d":
		y, m, d := now.AddDate(0, 0, 1).Date()
		return morning(y, m, d), nil
	case "today":
		y, m, d := now.Date()
		evening := time.Date(y, m, d, 18, 0, 0, 0, loc)
		if !evening.After(now) {
			return now.Add(2 * time.Hour), nil
		}
		return evening, nil
	case "next_week", "next week", "+1w", "1w":
		days := (8 - int(now.Weekday())) % 7
		if days == 0 {
			days = 7
		}
		y, m, d := now.AddDate(0, 0, days).Date()
		return morning(y, m, d), nil
	}
	if strings.HasSuffix(low, "d") {
		num := strings.TrimPrefix(strings.TrimSuffix(low, "d"), "+")
		if n, err := strconv.Atoi(num); err == nil && n > 0 {
			y, m, d := now.AddDate(0, 0, n).Date()
			return morning(y, m, d), nil
		}
	}
	if strings.HasSuffix(low, "w") {
		num := strings.TrimPrefix(strings.TrimSuffix(low, "w"), "+")
		if n, err := strconv.Atoi(num); err == nil && n > 0 {
			y, m, d := now.AddDate(0, 0, n*7).Date()
			return morning(y, m, d), nil
		}
	}
	if dur, err := time.ParseDuration(strings.TrimPrefix(low, "+")); err == nil && dur > 0 {
		return now.Add(dur), nil
	}
	if dt, err := time.ParseInLocation("2006-01-02", spec, loc); err == nil {
		return morning(dt.Year(), dt.Month(), dt.Day()), nil
	}
	if ts, err := time.Parse(time.RFC3339, spec); err == nil {
		return ts, nil
	}
	return time.Time{}, fmt.Errorf("cannot parse snooze target %q (use tomorrow, +3d, 2h, YYYY-MM-DD, or RFC3339)", spec)
}

var templateVarRe = regexp.MustCompile(`\{\{\s*([a-zA-Z0-9_.-]+)\s*\}\}`)

// FillTemplate substitutes {{key}} placeholders using vars and returns the rendered text
// plus any remaining unfilled placeholder names.
func FillTemplate(tmpl string, vars map[string]any) (rendered string, unfilled []string) {
	seen := map[string]bool{}
	rendered = templateVarRe.ReplaceAllStringFunc(tmpl, func(match string) string {
		sub := templateVarRe.FindStringSubmatch(match)
		if len(sub) < 2 {
			return match
		}
		key := sub[1]
		if v, ok := vars[key]; ok && v != nil {
			return domain.FormatValue(v)
		}
		if !seen[key] {
			seen[key] = true
			unfilled = append(unfilled, key)
		}
		return match
	})
	return rendered, unfilled
}

// IsPaneEnded reports whether a pane record's process has exited or stopped.
func IsPaneEnded(rec domain.Record, m mux.Backend) bool {
	if rec.BoolProp("archived") {
		return true
	}
	if m != nil {
		if info, ok := m.Get(rec.ID); ok {
			return !info.Alive
		}
	}
	switch strings.ToLower(strings.TrimSpace(rec.StringProp("runStatus"))) {
	case "exited", "stopped", "dead", "done", "ended", "closed", "archived", "failed":
		return true
	}
	return false
}

// Slugify turns a title into a lowercase filesystem/git-safe slug.
func Slugify(text string, maxLen int) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(text)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
		if maxLen > 0 && b.Len() >= maxLen {
			break
		}
	}
	return strings.Trim(b.String(), "-")
}

// OtherEnd returns the opposite side of relation rel from ref.
func OtherEnd(rel domain.Relation, ref domain.Ref) domain.Ref {
	if rel.From == ref {
		return rel.To
	}
	return rel.From
}

// ResolveSourcePaneTurn finds the generating paneId and turnId for any record via props + relations.
func ResolveSourcePaneTurn(ctx context.Context, st *store.Store, rec domain.Record) (paneID, turnID string) {
	paneID = strings.TrimSpace(rec.StringProp("paneId"))
	turnID = strings.TrimSpace(rec.StringProp("turnId"))
	if rels, err := st.Related(ctx, rec.Ref(), ""); err == nil {
		for _, rel := range rels {
			other := OtherEnd(rel, rec.Ref())
			if other.Kind == "pane" && paneID == "" {
				paneID = other.ID
			}
			if other.Kind == "turn" && turnID == "" {
				turnID = other.ID
			}
		}
	}
	if turnID != "" && paneID == "" {
		if tr, err := st.Get(ctx, domain.Ref{Kind: "turn", ID: turnID}); err == nil {
			paneID = strings.TrimSpace(tr.StringProp("paneId"))
		}
	}
	if paneID != "" && turnID == "" {
		if turns, err := st.List(ctx, domain.Query{Kind: "turn", Filters: map[string]string{"paneId": paneID}}); err == nil && len(turns) > 0 {
			best := turns[0]
			for _, tr := range turns {
				if !tr.CreatedAt.After(rec.CreatedAt) && (best.CreatedAt.After(rec.CreatedAt) || tr.CreatedAt.After(best.CreatedAt)) {
					best = tr
				}
			}
			turnID = best.ID
		}
	}
	return paneID, turnID
}

// CompactPreview flattens whitespace and truncates text to maxRunes.
func CompactPreview(text string, maxRunes int) string {
	flat := strings.Join(strings.Fields(text), " ")
	r := []rune(flat)
	if maxRunes > 0 && len(r) > maxRunes {
		return string(r[:maxRunes-1]) + "…"
	}
	return cmp.Or(flat, "(empty)")
}
