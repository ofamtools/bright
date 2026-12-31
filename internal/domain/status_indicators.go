package domain

import (
	"slices"
	"strings"
	"unicode"
)

// IndicatorSpec defines the canonical presentation, semantic color token, and
// plain-English meaning for a status, priority, badge, signal, or linked dot.
// ColorToken MUST NEVER be "focus" or "focusBg" (reserved exclusively for keyboard focus).
type IndicatorSpec struct {
	Key        string   `json:"key"`
	Status     string   `json:"status,omitempty"`
	Label      string   `json:"label"`
	Glyph      string   `json:"glyph"`
	Category   string   `json:"category"`
	ColorToken string   `json:"colorToken"`
	Meaning    string   `json:"meaning"`
	Aliases    []string `json:"aliases,omitempty"`
}

// statusLifecycles defines every distinct status set within each domain lifecycle.
// Every status within the same lifecycle MUST map to a distinct ColorToken and RGB color.
var statusLifecycles = map[string][]string{
	"lane":     {"planned", "running", "review", "done", "merged", "parked", "cancelled", "blocked", "failed"},
	"task":     {"todo", "in_progress", "review", "blocked", "done", "cancelled"},
	"pane":     {"running", "idle", "needs_input", "exited", "failed"},
	"run":      {"queued", "running", "passed", "failed", "cancelled", "gate_api"},
	"pr":       {"draft", "open", "approved", "merged", "closed"},
	"question": {"open", "answered", "closed"},
	"decision": {"open", "answered", "dismissed"},
	"worktree": {"active", "merged", "cleanup_scheduled", "removed"},
}

// StatusLifecycles returns a defensive copy of all status lifecycles enforced for unique colors.
func StatusLifecycles() map[string][]string {
	out := make(map[string][]string, len(statusLifecycles))
	for k, v := range statusLifecycles {
		out[k] = slices.Clone(v)
	}
	return out
}

