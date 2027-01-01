// Package ondone resolves optional, customizable agent on-done guidance and
// actions across task, lane, repo, release queue, project, and global settings.
package ondone

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

const (
	SettingGuidanceEnabled = "agent.on_done_guidance_enabled"
	SettingDefaultGuidance = "agent.on_done_default"
	SettingDefaultAction   = "agent.on_done_action_default"
	SettingDefaultArgs     = "agent.on_done_action_args"
)

// Query identifies the workspace context used to resolve on-done guidance and actions.
// Pure value DTO with zero mutable internal state.
type Query struct {
	TaskID    string
	LaneID    string
	PaneID    string
	RepoID    string
	QueueID   string
	ProjectID string
	Cwd       string
}

// Resolved holds the resolved on-done guidance and optional action alongside the
// resolved context IDs and provenance sources. Pure value DTO.
type Resolved struct {
	Guidance           string         `json:"guidance,omitempty"`
	GuidanceSource     string         `json:"guidanceSource,omitempty"`
	GuidanceSuppressed bool           `json:"guidanceSuppressed,omitempty"`
	Action             string         `json:"action,omitempty"`
	ActionArgs         map[string]any `json:"actionArgs,omitempty"`
	ActionSource       string         `json:"actionSource,omitempty"`
	ActionSuppressed   bool           `json:"actionSuppressed,omitempty"`
	QueueID            string         `json:"queueId,omitempty"`
	QueueTitle         string         `json:"queueTitle,omitempty"`
	RepoID             string         `json:"repoId,omitempty"`
	TaskID             string         `json:"taskId,omitempty"`
	LaneID             string         `json:"laneId,omitempty"`
	ProjectID          string         `json:"projectId,omitempty"`
}

