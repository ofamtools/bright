// Package stagelog manages agent process stage logs and coordination issues.
// Each agent holds at most one active stage at a time; entering a new stage
// automatically supersedes any earlier active stage for the same agent.
package stagelog

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

const (
	Kind                      = "stage_log"
	SettingCoordinationStages = "ui.coordination_stages"

	LogKindStage = "stage"
	LogKindIssue = "issue"
	LogKindNote  = "note"

	StateActive     = "active"
	StateSuperseded = "superseded"
	StateDone       = "done"
	StateOpen       = "open"
	StateResolved   = "resolved"

	StageIdle = "idle"
)

var defaultStages = []string{
	"planning", "building", "testing", "gating", "reviewing",
	"repairing", "merging", "releasing", "blocked", "idle",
}

var severities = []string{"blocker", "error", "warn", "info"}

// EnterInput describes a process stage transition for an agent.
type EnterInput struct {
	Stage     string
	Title     string
	Body      string
	PaneID    string
	LaneID    string
	TaskID    string
	ProjectID string
	Repo      string
	Now       time.Time
}

// EnterResult is the outcome of entering a process stage.
type EnterResult struct {
	Log        domain.Record `json:"log"`
	Superseded []string      `json:"superseded,omitempty"`
	Stage      string        `json:"stage"`
	State      string        `json:"state"`
}

// IssueInput describes an issue logged during coordination.
type IssueInput struct {
	Title     string
	Severity  string
	Stage     string
	Body      string
	PaneID    string
	LaneID    string
	TaskID    string
	ProjectID string
	Repo      string
	Now       time.Time
}

// StageOptions returns the ordered process stages declared by the stage_log noun schema.
func StageOptions(ctx context.Context, st *store.Store) []string {
	if st != nil {
		if rec, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: Kind}); err == nil {
			if spec, ok := rec.NounSchema().PropertySpec("stage"); ok && len(spec.Options) > 0 {
				return slices.Clone(spec.Options)
			}
		}
	}
	return slices.Clone(defaultStages)
}

// StagesEnabled reports whether ui.coordination_stages is on (defaults to true).
func StagesEnabled(ctx context.Context, st *store.Store) bool {
	if st == nil {
		return true
	}
	rec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: SettingCoordinationStages})
	if err != nil {
		return true
	}
	if v, ok := rec.Prop("value"); ok && v != nil {
		return domain.Truthy(v)
	}
	return true
}

// Enter transitions an agent into a new process stage, automatically superseding any
// prior active stage logs held by the same pane (or lane fallback). Entering "idle"
// closes prior active stages and records the idle entry as done so no active stage remains.
func Enter(ctx context.Context, st *store.Store, in EnterInput) (EnterResult, error) {
	if st == nil {
		return EnterResult{}, errors.New("stage_log: store is nil")
	}
	stage := strings.ToLower(strings.TrimSpace(in.Stage))
	if stage == "" {
		return EnterResult{}, errors.New("stage is required")
	}
	now := nowUTC(in.Now)
	nowStr := now.Format(time.RFC3339)

	prior, err := activeStagesFor(ctx, st, in.PaneID, in.LaneID)
	if err != nil {
		return EnterResult{}, err
	}

	state := StateActive
	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = domain.StageTitle(stage)
	}
	props := map[string]any{
		"title":     title,
		"logKind":   LogKindStage,
		"stage":     stage,
		"state":     state,
		"severity":  "info",
		"startedAt": nowStr,
	}
	if stage == StageIdle {
		state = StateDone
		props["state"] = state
		props["endedAt"] = nowStr
	}
	setOptional(props, "body", strings.TrimSpace(in.Body))
	setOptional(props, "paneId", strings.TrimSpace(in.PaneID))
	setOptional(props, "laneId", strings.TrimSpace(in.LaneID))
	setOptional(props, "taskId", strings.TrimSpace(in.TaskID))
	setOptional(props, "projectId", strings.TrimSpace(in.ProjectID))
	setOptional(props, "repo", strings.TrimSpace(in.Repo))

	created, err := st.Create(ctx, Kind, "", props)
	if err != nil {
		return EnterResult{}, err
	}

	var superseded []string
	for _, old := range prior {
		if old.ID == created.ID {
			continue
		}
		patch := map[string]any{
			"state":        StateSuperseded,
			"endedAt":      nowStr,
			"supersededBy": created.ID,
		}
		if _, err := st.Patch(ctx, old.Ref(), patch); err != nil {
			return EnterResult{}, err
		}
		superseded = append(superseded, old.ID)
	}
	return EnterResult{Log: created, Superseded: superseded, Stage: stage, State: state}, nil
}

// CloseActive marks the active stage logs of a lane as done, and those of its pane that name no
// lane. Stages that the pane has in other lanes stay active.
func CloseActive(ctx context.Context, st *store.Store, paneID, laneID string, now time.Time) ([]string, error) {
	paneID, laneID = strings.TrimSpace(paneID), strings.TrimSpace(laneID)
	if st == nil || (paneID == "" && laneID == "") {
		return nil, nil
	}
	active, err := activeStages(ctx, st, func(rp, rl string) bool {
		return laneID != "" && rl == laneID || paneID != "" && rp == paneID && rl == ""
	})
	if err != nil {
		return nil, err
	}
	nowStr := nowUTC(now).Format(time.RFC3339)
	var closed []string
	for _, rec := range active {
		if _, err := st.Patch(ctx, rec.Ref(), map[string]any{"state": StateDone, "endedAt": nowStr}); err != nil {
			return closed, err
		}
		closed = append(closed, rec.ID)
	}
	return closed, nil
}

