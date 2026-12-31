// Package tailorpanes implements tailored pane and prompt catalog actions.
package tailorpanes

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/dispatch/tailorkit"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/turntext"
)

// Run executes one tailored pane.* or prompt.* action.
func Run(ctx context.Context, env tailorkit.Env, actionID string, args map[string]any) (tailorkit.Outcome, error) {
	if env.Store == nil {
		return tailorkit.Outcome{}, fmt.Errorf("%s: store is nil", actionID)
	}
	handlers := map[string]func(context.Context, tailorkit.Env, map[string]any) (tailorkit.Outcome, error){
		"pane.list_prompts": runPaneListPrompts, "pane.jump_turn": runPaneJumpTurn,
		"pane.send_prompt": runPaneSendPrompt, "pane.broadcast": runPaneBroadcast,
		"pane.restart": runPaneRestart, "pane.archive_ended": runPaneArchiveEnded,
		"pane.notify_done": runPaneNotifyDone, "pane.copy_last_answer": runPaneCopyLastAnswer,
		"pane.interrupt": runPaneInterrupt, "pane.resume_new": runPaneResumeNew, "pane.rotate": runPaneRotate,
		"prompt.send_many": runPromptSendMany, "prompt.fill_and_send": runPromptFillAndSend,
		"prompt.send_running": runPromptSendRunning,
	}
	if fn, ok := handlers[actionID]; ok {
		return fn(ctx, env, args)
	}
	return tailorkit.Outcome{}, fmt.Errorf("unknown pane/prompt tailor action %q", actionID)
}