var canonicalIndicatorSpecs = []IndicatorSpec{
	// Core execution & workflow statuses (unique color per lifecycle!)
	{
		Key:        "status:planned",
		Status:     "planned",
		Label:      "Planned",
		Glyph:      "▫",
		Category:   "lane",
		ColorToken: "indigo",
		Meaning:    "Scoped and queued for upcoming work; execution has not started yet.",
	},
	{
		Key:        "status:todo",
		Status:     "todo",
		Label:      "Todo",
		Glyph:      "○",
		Category:   "task",
		ColorToken: "violet",
		Meaning:    "Captured and ready to pick up; work has not started yet.",
	},
	{
		Key:        "status:in_progress",
		Status:     "in_progress",
		Label:      "In Progress",
		Glyph:      "●",
		Category:   "task",
		ColorToken: "blue",
		Meaning:    "Task is actively being worked on right now.",
	},
	{
		Key:        "status:running",
		Status:     "running",
		Label:      "Running",
		Glyph:      "●",
		Category:   "lane",
		ColorToken: "amber",
		Meaning:    "Actively executing right now.",
		Aliases:    []string{"working"},
	},
	{
		Key:        "status:review",
		Status:     "review",
		Label:      "Review",
		Glyph:      "◉",
		Category:   "lane",
		ColorToken: "cyan",
		Meaning:    "Work is implemented and verified locally, awaiting review or sign-off before merge or release.",
	},
	{
		Key:        "status:needs_input",
		Status:     "needs_input",
		Label:      "Needs Input",
		Glyph:      "?",
		Category:   "pane",
		ColorToken: "orange",
		Meaning:    "Paused and waiting for your reply, approval, or decision before continuing.",
	},
	{
		Key:        "status:blocked",
		Status:     "blocked",
		Label:      "Blocked",
		Glyph:      "✗",
		Category:   "task",
		ColorToken: "rose",
		Meaning:    "Cannot proceed until a dependency, external blocker, or owner decision clears.",
	},
	{
		Key:        "status:failed",
		Status:     "failed",
		Label:      "Failed",
		Glyph:      "✗",
		Category:   "run",
		ColorToken: "crimson",
		Meaning:    "Exited with an error or failing check; inspect logs or output to diagnose.",
		Aliases:    []string{"failing", "error"},
	},
	{
		Key:        "status:merged",
		Status:     "merged",
		Label:      "Merged",
		Glyph:      "⎇",
		Category:   "lane",
		ColorToken: "teal",
		Meaning:    "Changes have been merged into the target branch.",
	},
	{
		Key:        "status:done",
		Status:     "done",
		Label:      "Done",
		Glyph:      "✓",
		Category:   "lane",
		ColorToken: "emerald",
		Meaning:    "Completed, verified, and fully closed out.",
		Aliases:    []string{"final", "summarized"},
	},
	{
		Key:        "status:passed",
		Status:     "passed",
		Label:      "Passed",
		Glyph:      "✓",
		Category:   "run",
		ColorToken: "emerald",
		Meaning:    "Pipeline run or step completed all checks with a passing result.",
		Aliases:    []string{"passing"},
	},
	{
		Key:        "status:parked",
		Status:     "parked",
		Label:      "Parked",
		Glyph:      "⏸",
		Category:   "lane",
		ColorToken: "slate",
		Meaning:    "Intentionally paused or deferred until a later wave or decision.",
		Aliases:    []string{"paused"},
	},
	{
		Key:        "status:idle",
		Status:     "idle",
		Label:      "Idle",
		Glyph:      "○",
		Category:   "pane",
		ColorToken: "slate",
		Meaning:    "Live terminal pane is open and waiting at a prompt with no active command.",
	},
	{
		Key:        "status:cancelled",
		Status:     "cancelled",
		Label:      "Cancelled",
		Glyph:      "⊘",
		Category:   "lane",
		ColorToken: "zinc",
		Meaning:    "Stopped before completion and not planned to resume.",
		Aliases:    []string{"canceled", "dismissed"},
	},
	{
		Key:        "status:exited",
		Status:     "exited",
		Label:      "Exited",
		Glyph:      "■",
		Category:   "pane",
		ColorToken: "zinc",
		Meaning:    "Process finished and exited; terminal scrollback remains inspectable.",
	},
	{
		Key:        "status:queued",
		Status:     "queued",
		Label:      "Queued",
		Glyph:      "◷",
		Category:   "run",
		ColorToken: "gold",
		Meaning:    "Scheduled and waiting for a runner slot or upstream step to finish.",
		Aliases:    []string{"pending"},
	},
	{
		Key:        "status:gate_api",
		Status:     "gate_api",
		Label:      "Approval Gate",
		Glyph:      "◉",
		Category:   "run",
		ColorToken: "magenta",
		Meaning:    "Paused at an external API or manual approval gate before advancing.",
	},
	{
		Key:        "status:draft",
		Status:     "draft",
		Label:      "Draft",
		Glyph:      "✎",
		Category:   "pr",
		ColorToken: "indigo",
		Meaning:    "Work-in-progress draft, not ready for review yet.",
	},
	{
		Key:        "status:open",
		Status:     "open",
		Label:      "Open",
		Glyph:      "◎",
		Category:   "question",
		ColorToken: "blue",
		Meaning:    "Open and awaiting response, review, or action.",
	},
	{
		Key:        "status:approved",
		Status:     "approved",
		Label:      "Approved",
		Glyph:      "✓",
		Category:   "pr",
		ColorToken: "lime",
		Meaning:    "Reviewed and approved, ready to merge or proceed.",
		Aliases:    []string{"ready"},
	},
	{
		Key:        "status:answered",
		Status:     "answered",
		Label:      "Answered",
		Glyph:      "↩",
		Category:   "question",
		ColorToken: "teal",
		Meaning:    "Question has received an answer.",
	},
	{
		Key:        "status:closed",
		Status:     "closed",
		Label:      "Closed",
		Glyph:      "⊘",
		Category:   "pr",
		ColorToken: "zinc",
		Meaning:    "Closed or resolved without merging.",
	},
	{
		Key:        "status:active",
		Status:     "active",
		Label:      "Active",
		Glyph:      "●",
		Category:   "worktree",
		ColorToken: "lime",
		Meaning:    "Currently live, checked out, or enabled.",
	},
	{
		Key:        "status:cleanup_scheduled",
		Status:     "cleanup_scheduled",
		Label:      "Cleanup Scheduled",
		Glyph:      "◷",
		Category:   "worktree",
		ColorToken: "orange",
		Meaning:    "Clean, merged worktree queued for automatic removal.",
	},
	{
		Key:        "status:removed",
		Status:     "removed",
		Label:      "Removed",
		Glyph:      "⊘",
		Category:   "worktree",
		ColorToken: "zinc",
		Meaning:    "Worktree has been removed from disk.",
	},
	{
		Key:        "status:waiting",
		Status:     "waiting",
		Label:      "Waiting",
		Glyph:      "◷",
		Category:   "signal",
		ColorToken: "gold",
		Meaning:    "Waiting on an upstream trigger, event, or timer.",
	},

	// Priorities
	{
		Key:        "priority:p0",
		Status:     "p0",
		Label:      "P0 Critical",
		Glyph:      "!",
		Category:   "priority",
		ColorToken: "amber",
		Meaning:    "Critical urgency — drop everything and address first.",
	},
	{
		Key:        "priority:p1",
		Status:     "p1",
		Label:      "P1 High",
		Glyph:      "↑",
		Category:   "priority",
		ColorToken: "blue",
		Meaning:    "High priority — important next work.",
	},
	{
		Key:        "priority:p2",
		Status:     "p2",
		Label:      "P2 Normal",
		Glyph:      "·",
		Category:   "priority",
		ColorToken: "violet",
		Meaning:    "Normal priority — standard backlog work.",
	},
	{
		Key:        "priority:p3",
		Status:     "p3",
		Label:      "P3 Low",
		Glyph:      "↓",
		Category:   "priority",
		ColorToken: "slate",
		Meaning:    "Low priority — nice to have when time permits.",
	},

	// Badges & UI Signals
	{
		Key:        "badge:star",
		Label:      "Starred",
		Glyph:      "★",
		Category:   "badge",
		ColorToken: "amber",
		Meaning:    "Starred record bookmarked for quick attention across lists.",
		Aliases:    []string{"starred", "star"},
	},
	{
		Key:        "badge:unread",
		Label:      "Unread",
		Glyph:      "●",
		Category:   "signal",
		ColorToken: "gold",
		Meaning:    "New or updated item or agent output you have not inspected yet.",
		Aliases:    []string{"unread"},
	},
	{
		Key:        "badge:pinned",
		Label:      "Pinned",
		Glyph:      "◉",
		Category:   "badge",
		ColorToken: "amber",
		Meaning:    "Inspector or page is pinned to a fixed record instead of following focus.",
		Aliases:    []string{"pinned"},
	},
	{
		Key:        "badge:open_questions",
		Label:      "Open Questions",
		Glyph:      "?",
		Category:   "question",
		ColorToken: "orange",
		Meaning:    "Unanswered agent questions waiting for your decision (g q to view).",
	},
	{
		Key:        "badge:zoomed",
		Label:      "Zoomed Pane",
		Glyph:      "⤢",
		Category:   "badge",
		ColorToken: "amber",
		Meaning:    "Focused terminal pane is zoomed to fill the workspace (press z to unzoom).",
		Aliases:    []string{"zoomed", "zoomed (z)"},
	},
	{
		Key:        "badge:pomodoro",
		Label:      "Pomodoro Timer",
		Glyph:      "◉",
		Category:   "signal",
		ColorToken: "lime",
		Meaning:    "Active focus or break Pomodoro session timer.",
	},
	{
		Key:        "badge:archived",
		Label:      "Archived",
		Glyph:      "⊘",
		Category:   "badge",
		ColorToken: "zinc",
		Meaning:    "Archived record hidden from default views; restorable at any time.",
		Aliases:    []string{"archived"},
	},
	{
		Key:        "badge:live_pty",
		Label:      "Live PTY",
		Glyph:      "▣",
		Category:   "badge",
		ColorToken: "amber",
		Meaning:    "Keyboard input is attached directly to a live terminal (" + DefaultMuxLeader + " d to detach).",
		Aliases:    []string{"live pty", "live pty (" + DefaultMuxLeader + " d)"},
	},
}

