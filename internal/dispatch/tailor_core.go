package dispatch

import (
	"context"
	"strings"

	"ofam.dev/mabuchii/internal/dispatch/tailordocs"
	"ofam.dev/mabuchii/internal/dispatch/tailorflow"
	"ofam.dev/mabuchii/internal/dispatch/tailorkit"
	"ofam.dev/mabuchii/internal/dispatch/tailorpanes"
	"ofam.dev/mabuchii/internal/dispatch/tailortasks"
	"ofam.dev/mabuchii/internal/domain"
)

func init() {
	register := func(fn actionHandlerFunc, ids ...string) {
		for _, id := range ids {
			routedActions[id] = fn
		}
	}
	register((*Dispatcher).dispatchTailorTasks,
		"task.split_subtasks", "task.archive_untitled", "task.snooze",
		"task.copy_tree", "task.merge", "task.create_worktree",
		"lane.complete_tree", "lane.ask_progress", "lane.start_agent",
	)
	register((*Dispatcher).dispatchTailorPanes,
		"pane.list_prompts", "pane.jump_turn", "pane.send_prompt",
		"pane.broadcast", "pane.restart", "pane.archive_ended",
		"pane.notify_done", "pane.copy_last_answer", "pane.interrupt",
		"pane.resume_new", "pane.rotate",
		"prompt.send_many", "prompt.fill_and_send", "prompt.send_running",
	)
	register((*Dispatcher).dispatchTailorFlow,
		"question.dismiss_ended", "question.goto_source", "question.snooze",
		"question.to_task", "question.ask_back",
		"turn.save_document", "turn.compare_agent", "turn.to_task",
		"turn.save_prompt", "turn.copy_prompt",
	)
	register((*Dispatcher).dispatchTailorDocs,
		"document.goto_source", "document.archive_missing", "document.ignore_pattern",
		"document.open_editor", "document.copy_text", "document.ask_agent",
		"page.export_markdown", "page.comment_and_send", "page.open_browser",
		"page.ask_update",
	)
}

func (d *Dispatcher) tailorEnv() tailorkit.Env {
	return tailorkit.Env{
		Store: d.store,
		Mux:   d.mux,
		Execute: func(ctx context.Context, actionID string, args map[string]any) (tailorkit.Outcome, error) {
			res, err := d.Execute(ctx, actionID, args)
			if err != nil {
				return tailorkit.Outcome{}, err
			}
			return tailorkit.Outcome{
				Message:  res.Message,
				Data:     res.Data,
				Done:     res.Data,
				UIEffect: res.UIEffect,
				Meta:     res.Meta,
				Warnings: res.Warnings,
			}, nil
		},
		CopyClipboard: CopyClipboard,
		StoreRegister: func(text, label string) {
			if reg := d.Registers(); reg != nil {
				reg.Store(domain.RegUnnamed, domain.RegisterEntry{Kind: domain.RegisterText, Text: text, Label: label})
			}
		},
		OpenExternal: func(target string) { openExternalAsync(d.authLocalWebURL(target)) },
		WebBaseURL: func(ctx context.Context) string {
			if d.mux != nil {
				if wp, ok := d.mux.(interface{ WebURL() string }); ok {
					if u := strings.TrimSpace(wp.WebURL()); u != "" {
						return u
					}
				}
			}
			return strings.TrimSpace(d.settingText(ctx, "web.url"))
		},
		CallerPaneID:   d.callerPaneID,
		ProjectCwd:     d.projectDefaultCwd,
		RecordProjects: d.projectsOfRecord,
		InheritProjs: func(ctx context.Context, rec domain.Record, explicit []string, parents ...domain.Ref) {
			d.applyInheritedProjects(ctx, rec, explicit, parents...)
		},
		CreateWorktree: func(ctx context.Context, repoDir, wtPath, branch string) (tailorkit.WorktreeCreated, error) {
			w, err := d.branchWork(ctx, map[string]any{"path": repoDir})
			if err != nil {
				return tailorkit.WorktreeCreated{}, err
			}
			begin, err := w.repo().NewFolder(ctx, wtPath, branch)
			if err != nil {
				return tailorkit.WorktreeCreated{}, err
			}
			return tailorkit.WorktreeCreated{Path: wtPath, Branch: branch, BeginSays: begin.Says}, nil
		},
	}
}

func mapTailorOutcome(actionID string, out tailorkit.Outcome, err error) (Result, error) {
	if err != nil {
		return Result{}, err
	}
	return Result{
		ActionID: actionID,
		Message:  out.Message,
		Data:     out.Data,
		Done:     out.Done,
		UIEffect: out.UIEffect,
		Meta:     out.Meta,
		Warnings: out.Warnings,
	}, nil
}

func (d *Dispatcher) dispatchTailorTasks(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	out, err := tailortasks.Run(ctx, d.tailorEnv(), actionID, args)
	return mapTailorOutcome(actionID, out, err)
}

func (d *Dispatcher) dispatchTailorPanes(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	out, err := tailorpanes.Run(ctx, d.tailorEnv(), actionID, args)
	return mapTailorOutcome(actionID, out, err)
}

func (d *Dispatcher) dispatchTailorFlow(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	out, err := tailorflow.Run(ctx, d.tailorEnv(), actionID, args)
	return mapTailorOutcome(actionID, out, err)
}

func (d *Dispatcher) dispatchTailorDocs(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	out, err := tailordocs.Run(ctx, d.tailorEnv(), actionID, args)
	return mapTailorOutcome(actionID, out, err)
}
