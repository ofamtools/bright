package domain

import "strings"

// LaneState is an immutable value object representing a lane's lifecycle status.
// Construction preserves the raw value; every query derives its answer purely from
// one canonical metadata table without mutation.
type LaneState struct {
	raw       string
	canonical string
}

type laneStateSpec struct {
	canonical  string
	open       bool
	active     bool
	running    bool
	workDone   bool
	merged     bool
	attention  bool
	rank       int
	glyph      string
	colorToken string
}

// laneStateTable is the single source of truth for lane lifecycle semantics.
// Progression matches store/seed.go and gittrack/links.go: done precedes merged.
var laneStateTable = map[string]laneStateSpec{
	"planned":     {canonical: "planned", open: true, active: true, rank: 2, glyph: "▫", colorToken: "indigo"},
	"running":     {canonical: "running", open: true, active: true, running: true, rank: 0, glyph: "●", colorToken: "amber"},
	"working":     {canonical: "running", open: true, active: true, running: true, rank: 0, glyph: "●", colorToken: "amber"},
	"active":      {canonical: "running", open: true, active: true, running: true, rank: 0, glyph: "●", colorToken: "amber"},
	"review":      {canonical: "review", open: true, active: true, attention: true, rank: 1, glyph: "◉", colorToken: "cyan"},
	"blocked":     {canonical: "blocked", open: true, active: true, attention: true, rank: 1, glyph: "✗", colorToken: "rose"},
	"failed":      {canonical: "failed", open: true, active: true, attention: true, rank: 1, glyph: "✗", colorToken: "crimson"},
	"needs_input": {canonical: "needs_input", open: true, active: true, attention: true, rank: 1, glyph: "?", colorToken: "orange"},
	"done":        {canonical: "done", open: false, active: false, workDone: true, rank: 4, glyph: "✓", colorToken: "emerald"},
	"passed":      {canonical: "passed", open: false, active: false, workDone: true, rank: 4, glyph: "✓", colorToken: "emerald"},
	"merged":      {canonical: "merged", open: false, active: false, workDone: true, merged: true, rank: 5, glyph: "⎇", colorToken: "teal"},
	"parked":      {canonical: "parked", open: false, active: true, rank: 3, glyph: "⏸", colorToken: "slate"},
	"paused":      {canonical: "parked", open: false, active: true, rank: 3, glyph: "⏸", colorToken: "slate"},
	"cancelled":   {canonical: "cancelled", open: false, active: false, rank: 6, glyph: "⊘", colorToken: "zinc"},
	"canceled":    {canonical: "cancelled", open: false, active: false, rank: 6, glyph: "⊘", colorToken: "zinc"},
}

// ParseLaneState normalizes raw into a canonical LaneState while preserving the raw string.
func ParseLaneState(raw string) LaneState {
	norm := strings.ToLower(strings.TrimSpace(raw))
	if spec, ok := laneStateTable[norm]; ok {
		return LaneState{raw: raw, canonical: spec.canonical}
	}
	if norm == "" {
		return LaneState{raw: raw, canonical: "planned"}
	}
	return LaneState{raw: raw, canonical: norm}
}

// LaneStateOf returns the LaneState of a lane or run record.
func LaneStateOf(r Record) LaneState { return ParseLaneState(LaneStatus(r)) }

func (s LaneState) spec() laneStateSpec {
	if sp, ok := laneStateTable[s.canonical]; ok {
		return sp
	}
	return laneStateSpec{canonical: s.canonical, open: true, active: true, rank: 7, glyph: "○", colorToken: "slate"}
}

// Raw returns the original unnormalized status string.
func (s LaneState) Raw() string { return s.raw }

// String returns the canonical status name.
func (s LaneState) String() string { return s.canonical }

// Open reports whether this lane is still open work (not done, merged, parked, or cancelled).
func (s LaneState) Open() bool { return s.spec().open }

// Active reports whether this lane is eligible for ongoing turn/summary activity.
func (s LaneState) Active() bool { return s.spec().active }

// Running reports whether this lane is actively executing right now.
func (s LaneState) Running() bool { return s.spec().running }

// WorkDone reports whether implementation work is finished (done, passed, or merged).
func (s LaneState) WorkDone() bool { return s.spec().workDone }

// Merged reports whether the lane's work has landed in the target branch (merged only).
func (s LaneState) Merged() bool { return s.spec().merged }

// Cancelled reports whether the lane was cancelled.
func (s LaneState) Cancelled() bool { return s.canonical == "cancelled" }

// Attention reports whether the lane needs owner or reviewer attention.
func (s LaneState) Attention() bool { return s.spec().attention }

// Rank returns the display urgency rank (lower sorts earlier).
func (s LaneState) Rank() int { return s.spec().rank }

// Glyph returns the canonical indicator glyph for this status.
func (s LaneState) Glyph() string { return s.spec().glyph }

// ColorToken returns the semantic color token for this status.
func (s LaneState) ColorToken() string { return s.spec().colorToken }

// ArchiveSatisfied reports whether this single lane satisfies the archive policy.
// `done` NEVER satisfies archival under either policy: only `merged`
// (and optionally `cancelled` sublanes) qualify.
func (s LaneState) ArchiveSatisfied(allowCancelled bool) bool {
	if s.Merged() {
		return true
	}
	return allowCancelled && s.Cancelled()
}