var (
	indicatorByKey    map[string]IndicatorSpec
	indicatorByStatus map[string]IndicatorSpec
	indicatorByAlias  map[string]IndicatorSpec
)

func init() {
	indicatorByKey = make(map[string]IndicatorSpec, len(canonicalIndicatorSpecs))
	indicatorByStatus = make(map[string]IndicatorSpec, len(canonicalIndicatorSpecs))
	indicatorByAlias = make(map[string]IndicatorSpec, len(canonicalIndicatorSpecs)*2)
	for _, spec := range canonicalIndicatorSpecs {
		indicatorByKey[spec.Key] = spec
		if spec.Status != "" {
			indicatorByStatus[spec.Status] = spec
			indicatorByAlias[spec.Status] = spec
		}
		indicatorByAlias[strings.ToLower(spec.Label)] = spec
		for _, alias := range spec.Aliases {
			a := strings.ToLower(strings.TrimSpace(alias))
			if a == "" {
				continue
			}
			if spec.Status != "" {
				if _, exists := indicatorByStatus[a]; !exists {
					indicatorByStatus[a] = spec
				}
			}
			if _, exists := indicatorByAlias[a]; !exists {
				indicatorByAlias[a] = spec
			}
		}
	}
}

// AllIndicatorSpecs returns a copy of all canonical indicator definitions.
func AllIndicatorSpecs() []IndicatorSpec {
	out := make([]IndicatorSpec, len(canonicalIndicatorSpecs))
	for i, sp := range canonicalIndicatorSpecs {
		sp.Aliases = slices.Clone(sp.Aliases)
		out[i] = sp
	}
	return out
}

// LookupIndicatorByKey looks up a canonical IndicatorSpec by its stable Key.
func LookupIndicatorByKey(key string) (IndicatorSpec, bool) {
	sp, ok := indicatorByKey[strings.TrimSpace(key)]
	return sp, ok
}

