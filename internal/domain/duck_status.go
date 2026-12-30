package domain

import "strings"

// StatusPropNames lists property names inspected in specificity order when
// duck-typing a record's status structurally without switching on noun kind.
var StatusPropNames = []string{
	"runStatus",
	"laneStatus",
	"status",
	"state",
	"reviewDecision",
	"reviewStatus",
	"lastStatus",
}

// RecordStatus is a pure, duck-typed status descriptor extracted structurally
// from any status-bearing record or live runtime status override.
type RecordStatus struct {
	Prop       string // property where the status was found (e.g. "runStatus", "status", "laneStatus", "state")
	Raw        string // trimmed raw value from the record or runtime
	Normalized string // canonical lowercase status token
	Glyph      string // semantic status icon (e.g. "●", "○", "?", "■", "✓", "◉", "✗")
	Color      string // canonical semantic color token (never "focus" or "focusBg")
	Active     bool   // true for live/open/in-flight states; false for exited/terminal/inactive states
	Rank       int    // sort priority (lower sorts first: 0=needs attention .. 5=exited/terminal)
}

// IsZero reports whether no status value was found.
func (s RecordStatus) IsZero() bool { return s.Raw == "" }

// IsTerminal reports whether the status represents a finished, closed, exited, or inactive state.
func (s RecordStatus) IsTerminal() bool { return !s.Active }

// Badge returns the compact icon + status token label (e.g. "● running", "■ exited").
func (s RecordStatus) Badge() string {
	if s.Normalized == "" {
		return ""
	}
	if s.Glyph == "" {
		return s.Normalized
	}
	return s.Glyph + " " + s.Normalized
}

// DuckStatus structurally extracts the status of rec by inspecting StatusPropNames
// in specificity order without switching on rec.Kind.
func (r Record) DuckStatus() (RecordStatus, bool) {
	return DuckStatus(r)
}

// DuckStatus structurally extracts the status of rec from the first non-empty
// property in StatusPropNames.
func DuckStatus(rec Record) (RecordStatus, bool) {
	for _, prop := range StatusPropNames {
		if raw := strings.TrimSpace(rec.StringProp(prop)); raw != "" {
			return DuckStatusFromValue(prop, raw), true
		}
	}
	return RecordStatus{}, false
}

// HasStatusProp reports whether props includes any property recognized by DuckStatus.
func HasStatusProp(props []string) bool {
	for _, p := range props {
		for _, sp := range StatusPropNames {
			if p == sp {
				return true
			}
		}
	}
	return false
}

// DuckStatusFromValue constructs a canonical RecordStatus from any property name and raw value.
// Canonical statuses inherit their glyph and semantic color token directly from LookupStatusIndicator.
func DuckStatusFromValue(prop, raw string) RecordStatus {
	trimmed := strings.TrimSpace(raw)
	norm := strings.ToLower(trimmed)
	if norm == "" {
		return RecordStatus{}
	}

	glyph, color := duckStatusVisual(norm)
	active, rank := duckStatusLifecycle(norm)

	return RecordStatus{
		Prop:       prop,
		Raw:        trimmed,
		Normalized: norm,
		Glyph:      glyph,
		Color:      color,
		Active:     active,
		Rank:       rank,
	}
}

func duckStatusVisual(norm string) (glyph, color string) {
	if spec, ok := LookupStatusIndicator(norm); ok {
		tok := spec.ColorToken
		if tok == "" || strings.EqualFold(tok, "focus") || strings.EqualFold(tok, "focusbg") {
			tok = "cyan"
		}
		return spec.Glyph, tok
	}

	switch norm {
	case "waits_for_you", "changes_requested":
		return "?", "orange"
	case "waits":
		return "◷", "gold"
	case "at_work", "focus", "recording", "transcribing":
		return "●", "amber"
	case "break", "taken", "getting_ready", "adding":
		return "●", "blue"
	case "ok", "works", "configured", "added":
		return "✓", "emerald"
	case "warning":
		return "!", "amber"
	case "broken", "exhausted":
		return "✗", "crimson"
	case "stopped", "disabled", "disconnected", "given_up", "given_back", "dropped", "superseded", "ignored", "taken_off", "not_added", "not_taken_off":
		return "■", "zinc"
	case "archived":
		return "⊘", "zinc"
	case "resolved", "published", "out":
		return "✓", "teal"
	case "replied", "sent", "routed":
		return "↩", "teal"
	case "unreviewed", "new", "seen", "captured", "saved", "fetched", "raw", "clipped", "commented", "context":
		return "◎", "cyan"
	case "unknown", "never":
		return "·", "slate"
	default:
		return "●", "cyan"
	}
}

func duckStatusLifecycle(norm string) (active bool, rank int) {
	switch norm {
	case "needs_input", "waits_for_you", "blocked":
		return true, 0
	case "running", "working", "in_progress", "at_work", "focus", "break", "recording", "transcribing":
		return true, 1
	case "idle", "active", "review", "open", "ready", "approved", "gate_api", "taken", "ok", "works", "configured", "warning", "changes_requested":
		return true, 2
	case "queued", "pending", "planned", "todo", "waiting", "waits", "draft", "getting_ready", "parked", "paused", "cleanup_scheduled",
		"unreviewed", "new", "seen", "captured", "saved", "fetched", "raw", "clipped", "commented", "adding", "added", "replied", "routed", "sent", "context":
		return true, 3
	case "done", "passed", "passing", "merged", "answered", "resolved", "published", "final", "summarized", "out":
		return false, 4
	case "failed", "failing", "error", "broken", "exhausted", "stopped", "exited", "closed",
		"cancelled", "canceled", "dismissed", "removed", "archived", "disabled", "disconnected",
		"given_up", "given_back", "dropped", "superseded", "ignored", "taken_off", "not_added", "not_taken_off", "unknown", "never":
		return false, 5
	default:
		return true, 3
	}
}