// Resolve computes optional on-done guidance and action independently using
// pure SQLite store lookups (zero subprocesses):
//
// Precedence (most specific wins):
//  1. task (walking task -> parentId ancestors)
//  2. lane
//  3. repo
//  4. release queue linked to repo (guidance only via queue.words or fallback)
//  5. project
//  6. global settings (agent.on_done_default / agent.on_done_action_default)
//
// Setting "none" or "off" at any level suppresses lower-precedence values for that track.
func Resolve(ctx context.Context, st *store.Store, q Query) Resolved {
	out := Resolved{
		TaskID:    strings.TrimSpace(q.TaskID),
		LaneID:    strings.TrimSpace(q.LaneID),
		RepoID:    strings.TrimSpace(q.RepoID),
		QueueID:   strings.TrimSpace(q.QueueID),
		ProjectID: strings.TrimSpace(q.ProjectID),
	}
	if st == nil {
		return out
	}

	paneID := strings.TrimSpace(q.PaneID)
	cwd := strings.TrimSpace(q.Cwd)
	worktreeID := ""

	var laneRec, repoRec, queueRec, projRec domain.Record
	var hasLane, hasRepo, hasQueue, hasProj bool

	if paneID != "" {
		if pane, err := st.Get(ctx, domain.Ref{Kind: "pane", ID: paneID}); err == nil {
			out.TaskID = cmp.Or(out.TaskID, strings.TrimSpace(pane.StringProp("taskId")))
			out.LaneID = cmp.Or(out.LaneID, strings.TrimSpace(pane.StringProp("laneId")))
			worktreeID = cmp.Or(worktreeID, strings.TrimSpace(pane.StringProp("worktreeId")))
			cwd = cmp.Or(cwd, strings.TrimSpace(pane.StringProp("cwd")))
			out.ProjectID = cmp.Or(out.ProjectID, resolveRecordProjectID(ctx, st, pane))
		}
	}

	loadLane := func(id string) {
		if id == "" || hasLane {
			return
		}
		if rec, err := st.Get(ctx, domain.Ref{Kind: "lane", ID: id}); err == nil {
			laneRec, hasLane = rec, true
			out.TaskID = cmp.Or(out.TaskID, strings.TrimSpace(rec.StringProp("taskId")))
			worktreeID = cmp.Or(worktreeID, strings.TrimSpace(rec.StringProp("worktreeId")))
			out.RepoID = cmp.Or(out.RepoID, strings.TrimSpace(rec.StringProp("repoId")))
			out.ProjectID = cmp.Or(out.ProjectID, resolveRecordProjectID(ctx, st, rec))
		}
	}
	loadLane(out.LaneID)

	var tasks []domain.Record
	if out.TaskID != "" {
		visited := map[string]bool{}
		for tid := out.TaskID; tid != "" && !visited[tid]; {
			visited[tid] = true
			tk, err := st.Get(ctx, domain.Ref{Kind: "task", ID: tid})
			if err != nil {
				break
			}
			tasks = append(tasks, tk)
			out.LaneID = cmp.Or(out.LaneID, strings.TrimSpace(tk.StringProp("laneId")))
			out.RepoID = cmp.Or(out.RepoID, strings.TrimSpace(tk.StringProp("repoId")))
			out.ProjectID = cmp.Or(out.ProjectID, resolveRecordProjectID(ctx, st, tk))
			cwd = cmp.Or(cwd, strings.TrimSpace(tk.StringProp("cwd")))
			tid = strings.TrimSpace(tk.StringProp("parentId"))
		}
		loadLane(out.LaneID)
	}

	if worktreeID != "" {
		if wt, err := st.Get(ctx, domain.Ref{Kind: "worktree", ID: worktreeID}); err == nil {
			out.RepoID = cmp.Or(out.RepoID, strings.TrimSpace(wt.StringProp("repoId")))
			cwd = cmp.Or(cwd, strings.TrimSpace(wt.StringProp("path")))
		}
	}

	if out.ProjectID != "" {
		if p, err := st.Get(ctx, domain.Ref{Kind: "project", ID: out.ProjectID}); err == nil && !p.BoolProp("archived") {
			projRec, hasProj = p, true
			cwd = cmp.Or(cwd, strings.TrimSpace(p.StringProp("cwd")))
		}
	}

	if out.RepoID == "" && cwd != "" {
		out.RepoID = matchRepoByCwd(ctx, st, cwd)
	}

	if out.QueueID != "" {
		if qr, err := st.Get(ctx, domain.Ref{Kind: "queue", ID: out.QueueID}); err == nil && !qr.BoolProp("archived") {
			queueRec, hasQueue = qr, true
			out.QueueTitle = qr.Title()
			out.RepoID = cmp.Or(out.RepoID, strings.TrimSpace(qr.StringProp("repoId")))
		}
	}

	if out.RepoID != "" {
		if rr, err := st.Get(ctx, domain.Ref{Kind: "repo", ID: out.RepoID}); err == nil && !rr.BoolProp("archived") {
			repoRec, hasRepo = rr, true
			if out.ProjectID == "" {
				if pid := resolveRecordProjectID(ctx, st, rr); pid != "" {
					out.ProjectID = pid
					if p, perr := st.Get(ctx, domain.Ref{Kind: "project", ID: pid}); perr == nil && !p.BoolProp("archived") {
						projRec, hasProj = p, true
					}
				}
			}
		}
	}

	if !hasQueue && out.RepoID != "" {
		if qr, ok := findSingleReleaseQueue(ctx, st, out.RepoID); ok {
			queueRec, hasQueue = qr, true
			out.QueueID = qr.ID
			out.QueueTitle = qr.Title()
		}
	}

	// Track 1: Guidance
	resolveGuidance(ctx, st, tasks, laneRec, hasLane, repoRec, hasRepo, queueRec, hasQueue, projRec, hasProj, &out)
	// Track 2: Action + ActionArgs (independent of guidance toggle)
	resolveAction(ctx, st, tasks, laneRec, hasLane, repoRec, hasRepo, projRec, hasProj, &out)

	return out
}

