package app

import (
	"cmp"
	"context"
	"strings"

	"bright/internal/dispatch"
	"bright/internal/domain"
)

// cascadeIncomingSummaryRefresh schedules debounced, rate-limited, non-blocking refreshes
// for any linked task and active lanes after an incoming turn summary completes.
func (a *App) cascadeIncomingSummaryRefresh(ctx context.Context, paneID string, tr domain.Record) {
	if a.store == nil || a.summarizer == nil || ctx.Err() != nil {
		return
	}
	taskID := strings.TrimSpace(tr.StringProp("taskId"))
	laneID := strings.TrimSpace(tr.StringProp("laneId"))
	if paneID != "" && (taskID == "" || laneID == "") {
		if paneRec, err := a.store.Get(ctx, domain.Ref{Kind: "pane", ID: paneID}); err == nil {
			taskID = cmp.Or(taskID, strings.TrimSpace(paneRec.StringProp("taskId")))
			laneID = cmp.Or(laneID, strings.TrimSpace(paneRec.StringProp("laneId")))
		}
	}
	if taskID != "" {
		a.scheduleScopeSummaryRefresh(domain.SummaryScopeTask, taskID)
	}
	for _, lid := range dispatch.FindActiveLanesForTurn(ctx, a.store, taskID, paneID, laneID) {
		a.scheduleScopeSummaryRefresh(domain.SummaryScopeLane, lid)
	}
}

func (a *App) scheduleScopeSummaryRefresh(scope, targetID string) {
	if a.store == nil || a.summarizer == nil || scope == "" || targetID == "" {
		return
	}
	a.summarizer.scheduleScope(scope, targetID, defaultScopeRefreshDebounce, defaultScopeRefreshCooldown, a.writeAutoScopeSummary)
}

func (a *App) writeAutoScopeSummary(scope, targetID string) {
	if a.store == nil || scope == "" || targetID == "" {
		return
	}
	ctx := a.summarizerContext()
	if ctx.Err() != nil {
		return
	}
	cfg := dispatch.LoadSummaryConfig(ctx, a.store)
	if cfg.Mode == domain.SummaryModeOff || !cfg.AutoSummarize {
		return
	}
	var updated bool
	switch scope {
	case domain.SummaryScopeTask:
		_, updated, _ = dispatch.UpsertTaskSummaryReportHeuristic(ctx, a.store, targetID)
	case domain.SummaryScopeLane:
		_, updated, _ = dispatch.UpsertLaneSummaryReportHeuristic(ctx, a.store, targetID)
	}
	if updated {
		a.markDirty()
	}
}

// OnOutgoingAgentPrompt runs fast, non-blocking outgoing prompt summarization and auto-tagging
// whenever a user sends a prompt to an agent (via task.send_prompt, pane.send, or turn.reply).
// Safe to call from UI paths: executes asynchronously on the debouncer's tracked worker group
// and schedules rate-limited refreshes for linked tasks and active lanes.
func (a *App) OnOutgoingAgentPrompt(turnID, taskID, paneID string) {
	if a.store == nil {
		return
	}
	run := func(ctx context.Context) {
		res := dispatch.AutoTagAndSummarizeOutgoing(ctx, a.store, turnID, taskID, paneID)
		if res.Skipped || ctx.Err() != nil {
			return
		}
		cfg := dispatch.LoadSummaryConfig(ctx, a.store)
		if cfg.Mode != domain.SummaryModeOff && cfg.AutoSummarize {
			resolvedTaskID := strings.TrimSpace(taskID)
			resolvedLaneID := ""
			if tid := strings.TrimSpace(turnID); tid != "" {
				if tr, err := a.store.Get(ctx, domain.Ref{Kind: "turn", ID: tid}); err == nil {
					resolvedTaskID = cmp.Or(resolvedTaskID, strings.TrimSpace(tr.StringProp("taskId")))
					resolvedLaneID = cmp.Or(resolvedLaneID, strings.TrimSpace(tr.StringProp("laneId")))
					paneID = cmp.Or(strings.TrimSpace(paneID), strings.TrimSpace(tr.StringProp("paneId")))
				}
			}
			if resolvedTaskID != "" {
				a.scheduleScopeSummaryRefresh(domain.SummaryScopeTask, resolvedTaskID)
			}
			for _, lid := range dispatch.FindActiveLanesForTurn(ctx, a.store, resolvedTaskID, paneID, resolvedLaneID) {
				a.scheduleScopeSummaryRefresh(domain.SummaryScopeLane, lid)
			}
		}
		if res.PromptSummary != "" || len(res.TaggedRefs) > 0 {
			a.markDirty()
		}
	}
	if a.summarizer != nil {
		a.summarizer.runAsync(run)
		return
	}
	run(context.Background())
}