// LookupStatusIndicator looks up a canonical IndicatorSpec by status or priority name (case-insensitive).
func LookupStatusIndicator(status string) (IndicatorSpec, bool) {
	norm := strings.ToLower(strings.TrimSpace(status))
	if norm == "" {
		return IndicatorSpec{}, false
	}
	sp, ok := indicatorByStatus[norm]
	return sp, ok
}

// LookupExactStatusText matches an exact rendered single-token status/priority cell
// (never matching multi-word prose sentences).
func LookupExactStatusText(raw string) (IndicatorSpec, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 20 {
		return IndicatorSpec{}, false
	}
	if strings.ContainsAny(trimmed, " \t\n\r") {
		return IndicatorSpec{}, false
	}
	// Strip optional brackets like "[review]" or "[p0]".
	if len(trimmed) >= 3 && trimmed[0] == '[' && trimmed[len(trimmed)-1] == ']' {
		trimmed = trimmed[1 : len(trimmed)-1]
	}
	// Only match lowercase/underscore/alphanumeric status or priority tokens (so title-case headings
	// like "Done" tab titles or "Open" prose words aren't miscounted as raw status cells).
	for _, r := range trimmed {
		if unicode.IsUpper(r) {
			return IndicatorSpec{}, false
		}
	}
	return LookupStatusIndicator(trimmed)
}

// LookupIndicatorLabel resolves a rendered badge pill label (such as "[review]", "PINNED",
// "? 3Q", "◉ FOCUS 24:59", "ZOOMED (z)", "● running", "p0") into its IndicatorSpec.
func LookupIndicatorLabel(label string) (IndicatorSpec, bool) {
	clean := strings.TrimSpace(label)
	if clean == "" {
		return IndicatorSpec{}, false
	}
	if len(clean) >= 3 && clean[0] == '[' && clean[len(clean)-1] == ']' {
		clean = strings.TrimSpace(clean[1 : len(clean)-1])
	}
	lower := strings.ToLower(clean)

	// Dynamic top-bar / status badges with live numbers or prefixes.
	if strings.HasPrefix(lower, "? ") && strings.HasSuffix(lower, "q") || strings.HasPrefix(lower, "◆ ") && strings.Contains(lower, " new decision") {
		return LookupIndicatorByKey("badge:open_questions")
	}
	if strings.HasPrefix(lower, "◉ focus ") || strings.HasPrefix(lower, "◉ break ") || strings.HasPrefix(lower, "◉ paused ") {
		return LookupIndicatorByKey("badge:pomodoro")
	}
	if strings.HasPrefix(lower, "live pty") {
		return LookupIndicatorByKey("badge:live_pty")
	}
	if strings.HasPrefix(lower, "zoomed") {
		return LookupIndicatorByKey("badge:zoomed")
	}

	if sp, ok := indicatorByAlias[lower]; ok {
		return sp, true
	}

	// Strip a single leading glyph token (e.g. "◉ review", "✓ done", "● running", "✗ failed").
	if _, rest, hasSpace := strings.Cut(lower, " "); hasSpace {
		rest = strings.TrimSpace(rest)
		if sp, ok := indicatorByStatus[rest]; ok {
			return sp, true
		}
	}
	return IndicatorSpec{}, false
}

// DotIndicatorSpec constructs a canonical IndicatorSpec for a linked dot of the given noun kind.
func DotIndicatorSpec(kind, glyph, colorToken, status string) IndicatorSpec {
	k := strings.ToLower(strings.TrimSpace(kind))
	if k == "" {
		k = "record"
	}
	human := HumanKind(k)
	tok := strings.TrimSpace(colorToken)
	if st, ok := LookupStatusIndicator(status); ok {
		tok = st.ColorToken
	}
	if tok == "" || strings.EqualFold(tok, "focus") || strings.EqualFold(tok, "focusbg") {
		tok = "cyan"
	}
	g := strings.TrimSpace(glyph)
	if g == "" {
		g = "◆"
	}
	return IndicatorSpec{
		Key:        "dot:" + k,
		Label:      "Linked " + human,
		Glyph:      g,
		Category:   "dot",
		ColorToken: tok,
		Meaning:    "Linked " + strings.ToLower(human) + " dot connected to this record (press , / . to focus, enter to open).",
	}
}

// HumanKind is a noun kind as people read it: "Pipeline Run", "PR".
func HumanKind(kind string) string {
	parts := strings.Split(kind, "_")
	for i, part := range parts {
		runes := []rune(part)
		if len(runes) == 2 {
			parts[i] = strings.ToUpper(part)
		} else if len(runes) > 0 {
			runes[0] = unicode.ToUpper(runes[0])
			parts[i] = string(runes)
		}
	}
	return strings.Join(parts, " ")
}