// CurrentStage returns the agent's most recent active process stage, if any.
func CurrentStage(ctx context.Context, st *store.Store, paneID, laneID string) (string, domain.Record, bool) {
	if st == nil {
		return "", domain.Record{}, false
	}
	active, err := activeStagesFor(ctx, st, paneID, laneID)
	if err != nil || len(active) == 0 {
		return "", domain.Record{}, false
	}
	slices.SortStableFunc(active, func(a, b domain.Record) int {
		return LogTime(b).Compare(LogTime(a))
	})
	return active[0].StringProp("stage"), active[0], true
}

// LogIssue records an open issue without superseding the agent's active stage.
// When Stage is omitted, it inherits the agent's current active stage automatically.
func LogIssue(ctx context.Context, st *store.Store, in IssueInput) (domain.Record, error) {
	if st == nil {
		return domain.Record{}, errors.New("stage_log: store is nil")
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return domain.Record{}, errors.New("issue title is required")
	}
	sev := strings.ToLower(strings.TrimSpace(in.Severity))
	if sev == "" {
		sev = "error"
	}
	if !slices.Contains(severities, sev) {
		return domain.Record{}, fmt.Errorf("invalid severity %q (expected one of: %s)", sev, strings.Join(severities, ", "))
	}
	stage := strings.ToLower(strings.TrimSpace(in.Stage))
	if stage == "" {
		stage, _, _ = CurrentStage(ctx, st, in.PaneID, in.LaneID)
	}
	nowStr := nowUTC(in.Now).Format(time.RFC3339)
	props := map[string]any{
		"title":     title,
		"logKind":   LogKindIssue,
		"state":     StateOpen,
		"severity":  sev,
		"startedAt": nowStr,
	}
	setOptional(props, "stage", stage)
	setOptional(props, "body", strings.TrimSpace(in.Body))
	setOptional(props, "paneId", strings.TrimSpace(in.PaneID))
	setOptional(props, "laneId", strings.TrimSpace(in.LaneID))
	setOptional(props, "taskId", strings.TrimSpace(in.TaskID))
	setOptional(props, "projectId", strings.TrimSpace(in.ProjectID))
	setOptional(props, "repo", strings.TrimSpace(in.Repo))
	return st.Create(ctx, Kind, "", props)
}

// ResolveIssue marks an issue stage_log as resolved and appends an optional note.
func ResolveIssue(ctx context.Context, st *store.Store, id, note string, now time.Time) (domain.Record, error) {
	if st == nil {
		return domain.Record{}, errors.New("stage_log: store is nil")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return domain.Record{}, errors.New("stage_log id is required")
	}
	rec, err := st.Get(ctx, domain.Ref{Kind: Kind, ID: id})
	if err != nil {
		rec, err = st.ResolveRef(ctx, Kind, id)
		if err != nil {
			return domain.Record{}, err
		}
	}
	patch := map[string]any{
		"state":   StateResolved,
		"endedAt": nowUTC(now).Format(time.RFC3339),
	}
	if note = strings.TrimSpace(note); note != "" {
		if body := strings.TrimSpace(rec.StringProp("body")); body != "" {
			patch["body"] = body + "\n\nResolution: " + note
		} else {
			patch["body"] = note
		}
	}
	return st.Patch(ctx, rec.Ref(), patch)
}

func activeStagesFor(ctx context.Context, st *store.Store, paneID, laneID string) ([]domain.Record, error) {
	paneID, laneID = strings.TrimSpace(paneID), strings.TrimSpace(laneID)
	if paneID == "" && laneID == "" {
		return nil, nil
	}
	return activeStages(ctx, st, func(rp, rl string) bool {
		if paneID == "" {
			return rl == laneID
		}
		return rp == paneID || rp == "" && laneID != "" && rl == laneID
	})
}

// activeStages lists the active stage logs whose pane and lane match.
func activeStages(ctx context.Context, st *store.Store, match func(paneID, laneID string) bool) ([]domain.Record, error) {
	all, err := st.List(ctx, domain.Query{Kind: Kind, Limit: 2000})
	if err != nil {
		return nil, err
	}
	var out []domain.Record
	for _, rec := range all {
		if rec.StringProp("logKind") != LogKindStage || rec.StringProp("state") != StateActive {
			continue
		}
		if match(rec.StringProp("paneId"), rec.StringProp("laneId")) {
			out = append(out, rec)
		}
	}
	return out, nil
}

func setOptional(props map[string]any, key, val string) {
	if val != "" {
		props[key] = val
	}
}

func nowUTC(t time.Time) time.Time {
	if t.IsZero() {
		return time.Now().UTC()
	}
	return t.UTC()
}

// LogTime returns the parsed startedAt timestamp of a stage_log record, falling back to UpdatedAt/CreatedAt.
func LogTime(rec domain.Record) time.Time {
	if s := rec.StringProp("startedAt"); s != "" {
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return t
		}
	}
	return cmp.Or(rec.UpdatedAt, rec.CreatedAt)
}

// SeverityRank returns the display sort order for an issue severity (0 = blocker .. 3 = info).
func SeverityRank(sev string) int {
	if i := slices.Index(severities, strings.ToLower(strings.TrimSpace(sev))); i >= 0 {
		return i
	}
	return len(severities)
}