func runPaneListPrompts(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("pane.list_prompts", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	pane, err := env.Store.Get(ctx, domain.Ref{Kind: "pane", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	limit := max(1, tailorkit.IntArg(args, "limit", 50))
	turns, err := env.Store.List(ctx, domain.Query{Kind: "turn", Filters: map[string]string{"paneId": id}, Limit: 2000})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	slices.SortStableFunc(turns, func(a, b domain.Record) int {
		if a.CreatedAt.Before(b.CreatedAt) {
			return -1
		}
		if a.CreatedAt.After(b.CreatedAt) {
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	rows := make([]map[string]any, 0, min(limit, len(turns)))
	cells := [][]string{{"#", "TURN", "TIME", "STATUS", "PROMPT"}}
	idx := 0
	for _, tr := range turns {
		whole := turntext.Whole(ctx, env.Store, tr)
		prompt := strings.TrimSpace(whole.StringProp("prompt"))
		if prompt == "" {
			continue
		}
		idx++
		if len(rows) >= limit {
			break
		}
		preview := tailorkit.CompactPreview(prompt, 72)
		when := tr.CreatedAt.Local().Format("2006-01-02 15:04")
		st := cmp.Or(tr.StringProp("status"), "-")
		rows = append(rows, map[string]any{
			"index":     idx,
			"turnId":    tr.ID,
			"createdAt": tr.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
			"status":    st,
			"preview":   preview,
			"prompt":    prompt,
		})
		cells = append(cells, []string{fmt.Sprintf("%d", idx), tr.ID, when, st, preview})
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("%d prompt(s) in pane %s", len(rows), pane.Title()),
		Data: tailorkit.Listing{
			Fields: map[string]any{"paneId": id, "paneTitle": pane.Title(), "count": len(rows), "prompts": rows},
			Cells:  cells,
		},
	}, nil
}

func runPaneJumpTurn(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("pane.jump_turn", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	turnID, err := tailorkit.ReqArg("pane.jump_turn", args, "turnId")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	pane, err := env.Store.Get(ctx, domain.Ref{Kind: "pane", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	tr, err := env.Store.Get(ctx, domain.Ref{Kind: "turn", ID: turnID})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	if trPane := strings.TrimSpace(tr.StringProp("paneId")); trPane != "" && trPane != id {
		return tailorkit.Outcome{}, fmt.Errorf("turn %s belongs to pane %s, not %s", turnID, trPane, id)
	}
	whole := turntext.Whole(ctx, env.Store, tr)
	return tailorkit.Outcome{
		Message:  fmt.Sprintf("Focused turn %s in pane %s", turnID, pane.Title()),
		UIEffect: "pane.jump_turn",
		Meta:     map[string]any{"paneId": id, "turnId": turnID},
		Data: map[string]any{
			"paneId":   id,
			"turnId":   turnID,
			"pane":     pane,
			"turn":     whole,
			"prompt":   whole.StringProp("prompt"),
			"response": whole.StringProp("response"),
		},
	}, nil
}

func runPaneSendPrompt(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("pane.send_prompt", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	promptID, err := tailorkit.ReqArg("pane.send_prompt", args, "promptId")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	pRec, raw, err := loadPromptText(ctx, env, promptID)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	rendered, unfilled := tailorkit.FillTemplate(raw, tailorkit.JSONMapArg(args, "vars"))
	res, err := env.Execute(ctx, "pane.send", map[string]any{"id": id, "text": rendered, "submit": tailorkit.BoolArg(args, "submit", true)})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	return tailorkit.Outcome{
		Message:  fmt.Sprintf("Sent prompt %s to pane %s", pRec.Title(), id),
		Done:     map[string]any{"paneId": id, "promptId": promptID, "text": rendered, "unfilled": unfilled, "send": res.Done},
		Warnings: appendUnfilledWarning(res.Warnings, unfilled),
	}, nil
}

func loadPromptText(ctx context.Context, env tailorkit.Env, promptID string) (domain.Record, string, error) {
	rec, err := env.Store.Get(ctx, domain.Ref{Kind: "prompt", ID: promptID})
	if err != nil {
		return domain.Record{}, "", err
	}
	text := domain.PromptText(rec)
	if strings.TrimSpace(text) == "" {
		return domain.Record{}, "", fmt.Errorf("prompt %q has empty text", rec.Title())
	}
	return rec, text, nil
}

func appendUnfilledWarning(base, unfilled []string) []string {
	out := append([]string(nil), base...)
	if len(unfilled) > 0 {
		out = append(out, "unfilled template variables: "+strings.Join(unfilled, ", "))
	}
	return out
}

func runPaneBroadcast(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	text, err := tailorkit.ReqArg("pane.broadcast", args, "text")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	return broadcastText(ctx, env, text, args, "")
}

func broadcastText(ctx context.Context, env tailorkit.Env, text string, args map[string]any, promptID string) (tailorkit.Outcome, error) {
	targets := tailorkit.ListArg(args["paneIds"])
	includeShells := tailorkit.BoolArg(args, "includeShells", false)
	if len(targets) == 0 && tailorkit.BoolArg(args, "all", false) {
		if env.Mux != nil {
			for _, p := range env.Mux.List() {
				if !p.Alive {
					continue
				}
				if !includeShells && domain.IsShellHarness(p.Harness) {
					continue
				}
				targets = append(targets, p.ID)
			}
		} else {
			recs, _ := env.Store.List(ctx, domain.Query{Kind: "pane", Limit: 500})
			for _, p := range recs {
				if tailorkit.IsPaneEnded(p, nil) {
					continue
				}
				if !includeShells && domain.IsShellHarness(p.StringProp("harness")) {
					continue
				}
				targets = append(targets, p.ID)
			}
		}
	}
	if len(targets) == 0 {
		return tailorkit.Outcome{}, errors.New("provide --pane-ids or --all to choose target panes")
	}
	submit := tailorkit.BoolArg(args, "submit", true)
	var sent []string
	var failed []map[string]any
	for _, pid := range targets {
		if _, err := env.Execute(ctx, "pane.send", map[string]any{"id": pid, "text": text, "submit": submit}); err != nil {
			failed = append(failed, map[string]any{"paneId": pid, "error": err.Error()})
			continue
		}
		sent = append(sent, pid)
	}
	msg := fmt.Sprintf("Broadcast to %d/%d pane(s)", len(sent), len(targets))
	if len(failed) > 0 {
		msg += fmt.Sprintf(" (%d failed)", len(failed))
	}
	done := map[string]any{"sent": sent, "failed": failed, "count": len(sent), "total": len(targets)}
	if promptID != "" {
		done["promptId"] = promptID
	}
	return tailorkit.Outcome{Message: msg, Done: done}, nil
}

func runPaneRestart(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("pane.restart", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	oldPane, err := env.Store.Get(ctx, domain.Ref{Kind: "pane", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	_, _ = env.Execute(ctx, "pane.stop", map[string]any{"id": id})
	spawnArgs := map[string]any{}
	for _, k := range []string{"title", "harness", "profileId", "model", "cwd", "projectId", "taskId", "laneId", "parentId", "orchestratorPaneId"} {
		if v := strings.TrimSpace(oldPane.StringProp(k)); v != "" {
			spawnArgs[k] = v
		}
	}
	if prompt := tailorkit.StrArg(args, "prompt"); prompt != "" {
		spawnArgs["prompt"] = prompt
	}
	tailorkit.PassLaunchChoice(spawnArgs, args)
	res, err := env.Execute(ctx, "pane.spawn", spawnArgs)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	newPane, _ := res.Done.(domain.Record)
	if newPane.ID != "" {
		_, _ = env.Store.Relate(ctx, newPane.Ref(), "restarted_from", oldPane.Ref(), nil)
	}
	return tailorkit.Outcome{
		Message:  fmt.Sprintf("Restarted pane %s -> %s", oldPane.Title(), newPane.ID),
		Done:     map[string]any{"oldPaneId": id, "paneId": newPane.ID, "pane": newPane},
		Warnings: res.Warnings,
	}, nil
}

func runPaneArchiveEnded(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	keepPinned := tailorkit.BoolArg(args, "keepPinned", true)
	dryRun := tailorkit.BoolArg(args, "dryRun", false)
	panes, err := env.Store.List(ctx, domain.Query{Kind: "pane", Limit: 5000})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	var refs []domain.Ref
	var ids []string
	for _, p := range panes {
		if p.BoolProp("archived") {
			continue
		}
		if keepPinned && p.BoolProp("pinned") {
			continue
		}
		if !tailorkit.IsPaneEnded(p, env.Mux) {
			continue
		}
		refs = append(refs, p.Ref())
		ids = append(ids, p.ID)
	}
	if len(refs) == 0 {
		return tailorkit.Outcome{
			Message: "No ended panes to archive",
			Done:    map[string]any{"archivedCount": 0, "archivedIds": []string{}, "dryRun": dryRun},
		}, nil
	}
	if dryRun {
		return tailorkit.Outcome{
			Message: fmt.Sprintf("Would archive %d ended pane(s)", len(refs)),
			Done:    map[string]any{"archivedCount": len(refs), "archivedIds": ids, "dryRun": true},
		}, nil
	}
	archived, err := env.Store.ArchiveBatch(ctx, refs)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Archived %d ended pane(s)", len(archived)),
		Done:    map[string]any{"archivedCount": len(archived), "archivedIds": ids, "dryRun": false},
	}, nil
}

func runPaneNotifyDone(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("pane.notify_done", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	pane, err := env.Store.Get(ctx, domain.Ref{Kind: "pane", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	recipient := tailorkit.StrArg(args, "notifyPaneId")
	if recipient == "" && env.CallerPaneID != nil {
		recipient = env.CallerPaneID(ctx, args)
	}
	note := cmp.Or(tailorkit.StrArg(args, "message"), fmt.Sprintf("Pane %s (%s) finished its turn.", pane.Title(), pane.ID))
	action := "question.ask"
	actionArgs := map[string]any{
		"title":        fmt.Sprintf("Pane %s finished", pane.Title()),
		"answer":       note,
		"questionKind": "my_question",
		"direction":    "from_user",
		"paneId":       pane.ID,
	}
	if recipient != "" && recipient != pane.ID {
		action = "message.send"
		actionArgs = map[string]any{"paneId": recipient, "text": note}
	}
	rule, err := env.Store.Create(ctx, "rule", "", map[string]any{
		"title":       fmt.Sprintf("Notify when %s finishes", pane.Title()),
		"description": note,
		"enabled":     true,
		"targetKind":  "pane",
		"targetId":    pane.ID,
		"property":    "runStatus",
		"toValue":     "idle",
		"phase":       domain.RulePhaseAfter,
		"action":      action,
		"actionArgs":  actionArgs,
		"oneShot":     true,
	})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	_, _ = env.Store.Relate(ctx, rule.Ref(), "watches", pane.Ref(), nil)
	_, _ = env.Store.Patch(ctx, pane.Ref(), map[string]any{
		"notifyDone":       true,
		"notifyDoneRuleId": rule.ID,
		"notifyDonePaneId": recipient,
	})
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Registered done notification for %s (rule %s)", pane.Title(), rule.ID),
		Done:    map[string]any{"paneId": pane.ID, "notifyPaneId": recipient, "rule": rule},
	}, nil
}

func runPaneCopyLastAnswer(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("pane.copy_last_answer", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	pane, err := env.Store.Get(ctx, domain.Ref{Kind: "pane", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	turns, err := env.Store.List(ctx, domain.Query{Kind: "turn", Filters: map[string]string{"paneId": id}, Limit: 2000})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	slices.SortStableFunc(turns, func(a, b domain.Record) int {
		if a.CreatedAt.After(b.CreatedAt) {
			return -1
		}
		if a.CreatedAt.Before(b.CreatedAt) {
			return 1
		}
		return strings.Compare(b.ID, a.ID)
	})
	var answer, turnID string
	for _, tr := range turns {
		whole := turntext.Whole(ctx, env.Store, tr)
		if replies := domain.Replies(whole.StringProp("response")); len(replies) > 0 {
			answer, turnID = strings.TrimSpace(replies[len(replies)-1]), tr.ID
		} else if sum := strings.TrimSpace(whole.StringProp("summary")); sum != "" {
			answer, turnID = sum, tr.ID
		}
		if answer != "" {
			break
		}
	}
	if answer == "" {
		return tailorkit.Outcome{}, fmt.Errorf("pane %q has no turn answer to copy", pane.Title())
	}
	if env.CopyClipboard != nil {
		env.CopyClipboard(answer)
	}
	if env.StoreRegister != nil {
		env.StoreRegister(answer, pane.Title()+" · last answer")
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Copied last answer from %s (%d chars)", pane.Title(), len(answer)),
		Data:    map[string]any{"paneId": id, "turnId": turnID, "answer": answer},
	}, nil
}

func runPaneInterrupt(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("pane.interrupt", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	pane, err := env.Store.Get(ctx, domain.Ref{Kind: "pane", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	if env.Mux == nil {
		return tailorkit.Outcome{}, errors.New("no live multiplexer connected")
	}
	info, ok := env.Mux.Get(id)
	if !ok || !info.Alive {
		return tailorkit.Outcome{}, fmt.Errorf("pane %q is not running", pane.Title())
	}
	if err := env.Mux.Write(id, []byte{0x03}); err != nil {
		return tailorkit.Outcome{}, err
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Interrupted %s (Ctrl-C)", pane.Title()),
		Done:    map[string]any{"paneId": id, "signal": "SIGINT"},
	}, nil
}

func runPaneResumeNew(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("pane.resume_new", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	oldPane, err := env.Store.Get(ctx, domain.Ref{Kind: "pane", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	turns, _ := env.Store.List(ctx, domain.Query{Kind: "turn", Filters: map[string]string{"paneId": id}, Limit: 500})
	sessionID, _ := domain.PaneSessionInfo(oldPane, turns)
	harness := cmp.Or(tailorkit.StrArg(args, "harness"), oldPane.StringProp("harness"), env.Store.DefaultHarness(ctx))
	followUp := tailorkit.StrArg(args, "prompt")

	spawnArgs := map[string]any{
		"title":   oldPane.Title() + " (resumed)",
		"harness": harness,
	}
	for _, k := range []string{"cwd", "profileId", "model", "projectId", "taskId", "laneId", "orchestratorPaneId"} {
		if v := strings.TrimSpace(oldPane.StringProp(k)); v != "" {
			spawnArgs[k] = v
		}
	}

	mode := "context"
	if sessionID != "" && followUp == "" && (harness == "claude" || harness == "codex") {
		hSpec := mux.BuiltinHarness(harness)
		if harness == "claude" {
			spawnArgs["command"] = fmt.Sprintf("%s --resume %s", hSpec.Binary, shellWord(sessionID))
		} else {
			spawnArgs["command"] = fmt.Sprintf("%s resume %s", hSpec.Binary, shellWord(sessionID))
		}
		mode = "session_resume"
	} else {
		var b strings.Builder
		fmt.Fprintf(&b, "Continue the prior conversation from pane %q (`%s`).", oldPane.Title(), oldPane.ID)
		if sessionID != "" {
			fmt.Fprintf(&b, "\nPrior session ID: `%s`.", sessionID)
		}
		if len(turns) > 0 {
			slices.SortStableFunc(turns, func(a, b domain.Record) int {
				return b.CreatedAt.Compare(a.CreatedAt)
			})
			last := turntext.Whole(ctx, env.Store, turns[0])
			if p := strings.TrimSpace(last.StringProp("prompt")); p != "" {
				fmt.Fprintf(&b, "\n\nLast prompt:\n%s", tailorkit.CompactPreview(p, 300))
			}
			if sum := cmp.Or(strings.TrimSpace(last.StringProp("summary")), tailorkit.CompactPreview(last.StringProp("response"), 400)); sum != "" && sum != "(empty)" {
				fmt.Fprintf(&b, "\n\nLast answer summary:\n%s", sum)
			}
		}
		if followUp != "" {
			fmt.Fprintf(&b, "\n\nNext instruction:\n%s", followUp)
		}
		spawnArgs["prompt"] = b.String()
	}
	tailorkit.PassLaunchChoice(spawnArgs, args)

	res, err := env.Execute(ctx, "pane.spawn", spawnArgs)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	newPane, _ := res.Done.(domain.Record)
	if newPane.ID != "" {
		_, _ = env.Store.Relate(ctx, newPane.Ref(), "resumed_from", oldPane.Ref(), nil)
	}
	return tailorkit.Outcome{
		Message:  fmt.Sprintf("Resumed %s in new pane %s (%s)", oldPane.Title(), newPane.ID, mode),
		Done:     map[string]any{"oldPaneId": id, "paneId": newPane.ID, "pane": newPane, "sessionId": sessionID, "mode": mode},
		Warnings: res.Warnings,
	}, nil
}

func shellWord(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func runPromptSendMany(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("prompt.send_many", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	_, text, err := loadPromptText(ctx, env, id)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	return broadcastText(ctx, env, text, args, id)
}

func runPromptFillAndSend(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("prompt.fill_and_send", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	rec, tmpl, err := loadPromptText(ctx, env, id)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	vars := tailorkit.JSONMapArg(args, "vars")
	rendered, unfilled := tailorkit.FillTemplate(tmpl, vars)
	paneID := tailorkit.StrArg(args, "paneId")
	if paneID == "" {
		if env.StoreRegister != nil {
			env.StoreRegister(rendered, rec.Title())
		}
		return tailorkit.Outcome{
			Message: fmt.Sprintf("Rendered prompt %s (%d unfilled var(s))", rec.Title(), len(unfilled)),
			Data:    map[string]any{"promptId": id, "rendered": rendered, "unfilled": unfilled, "vars": vars},
		}, nil
	}
	res, err := env.Execute(ctx, "pane.send", map[string]any{"id": paneID, "text": rendered, "submit": tailorkit.BoolArg(args, "submit", true)})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	return tailorkit.Outcome{
		Message:  fmt.Sprintf("Filled and sent %s to pane %s", rec.Title(), paneID),
		Done:     map[string]any{"promptId": id, "paneId": paneID, "rendered": rendered, "unfilled": unfilled, "send": res.Done},
		Warnings: appendUnfilledWarning(res.Warnings, unfilled),
	}, nil
}

func runPromptSendRunning(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("prompt.send_running", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	paneID, err := tailorkit.ReqArg("prompt.send_running", args, "paneId")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	pRec, text, err := loadPromptText(ctx, env, id)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	paneRec, err := env.Store.Get(ctx, domain.Ref{Kind: "pane", ID: paneID})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	if tailorkit.IsPaneEnded(paneRec, env.Mux) {
		return tailorkit.Outcome{}, fmt.Errorf("pane %q (%s) is not running", paneRec.Title(), paneID)
	}
	if env.Mux != nil {
		if info, ok := env.Mux.Get(paneID); !ok || !info.Alive {
			return tailorkit.Outcome{}, fmt.Errorf("pane %q (%s) is not running", paneRec.Title(), paneID)
		}
	}
	res, err := env.Execute(ctx, "pane.send", map[string]any{"id": paneID, "text": text, "submit": tailorkit.BoolArg(args, "submit", true)})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	return tailorkit.Outcome{
		Message:  fmt.Sprintf("Sent %s to running pane %s", pRec.Title(), paneRec.Title()),
		Done:     map[string]any{"promptId": id, "paneId": paneID, "text": text, "send": res.Done},
		Warnings: res.Warnings,
	}, nil
}
