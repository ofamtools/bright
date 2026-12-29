package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"syscall"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/workers"
)

func listKind(ctx context.Context, st *store.Store, kind string) []domain.Record {
	return workers.ListKind(ctx, st, kind)
}

func settingString(ctx context.Context, st *store.Store, id string) (string, bool) {
	return workers.SettingString(ctx, st, id)
}

func settingBool(ctx context.Context, st *store.Store, id string, defaultVal bool) bool {
	return workers.SettingBool(ctx, st, id, defaultVal)
}

// forSender remembers who ran an action, for the AI calls that it leads to.
func (d *Dispatcher) forSender(ctx context.Context) context.Context {
	name, pane := d.sender(ctx)
	return workers.WithAsker(ctx, name, pane)
}

// UpsertPaneSummaryReport forwards to workers.UpsertPaneSummaryReport.
func UpsertPaneSummaryReport(ctx context.Context, st *store.Store, paneID string) (domain.Record, bool, error) {
	return workers.UpsertPaneSummaryReport(ctx, st, paneID)
}

// MarkSummaryRead forwards to workers.MarkSummaryRead.
func MarkSummaryRead(ctx context.Context, st *store.Store, reportID string, read bool) (domain.Record, int, error) {
	return workers.MarkSummaryRead(ctx, st, reportID, read)
}

// IsSummaryIgnored forwards to workers.IsSummaryIgnored.
func IsSummaryIgnored(ctx context.Context, st *store.Store, sourceKind, sourceID string) bool {
	return workers.IsSummaryIgnored(ctx, st, sourceKind, sourceID)
}

// RunTodaySweep forwards to workers.RunTodaySweep.
func RunTodaySweep(ctx context.Context, st *store.Store, now time.Time) (map[string]any, error) {
	return workers.RunTodaySweep(ctx, st, now)
}

func (d *Dispatcher) requireRecordByID(ctx context.Context, kind string, args map[string]any) (domain.Record, error) {
	id := strArg(args, "id")
	if id == "" {
		return domain.Record{}, errors.New("id is required")
	}
	return d.store.Get(ctx, domain.Ref{Kind: kind, ID: id})
}

func (d *Dispatcher) summarizeAgain(ctx context.Context, id string, now time.Time) (Result, error) {
	turn, err := d.store.Get(ctx, domain.Ref{Kind: "turn", ID: id})
	if err != nil {
		return Result{}, err
	}
	said, err := workers.NewTurnSummarizer(d.store).Queue(d.forSender(ctx), turn, now)
	if err != nil {
		return Result{}, fmt.Errorf("not made again: %w", err)
	}
	return Result{Message: said}, nil
}

