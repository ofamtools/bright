package release

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

type releasedTarget struct{ laneID, paneID, taskID, branch, commit string }

// HasRelease reports whether the release book tracks a release record for runID.
func (b *Book) HasRelease(ctx context.Context, runID string) bool {
	if b == nil || b.store == nil || strings.TrimSpace(runID) == "" || !b.on(ctx) {
		return false
	}
	runs, _, err := b.chain(ctx, runID)
	if err != nil || len(runs) == 0 {
		return false
	}
	_, ok, err := b.ofChain(ctx, runs)
	return err == nil && ok
}

// CompleteAgentTasksForRelease advances linked handed_in or in_review agent_task records to done
// when parts go out in rel, respecting agent_tasks.auto_done_on_release.
func CompleteAgentTasksForRelease(ctx context.Context, st *store.Store, rel domain.Record, parts []domain.Record, at time.Time) error {
	return CompleteAgentTasksForEntries(ctx, st, cmp.Or(rel.StringProp("tag"), rel.StringProp("version")), rel.StringProp("commit"), parts, rel.Ref(), at)
}

// CompleteAgentTasksForEntries advances linked handed_in or in_review agent_task records to done
// for released queue_entry or release_part records.
func CompleteAgentTasksForEntries(ctx context.Context, st *store.Store, tag, commit string, records []domain.Record, relRef domain.Ref, at time.Time) error {
	if st == nil || len(records) == 0 || !st.SettingBool(ctx, domain.AgentTasksAutoDoneOnReleaseSetting, true) {
		return nil
	}
	var targets []releasedTarget
	for _, rec := range records {
		t := releasedTarget{
			laneID: strings.TrimSpace(rec.StringProp("laneId")),
			paneID: strings.TrimSpace(rec.StringProp("paneId")),
			taskID: strings.TrimSpace(rec.StringProp("taskId")),
			branch: strings.TrimSpace(rec.StringProp("branch")),
			commit: strings.TrimSpace(cmp.Or(rec.StringProp("readyCommit"), rec.StringProp("commit"))),
		}
		if t.laneID != "" || t.paneID != "" || t.taskID != "" {
			targets = append(targets, t)
		}
	}
	if len(targets) == 0 {
		return nil
	}
	agentTasks, err := st.List(ctx, domain.Query{Kind: "agent_task"})
	if err != nil || len(agentTasks) == 0 {
		return err
	}
	if at.IsZero() {
		at = time.Now()
	}
	nowStr := at.UTC().Format(time.RFC3339Nano)
	var failed []error
	for _, rec := range agentTasks {
		status := domain.AgentTaskStatusOf(rec)
		if status != domain.AgentTaskHandedIn && status != domain.AgentTaskInReview {
			continue
		}
		matched, ok := matchReleasedTarget(ctx, st, rec, targets)
		if !ok {
			continue
		}
		updates := append(domain.ParseAgentTaskUpdates(rec), domain.AgentTaskUpdate{
			At:      nowStr,
			PaneID:  cmp.Or(matched.paneID, rec.StringProp("paneId")),
			Status:  domain.AgentTaskDone,
			Summary: formatReleaseDoneSummary(tag, cmp.Or(commit, matched.commit), matched.branch),
		})
		if _, perr := st.Patch(ctx, rec.Ref(), map[string]any{"agentStatus": string(domain.AgentTaskDone), "updates": updates}); perr != nil {
			failed = append(failed, perr)
			continue
		}
		if !relRef.IsZero() {
			_, _ = st.Relate(ctx, rec.Ref(), "released_in", relRef, nil)
		}
	}
	return errors.Join(failed...)
}

func matchReleasedTarget(ctx context.Context, st *store.Store, rec domain.Record, targets []releasedTarget) (releasedTarget, bool) {
	atLane, atPane, atTask := strings.TrimSpace(rec.StringProp("laneId")), strings.TrimSpace(rec.StringProp("paneId")), strings.TrimSpace(rec.StringProp("taskId"))
	for _, t := range targets {
		if (atLane != "" && atLane == t.laneID) || (atPane != "" && atPane == t.paneID) {
			return t, true
		}
	}
	if atTask == "" {
		return releasedTarget{}, false
	}
	for _, t := range targets {
		if atTask == t.taskID && agentTaskMatchesBranch(ctx, st, rec, atLane, atTask, t.branch) {
			return t, true
		}
	}
	return releasedTarget{}, false
}

func agentTaskMatchesBranch(ctx context.Context, st *store.Store, rec domain.Record, laneID, taskID, branch string) bool {
	if branch == "" {
		return true
	}
	if laneID != "" {
		if lane, err := st.Get(ctx, domain.Ref{Kind: "lane", ID: laneID}); err == nil && strings.TrimSpace(lane.StringProp("branch")) == branch {
			return true
		}
	}
	if task, err := st.Get(ctx, domain.Ref{Kind: "task", ID: taskID}); err == nil && strings.TrimSpace(task.StringProp("branch")) == branch {
		return true
	}
	for _, tag := range domain.RecordStringSlice(rec.Props["tags"]) {
		if strings.TrimSpace(tag) == branch {
			return true
		}
	}
	if strings.Contains(rec.Title(), branch) || strings.Contains(rec.StringProp("request"), branch) {
		return true
	}
	for _, u := range domain.ParseAgentTaskUpdates(rec) {
		if strings.Contains(u.Summary, branch) {
			return true
		}
	}
	for _, ev := range domain.ParseAgentTaskEvidence(rec) {
		if strings.Contains(ev.Prompt, branch) || strings.Contains(ev.Quote, branch) || strings.Contains(ev.Highlight, branch) {
			return true
		}
	}
	return false
}

func formatReleaseDoneSummary(tag, commit, branch string) string {
	shortSHA := strings.TrimSpace(commit)
	if len(shortSHA) > 7 {
		shortSHA = shortSHA[:7]
	}
	switch {
	case tag != "" && shortSHA != "":
		return fmt.Sprintf("Released in %s (%s)", tag, shortSHA)
	case tag != "":
		return fmt.Sprintf("Released in %s", tag)
	case shortSHA != "":
		return fmt.Sprintf("Released (%s)", shortSHA)
	case branch != "":
		return fmt.Sprintf("Released branch %s", branch)
	default:
		return "Released"
	}
}
