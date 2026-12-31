package signals

import (
	"context"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func isAgentTaskTransitionState(state string) bool {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "needs_input", "error", "failed", "exited":
		return true
	default:
		return false
	}
}

func nextAgentTaskStatus(evState, response string) (domain.AgentTaskStatus, bool) {
	state := strings.ToLower(strings.TrimSpace(evState))
	response = strings.TrimSpace(response)
	switch state {
	case "running", "working":
		return "", false
	case "needs_input":
		return domain.AgentTaskNeedsYou, true
	case "error", "failed":
		return domain.AgentTaskFailed, true
	}
	if response != "" {
		if responseAsksOwner(response) {
			return domain.AgentTaskNeedsYou, true
		}
		return domain.AgentTaskDone, true
	}
	if state == "exited" {
		return domain.AgentTaskDone, true
	}
	return "", false
}

// responseAsksOwner reports whether the agent's final non-empty line ends with a question for the owner.
func responseAsksOwner(response string) bool {
	lines := strings.Split(strings.TrimSpace(response), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		line = strings.TrimRight(line, " \t*_~`\"'”’)]}")
		return strings.HasSuffix(line, "?")
	}
	return false
}

func summarizeAgentTaskResponse(response string, status domain.AgentTaskStatus) string {
	joined := strings.Join(strings.Fields(strings.TrimSpace(response)), " ")
	if joined != "" {
		if r := []rune(joined); len(r) > 240 {
			return string(r[:239]) + "…"
		}
		return joined
	}
	switch status {
	case domain.AgentTaskNeedsYou:
		return "Agent needs input."
	case domain.AgentTaskFailed:
		return "Agent turn failed."
	case domain.AgentTaskDone:
		return "Agent finished."
	default:
		return status.Label()
	}
}

func mergeAgentTaskHookUpdate(updates []domain.AgentTaskUpdate, entry domain.AgentTaskUpdate) ([]domain.AgentTaskUpdate, bool) {
	if entry.TurnID != "" {
		for i := len(updates) - 1; i >= 0; i-- {
			if updates[i].TurnID == entry.TurnID {
				if updates[i].Status == entry.Status && updates[i].Summary == entry.Summary {
					return updates, false
				}
				next := slices.Clone(updates)
				next[i] = entry
				return next, true
			}
		}
	} else if n := len(updates); n > 0 {
		last := updates[n-1]
		if last.TurnID == "" && last.Status == entry.Status && last.Summary == entry.Summary {
			return updates, false
		}
	}
	return append(slices.Clone(updates), entry), true
}

func (e *Extractor) linkedAgentTasks(ctx context.Context, paneID string) []domain.Record {
	seen := map[string]bool{}
	var out []domain.Record
	add := func(rec domain.Record) {
		if rec.Kind != "agent_task" || rec.ID == "" || seen[rec.ID] || rec.BoolProp("archived") {
			return
		}
		seen[rec.ID] = true
		out = append(out, rec)
	}
	if byPane, err := e.store.List(ctx, domain.Query{Kind: "agent_task", Filters: map[string]string{"paneId": paneID}}); err == nil {
		for _, rec := range byPane {
			add(rec)
		}
	}
	if rels, err := e.store.Related(ctx, domain.Ref{Kind: "pane", ID: paneID}, ""); err == nil {
		for _, rel := range rels {
			other := rel.To
			if other.Kind == "pane" && other.ID == paneID {
				other = rel.From
			}
			if other.Kind != "agent_task" || other.ID == "" || seen[other.ID] {
				continue
			}
			if rec, err := e.store.Get(ctx, other); err == nil {
				add(rec)
			}
		}
	}
	return out
}

// autoUpdateSpawnedAgentTasks deterministically syncs status and progress updates on active
// agent_task records linked to pane (via paneId or a relation) when a hook finishes a turn,
// requests input, fails, or exits.
func (e *Extractor) autoUpdateSpawnedAgentTasks(ctx context.Context, pane domain.Record, evState, response, turnID string) {
	if e.store == nil || pane.ID == "" {
		return
	}
	if !e.store.SettingBool(ctx, domain.AutoUpdateSpawnedAgentTasksSetting, true) {
		return
	}
	nextStatus, ok := nextAgentTaskStatus(evState, response)
	if !ok {
		return
	}
	candidates := e.linkedAgentTasks(ctx, pane.ID)
	if len(candidates) == 0 {
		return
	}
	nowStr := e.now().UTC().Format(time.RFC3339Nano)
	entry := domain.AgentTaskUpdate{
		At:      nowStr,
		TurnID:  turnID,
		PaneID:  pane.ID,
		Status:  nextStatus,
		Summary: summarizeAgentTaskResponse(response, nextStatus),
	}
	autoCtx := store.Automatic(ctx)
	for _, rec := range candidates {
		status := domain.AgentTaskStatusOf(rec)
		sameTurnNeedsYou := status == domain.AgentTaskNeedsYou && turnID != "" && rec.StringProp("lastTurnId") == turnID
		if status != domain.AgentTaskRequested && status != domain.AgentTaskWorking && !sameTurnNeedsYou {
			continue
		}
		updates, changed := mergeAgentTaskHookUpdate(domain.ParseAgentTaskUpdates(rec), entry)
		if !changed && status == nextStatus {
			continue
		}
		patch := map[string]any{
			"agentStatus": string(nextStatus),
			"updates":     updates,
			"unread":      true,
		}
		if turnID != "" {
			patch["lastTurnId"] = turnID
		}
		_, _ = e.store.Patch(autoCtx, rec.Ref(), patch)
	}
}

// autoResumeSpawnedAgentTasks transitions linked agent_task records waiting on the owner
// (needs_you) or not yet started (requested) back to working when a follow-up prompt is sent.
func (e *Extractor) autoResumeSpawnedAgentTasks(ctx context.Context, pane domain.Record, turnID string) {
	if e.store == nil || pane.ID == "" {
		return
	}
	if !e.store.SettingBool(ctx, domain.AutoUpdateSpawnedAgentTasksSetting, true) {
		return
	}
	candidates := e.linkedAgentTasks(ctx, pane.ID)
	if len(candidates) == 0 {
		return
	}
	autoCtx := store.Automatic(ctx)
	for _, rec := range candidates {
		status := domain.AgentTaskStatusOf(rec)
		if status != domain.AgentTaskNeedsYou && status != domain.AgentTaskRequested {
			continue
		}
		patch := map[string]any{
			"agentStatus": string(domain.AgentTaskWorking),
		}
		if turnID != "" {
			patch["lastTurnId"] = turnID
		}
		_, _ = e.store.Patch(autoCtx, rec.Ref(), patch)
	}
}