func (d *Dispatcher) dispatchSummaryAndServiceAction(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	switch actionID {
	case "service.create":
		title, url, port, pid := strArg(args, "title"), strArg(args, "url"), intArg(args, "port"), intArg(args, "pid")
		if title == "" {
			if port > 0 {
				title = fmt.Sprintf("Service :%d", port)
			} else {
				title = cmp.Or(url, "Local Service")
			}
		}
		paneID, taskID, projID := strArg(args, "paneId"), strArg(args, "taskId"), strArg(args, "projectId")
		rec, err := d.store.Create(ctx, "service", strArg(args, "id"), map[string]any{
			"title": title, "url": url, "port": port, "pid": pid, "command": strArg(args, "command"),
			"status": cmp.Or(strArg(args, "status"), "running"), "paneId": paneID, "taskId": taskID, "projectId": projID,
		})
		if err != nil {
			return Result{}, err
		}
		paneID = strings.TrimSpace(rec.StringProp("paneId"))
		if paneID != "" {
			_, _ = d.store.Relate(ctx, domain.Ref{Kind: "pane", ID: paneID}, "runs_service", rec.Ref(), nil)
			_, _, _ = workers.UpsertPaneSummaryReport(ctx, d.store, paneID)
		}
		if taskID != "" {
			_, _ = d.store.Relate(ctx, domain.Ref{Kind: "task", ID: taskID}, "has_artifact", rec.Ref(), nil)
		}
		d.applyInheritedProjects(ctx, rec, parseStringListArg(projID), domain.Ref{Kind: "task", ID: taskID}, domain.Ref{Kind: "pane", ID: paneID})
		if fresh, ferr := d.store.Get(ctx, rec.Ref()); ferr == nil {
			rec = fresh
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Registered service %s (%s)", rec.Title(), cmp.Or(url, "running")), Done: rec}, nil

	case "service.stop":
		rec, err := d.requireRecordByID(ctx, "service", args)
		if err != nil {
			return Result{}, err
		}
		if pid := rec.IntProp("pid"); pid > 1 {
			_ = syscall.Kill(pid, syscall.SIGTERM)
		}
		updated, err := d.store.SetProperty(ctx, rec.Ref(), "status", "stopped")
		if err != nil {
			return Result{}, err
		}
		if paneID := rec.StringProp("paneId"); paneID != "" {
			_, _, _ = workers.UpsertPaneSummaryReport(ctx, d.store, paneID)
		}
		return Result{ActionID: actionID, Message: "Stopped service " + updated.Title(), Done: updated}, nil

	case "service.ask_stop":
		rec, err := d.requireRecordByID(ctx, "service", args)
		if err != nil {
			return Result{}, err
		}
		paneID := rec.StringProp("paneId")
		if paneID == "" {
			return Result{}, fmt.Errorf("service %s has no owning pane", rec.Title())
		}
		prompt := fmt.Sprintf("Please stop the running service %s (%s) and confirm once it has stopped.", rec.Title(), cmp.Or(rec.StringProp("url"), rec.StringProp("command")))
		if d.mux != nil {
			sending, err := d.SendToPane(ctx, PaneText{PaneID: paneID, Text: prompt})
			if err != nil {
				return Result{}, fmt.Errorf("send stop request to %s: %w", d.paneName(ctx, paneID), err)
			}
			if !sending.Sent {
				return sending.result(actionID), nil
			}
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Asked pane %s to stop %s", paneID, rec.Title()), Done: rec}, nil

	case "summary.refresh":
		return d.dispatchSummaryRefresh(ctx, actionID, args)

	case "summary.mark_read", "summary.toggle_read":
		rec, err := d.requireRecordByID(ctx, "summary_report", args)
		if err != nil {
			return Result{}, err
		}
		targetRead := actionID != "summary.toggle_read" || !rec.BoolProp("read")
		updated, turnsMarked, err := workers.MarkSummaryRead(ctx, d.store, rec.ID, targetRead)
		if err != nil {
			return Result{}, err
		}
		if targetRead {
			return Result{ActionID: actionID, Message: fmt.Sprintf("Marked read: %s (%d turn(s) marked read)", updated.Title(), turnsMarked), Done: updated}, nil
		}
		return Result{ActionID: actionID, Message: "Marked unread: " + updated.Title(), Done: updated}, nil

	case "summary.dont_care", "summary.care":
		addIgnore := actionID == "summary.dont_care"
		scope, sourceKind, sourceID := strings.ToLower(strings.TrimSpace(strArg(args, "scope"))), strings.ToLower(strings.TrimSpace(strArg(args, "sourceKind"))), strings.TrimSpace(strArg(args, "sourceId"))
		if id := strArg(args, "id"); id != "" && sourceKind == "" {
			if rec, err := d.store.Get(ctx, domain.Ref{Kind: "summary_report", ID: id}); err == nil {
				sourceKind, sourceID = rec.StringProp("sourceKind"), rec.StringProp("sourceId")
			}
		}
		if sourceKind == "" {
			return Result{}, errors.New("sourceKind or id is required")
		}
		settingID, val := "summary.ignored_types", sourceKind
		if scope == "source" && sourceID != "" {
			settingID, val = "summary.ignored_sources", sourceKind+":"+sourceID
		}
		list, err := workers.UpdateSettingCSV(ctx, d.store, settingID, val, addIgnore)
		if err != nil {
			return Result{}, err
		}
		verb := "Re-enabled"
		if addIgnore {
			verb = "Ignored (don't care)"
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%s %s in summaries", verb, val), Done: list}, nil

	case "today.sweep":
		res, err := workers.RunTodaySweep(ctx, d.store, time.Now())
		if err != nil {
			return Result{}, err
		}
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("Today sweep: %d turn(s) swept, %d skipped, %d report(s), %d Today task(s) updated", res["sweptTurns"], res["skippedAlreadySwept"], res["reportsUpdated"], res["todayTasksUpdated"]),
			Done:     res,
		}, nil
	}
	return Result{}, fmt.Errorf("unknown summary/service action %q", actionID)
}

func (d *Dispatcher) dispatchSummaryRefresh(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	scope, targetID := domain.NormalizeSummaryScope(strArg(args, "scope")), cmp.Or(strArg(args, "targetId"), strArg(args, "id"))
	if scope == "" {
		for _, cand := range [][2]string{{domain.SummaryScopeTurn, "turnId"}, {domain.SummaryScopeTask, "taskId"}, {domain.SummaryScopeLane, "laneId"}, {domain.SummaryScopeProject, "projectId"}, {domain.SummaryScopePane, "paneId"}} {
			if v := strArg(args, cand[1]); v != "" {
				scope, targetID = cand[0], v
				break
			}
		}
	} else if targetID == "" {
		targetID = cmp.Or(strArg(args, "paneId"), strArg(args, "turnId"), strArg(args, "taskId"), strArg(args, "laneId"), strArg(args, "projectId"))
	}
	if scope != "" && targetID != "" {
		res, err := workers.Summarize(ctx, d.store, workers.SummaryRequest{
			Scope: scope, TargetID: targetID, Mode: strArg(args, "mode"), Harness: strArg(args, "harness"),
			Model: strArg(args, "model"), WriteMode: strArg(args, "writeMode"), PromptID: strArg(args, "promptId"),
			SkipIfEmpty: scope == domain.SummaryScopePane && strArg(args, "scope") == "",
		})
		if err != nil {
			return Result{}, err
		}
		if res.Skipped && scope == domain.SummaryScopeTurn {
			return Result{ActionID: actionID, Message: workers.NothingToSummarize}, nil
		}
		if res.Skipped {
			return Result{ActionID: actionID, Message: fmt.Sprintf("No unread summary updates for %s %s", scope, targetID)}, nil
		}
		return Result{ActionID: actionID, Message: "Updated summary report " + res.Report.Title(), Done: res.Report}, nil
	}
	count := 0
	for _, p := range workers.ListKind(ctx, d.store, "pane") {
		if _, ok, _ := workers.UpsertPaneSummaryReport(ctx, d.store, p.ID); ok {
			count++
		}
	}
	for _, pr := range workers.ListKind(ctx, d.store, "pr") {
		if pr.StringProp("status") == "open" {
			if _, ok, _ := workers.UpsertRecordSummaryReport(ctx, d.store, pr); ok {
				count++
			}
		}
	}
	return Result{ActionID: actionID, Message: fmt.Sprintf("Refreshed %d summary report(s)", count)}, nil
}