func resolveGuidance(
	ctx context.Context,
	st *store.Store,
	tasks []domain.Record,
	laneRec domain.Record, hasLane bool,
	repoRec domain.Record, hasRepo bool,
	queueRec domain.Record, hasQueue bool,
	projRec domain.Record, hasProj bool,
	out *Resolved,
) {
	if !st.SettingBool(ctx, SettingGuidanceEnabled, true) {
		out.Guidance = ""
		out.GuidanceSuppressed = true
		out.GuidanceSource = "setting:" + SettingGuidanceEnabled
		return
	}
	checkRecord := func(rec domain.Record) bool {
		val := strings.TrimSpace(rec.StringProp("onDone"))
		if val == "" {
			return false
		}
		if isSuppressed(val) {
			out.Guidance = ""
			out.GuidanceSuppressed = true
			out.GuidanceSource = "suppressed:" + rec.Kind + ":" + rec.ID
			return true
		}
		out.Guidance = val
		out.GuidanceSource = rec.Kind + ":" + rec.ID
		return true
	}

	for _, tk := range tasks {
		if checkRecord(tk) {
			return
		}
	}
	if hasLane && checkRecord(laneRec) {
		return
	}
	if hasRepo && checkRecord(repoRec) {
		return
	}
	if hasQueue && !strings.EqualFold(strings.TrimSpace(queueRec.StringProp("queueKind")), "tag_work") {
		words := strings.TrimSpace(queueRec.StringProp("words"))
		if isSuppressed(words) {
			out.Guidance = ""
			out.GuidanceSuppressed = true
			out.GuidanceSource = "suppressed:queue:" + queueRec.ID
			return
		}
		if words != "" {
			out.Guidance = words
		} else {
			out.Guidance = fmt.Sprintf(
				"Repo uses release queue %q (%s). Commit when code is done and hand off via `mabu queue add --queue-id %s --handoff <file>`.",
				cmp.Or(queueRec.Title(), queueRec.ID), queueRec.ID, queueRec.ID,
			)
		}
		out.GuidanceSource = "queue:" + queueRec.ID
		return
	}
	if hasProj && checkRecord(projRec) {
		return
	}
	if def := strings.TrimSpace(st.SettingString(ctx, SettingDefaultGuidance, "")); def != "" {
		if isSuppressed(def) {
			out.Guidance = ""
			out.GuidanceSuppressed = true
			out.GuidanceSource = "suppressed:setting:" + SettingDefaultGuidance
			return
		}
		out.Guidance = def
		out.GuidanceSource = "setting:" + SettingDefaultGuidance
	}
}

func resolveAction(
	ctx context.Context,
	st *store.Store,
	tasks []domain.Record,
	laneRec domain.Record, hasLane bool,
	repoRec domain.Record, hasRepo bool,
	projRec domain.Record, hasProj bool,
	out *Resolved,
) {
	checkRecord := func(rec domain.Record) bool {
		act := strings.TrimSpace(rec.StringProp("onDoneAction"))
		if act == "" {
			return false
		}
		if isSuppressed(act) {
			out.Action = ""
			out.ActionArgs = nil
			out.ActionSuppressed = true
			out.ActionSource = "suppressed:" + rec.Kind + ":" + rec.ID
			return true
		}
		out.Action = act
		out.ActionArgs = parseArgsMap(rec.Props["onDoneArgs"])
		out.ActionSource = rec.Kind + ":" + rec.ID
		return true
	}

	for _, tk := range tasks {
		if checkRecord(tk) {
			return
		}
	}
	if hasLane && checkRecord(laneRec) {
		return
	}
	if hasRepo && checkRecord(repoRec) {
		return
	}
	if hasProj && checkRecord(projRec) {
		return
	}
	if defAct := strings.TrimSpace(st.SettingString(ctx, SettingDefaultAction, "")); defAct != "" {
		if isSuppressed(defAct) {
			out.Action = ""
			out.ActionArgs = nil
			out.ActionSuppressed = true
			out.ActionSource = "suppressed:setting:" + SettingDefaultAction
			return
		}
		out.Action = defAct
		if sRec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: SettingDefaultArgs}); err == nil {
			out.ActionArgs = parseArgsMap(sRec.Props["value"])
		}
		out.ActionSource = "setting:" + SettingDefaultAction
	}
}

func isSuppressed(v string) bool {
	s := strings.ToLower(strings.TrimSpace(v))
	return s == "none" || s == "off"
}

func resolveRecordProjectID(ctx context.Context, st *store.Store, rec domain.Record) string {
	if pid := strings.TrimSpace(rec.StringProp("projectId")); pid != "" {
		return pid
	}
	rels, err := st.Related(ctx, rec.Ref(), "")
	if err != nil {
		return ""
	}
	for _, rel := range rels {
		if rel.Edge != "in_project" && rel.Edge != "projectId" {
			continue
		}
		other := rel.To
		if other == rec.Ref() {
			other = rel.From
		}
		if other.Kind == "project" && other.ID != "" {
			return other.ID
		}
	}
	return ""
}

func findSingleReleaseQueue(ctx context.Context, st *store.Store, repoID string) (domain.Record, bool) {
	queues, err := st.List(ctx, domain.Query{Kind: "queue"})
	if err != nil {
		return domain.Record{}, false
	}
	var matches []domain.Record
	for _, qr := range queues {
		if qr.BoolProp("archived") {
			continue
		}
		if strings.TrimSpace(qr.StringProp("repoId")) != repoID {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(qr.StringProp("queueKind")), "tag_work") {
			continue
		}
		matches = append(matches, qr)
	}
	if len(matches) != 1 {
		return domain.Record{}, false
	}
	return matches[0], true
}

func matchRepoByCwd(ctx context.Context, st *store.Store, dir string) string {
	clean := canonicalPath(dir)
	if clean == "" {
		return ""
	}
	if worktrees, err := st.List(ctx, domain.Query{Kind: "worktree"}); err == nil {
		bestLen := 0
		bestRepo := ""
		for _, wt := range worktrees {
			if wt.BoolProp("archived") || wt.StringProp("status") == "removed" {
				continue
			}
			wp := canonicalPath(wt.StringProp("path"))
			if wp != "" && pathWithin(clean, wp) && len(wp) > bestLen {
				bestLen = len(wp)
				bestRepo = strings.TrimSpace(wt.StringProp("repoId"))
			}
		}
		if bestRepo != "" {
			return bestRepo
		}
	}
	if repos, err := st.List(ctx, domain.Query{Kind: "repo"}); err == nil {
		bestLen := 0
		bestRepo := ""
		for _, r := range repos {
			if r.BoolProp("archived") {
				continue
			}
			rp := canonicalPath(r.StringProp("path"))
			if rp != "" && pathWithin(clean, rp) && len(rp) > bestLen {
				bestLen = len(rp)
				bestRepo = r.ID
			}
		}
		return bestRepo
	}
	return ""
}

func canonicalPath(dir string) string {
	resolved := strings.TrimSpace(domain.ResolveCwd(dir))
	if resolved == "" {
		return ""
	}
	if abs, err := filepath.Abs(resolved); err == nil {
		resolved = abs
	}
	if real, err := filepath.EvalSymlinks(resolved); err == nil && real != "" {
		resolved = real
	}
	return filepath.Clean(resolved)
}

func pathWithin(candidate, root string) bool {
	if candidate == root {
		return true
	}
	prefix := strings.TrimSuffix(root, string(filepath.Separator)) + string(filepath.Separator)
	return strings.HasPrefix(candidate, prefix)
}

func parseArgsMap(raw any) map[string]any {
	if raw == nil {
		return nil
	}
	switch t := raw.(type) {
	case map[string]any:
		if len(t) == 0 {
			return nil
		}
		return cloneMap(t)
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return nil
		}
		var out map[string]any
		if err := json.Unmarshal([]byte(s), &out); err == nil && len(out) > 0 {
			return out
		}
	default:
		if b, err := json.Marshal(t); err == nil {
			var out map[string]any
			if err := json.Unmarshal(b, &out); err == nil && len(out) > 0 {
				return out
			}
		}
	}
	return nil
}

func cloneMap(src map[string]any) map[string]any {
	out := make(map[string]any, len(src))
	for k, v := range src {
		switch x := v.(type) {
		case map[string]any:
			out[k] = cloneMap(x)
		case []any:
			cp := make([]any, len(x))
			copy(cp, x)
			out[k] = cp
		case []string:
			out[k] = append([]string(nil), x...)
		default:
			out[k] = v
		}
	}
	return out
}
