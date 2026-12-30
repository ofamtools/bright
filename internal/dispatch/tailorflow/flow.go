// Package tailorflow implements tailored question and turn catalog actions.
package tailorflow

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/dispatch/tailorkit"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/turntext"
)

// Run executes one tailored question.* or turn.* action.
func Run(ctx context.Context, env tailorkit.Env, actionID string, args map[string]any) (tailorkit.Outcome, error) {
	if env.Store == nil {
		return tailorkit.Outcome{}, fmt.Errorf("%s: store is nil", actionID)
	}
	switch actionID {
	case "question.dismiss_ended":
		return runQuestionDismissEnded(ctx, env, args)
	case "question.goto_source":
		return runQuestionGotoSource(ctx, env, args)
	case "question.snooze":
		return runQuestionSnooze(ctx, env, args)
	case "question.to_task":
		return runQuestionToTask(ctx, env, args)
	case "question.ask_back":
		return runQuestionAskBack(ctx, env, args)
	case "turn.save_document":
		return runTurnSaveDocument(ctx, env, args)
	case "turn.compare_agent":
		return runTurnCompareAgent(ctx, env, args)
	case "turn.to_task":
		return runTurnToTask(ctx, env, args)
	case "turn.save_prompt":
		return runTurnSavePrompt(ctx, env, args)
	case "turn.copy_prompt":
		return runTurnCopyPrompt(ctx, env, args)
	default:
		return tailorkit.Outcome{}, fmt.Errorf("unknown question/turn tailor action %q", actionID)
	}
}

func runQuestionDismissEnded(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	dryRun := tailorkit.BoolArg(args, "dryRun", false)
	questions, err := env.Store.List(ctx, domain.Query{Kind: "question", Limit: 5000})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	var ended []domain.Record
	var ids []string
	for _, q := range questions {
		if q.BoolProp("archived") || !domain.NeedsAnswer(q) || q.StringProp("direction") == "from_user" {
			continue
		}
		paneID := strings.TrimSpace(q.StringProp("paneId"))
		if paneID == "" {
			continue
		}
		pane, perr := env.Store.Get(ctx, domain.Ref{Kind: "pane", ID: paneID})
		if perr != nil || tailorkit.IsPaneEnded(pane, env.Mux) {
			ended = append(ended, q)
			ids = append(ids, q.ID)
		}
	}
	if len(ended) == 0 {
		return tailorkit.Outcome{
			Message: "No open questions from ended panes",
			Done:    map[string]any{"dismissedCount": 0, "dismissedIds": []string{}, "dryRun": dryRun},
		}, nil
	}
	if dryRun {
		return tailorkit.Outcome{
			Message: fmt.Sprintf("Would dismiss %d question(s) from ended panes", len(ended)),
			Done:    map[string]any{"dismissedCount": len(ended), "dismissedIds": ids, "dryRun": true},
		}, nil
	}
	for _, q := range ended {
		if _, err := env.Store.Patch(ctx, q.Ref(), map[string]any{
			"status":          "dismissed",
			"dismissedReason": "asking pane ended",
		}); err != nil {
			return tailorkit.Outcome{}, err
		}
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Dismissed %d question(s) from ended panes", len(ended)),
		Done:    map[string]any{"dismissedCount": len(ended), "dismissedIds": ids, "dryRun": false},
	}, nil
}

func runQuestionGotoSource(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("question.goto_source", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	q, err := env.Store.Get(ctx, domain.Ref{Kind: "question", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	paneID, turnID := tailorkit.ResolveSourcePaneTurn(ctx, env.Store, q)
	if paneID == "" && turnID == "" {
		return tailorkit.Outcome{}, fmt.Errorf("question %q has no linked source pane or turn", q.Title())
	}
	data := map[string]any{"questionId": id, "paneId": paneID, "turnId": turnID}
	if paneID != "" {
		if pane, perr := env.Store.Get(ctx, domain.Ref{Kind: "pane", ID: paneID}); perr == nil {
			data["pane"] = pane
		}
	}
	if turnID != "" {
		if tr, terr := env.Store.Get(ctx, domain.Ref{Kind: "turn", ID: turnID}); terr == nil {
			data["turn"] = turntext.Whole(ctx, env.Store, tr)
		}
	}
	return tailorkit.Outcome{
		Message:  fmt.Sprintf("Source for %s -> pane=%s turn=%s", q.Title(), cmp.Or(paneID, "-"), cmp.Or(turnID, "-")),
		UIEffect: "question.goto_source",
		Meta:     map[string]any{"paneId": paneID, "turnId": turnID},
		Data:     data,
	}, nil
}

func runQuestionSnooze(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("question.snooze", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	q, err := env.Store.Get(ctx, domain.Ref{Kind: "question", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	until, err := tailorkit.ParseSnoozeUntil(tailorkit.StrArg(args, "until"), time.Now(), "1h")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	updated, err := env.Store.SetProperty(ctx, q.Ref(), "snoozedUntil", until.UTC().Format(time.RFC3339))
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Snoozed %s until %s", q.Title(), until.Local().Format("2006-01-02 15:04")),
		Done:    updated,
	}, nil
}

func runQuestionToTask(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("question.to_task", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	q, err := env.Store.Get(ctx, domain.Ref{Kind: "question", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	title := cmp.Or(tailorkit.StrArg(args, "title"), q.Title())
	var parts []string
	if d := strings.TrimSpace(q.StringProp("details")); d != "" {
		parts = append(parts, d)
	}
	if a := strings.TrimSpace(q.StringProp("answer")); a != "" {
		parts = append(parts, "Answer:\n"+a)
	}
	createArgs := map[string]any{
		"title":    title,
		"body":     strings.Join(parts, "\n\n"),
		"priority": cmp.Or(tailorkit.StrArg(args, "priority"), "p2"),
	}
	if pid := tailorkit.StrArg(args, "parentId"); pid != "" {
		createArgs["parentId"] = pid
	}
	if projID := strings.TrimSpace(q.StringProp("projectId")); projID != "" {
		createArgs["projectId"] = projID
	} else if env.RecordProjects != nil {
		if projs := env.RecordProjects(ctx, q.Ref()); len(projs) > 0 {
			createArgs["projectId"] = projs[0]
		}
	}
	res, err := env.Execute(ctx, "task.create", createArgs)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	taskRec, _ := res.Done.(domain.Record)
	if taskRec.ID != "" {
		_, _ = env.Store.Relate(ctx, taskRec.Ref(), "from_question", q.Ref(), nil)
		if paneID := strings.TrimSpace(q.StringProp("paneId")); paneID != "" {
			_, _ = env.Store.Relate(ctx, domain.Ref{Kind: "pane", ID: paneID}, "references", taskRec.Ref(), nil)
		}
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Created task %s from question %s", taskRec.ID, q.Title()),
		Done:    map[string]any{"task": taskRec, "questionId": id},
	}, nil
}

func runQuestionAskBack(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("question.ask_back", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	text, err := tailorkit.ReqArg("question.ask_back", args, "text")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	q, err := env.Store.Get(ctx, domain.Ref{Kind: "question", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	paneID, _ := tailorkit.ResolveSourcePaneTurn(ctx, env.Store, q)
	if paneID == "" {
		return tailorkit.Outcome{}, fmt.Errorf("question %q has no linked asking pane", q.Title())
	}
	msg := fmt.Sprintf("Clarifying question about %q (`%s`) before answering:\n%s", q.Title(), q.ID, text)
	res, err := env.Execute(ctx, "pane.send", map[string]any{"id": paneID, "text": msg})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	_, _ = env.Store.SetProperty(ctx, q.Ref(), "lastClarification", text)
	return tailorkit.Outcome{
		Message:  fmt.Sprintf("Sent clarifying question to %s for %s", paneID, q.Title()),
		Done:     map[string]any{"questionId": id, "paneId": paneID, "text": text, "send": res.Done},
		Warnings: res.Warnings,
	}, nil
}

func runTurnSaveDocument(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("turn.save_document", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	tr, err := env.Store.Get(ctx, domain.Ref{Kind: "turn", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	whole := turntext.Whole(ctx, env.Store, tr)
	body := strings.TrimSpace(whole.StringProp("response"))
	if body == "" {
		body = strings.TrimSpace(whole.StringProp("summary"))
	}
	if body == "" {
		body = strings.TrimSpace(whole.StringProp("prompt"))
	}
	if body == "" {
		return tailorkit.Outcome{}, errors.New("turn has no response or prompt content to save")
	}
	title := cmp.Or(tailorkit.StrArg(args, "title"), tailorkit.CompactPreview(cmp.Or(whole.StringProp("summary"), whole.StringProp("prompt")), 64))
	paneID := strings.TrimSpace(whole.StringProp("paneId"))
	taskID := strings.TrimSpace(whole.StringProp("taskId"))
	props := map[string]any{"title": title, "body": body, "turnId": id}
	if paneID != "" {
		props["paneId"] = paneID
	}
	if taskID != "" {
		props["taskId"] = taskID
	}
	doc, err := env.Store.Create(ctx, "document", "", props)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	_, _ = env.Store.Relate(ctx, doc.Ref(), "from_turn", whole.Ref(), nil)
	var parents []domain.Ref
	parents = append(parents, whole.Ref())
	if paneID != "" {
		pRef := domain.Ref{Kind: "pane", ID: paneID}
		_, _ = env.Store.Relate(ctx, doc.Ref(), "produced_by", pRef, nil)
		parents = append(parents, pRef)
	}
	if taskID != "" {
		tRef := domain.Ref{Kind: "task", ID: taskID}
		_, _ = env.Store.Relate(ctx, doc.Ref(), "attached_to", tRef, nil)
		parents = append(parents, tRef)
	}
	if env.InheritProjs != nil {
		env.InheritProjs(ctx, doc, nil, parents...)
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Saved turn %s as document %s", id, doc.ID),
		Done:    doc,
	}, nil
}

func runTurnCompareAgent(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("turn.compare_agent", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	tr, err := env.Store.Get(ctx, domain.Ref{Kind: "turn", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	whole := turntext.Whole(ctx, env.Store, tr)
	prompt := strings.TrimSpace(whole.StringProp("prompt"))
	if prompt == "" {
		return tailorkit.Outcome{}, errors.New("turn has no prompt text to compare")
	}
	origHarness := strings.TrimSpace(whole.StringProp("harness"))
	targetHarness := tailorkit.StrArg(args, "harness")
	if targetHarness == "" && tailorkit.StrArg(args, "profileId") == "" {
		targetHarness = pickAlternateHarness(origHarness)
	}
	cwd := domain.ResolveCwd(tailorkit.StrArg(args, "cwd"))
	if cwd == "" {
		if paneID := strings.TrimSpace(whole.StringProp("paneId")); paneID != "" {
			if p, perr := env.Store.Get(ctx, domain.Ref{Kind: "pane", ID: paneID}); perr == nil {
				cwd = domain.ResolveCwd(p.StringProp("cwd"))
			}
		}
	}
	spawnArgs := map[string]any{
		"title":  "Compare · " + tailorkit.CompactPreview(prompt, 36),
		"prompt": prompt,
	}
	for _, kv := range [][2]string{
		{"harness", targetHarness},
		{"profileId", tailorkit.StrArg(args, "profileId")},
		{"model", tailorkit.StrArg(args, "model")},
		{"cwd", cwd},
		{"taskId", strings.TrimSpace(whole.StringProp("taskId"))},
		{"projectId", strings.TrimSpace(whole.StringProp("projectId"))},
	} {
		if kv[1] != "" {
			spawnArgs[kv[0]] = kv[1]
		}
	}
	res, err := env.Execute(ctx, "pane.spawn", spawnArgs)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	newPane, _ := res.Done.(domain.Record)
	if newPane.ID != "" {
		_, _ = env.Store.Relate(ctx, newPane.Ref(), "compares_turn", whole.Ref(), nil)
	}
	return tailorkit.Outcome{
		Message:  fmt.Sprintf("Comparing turn %s on %s (pane %s)", id, cmp.Or(targetHarness, newPane.StringProp("harness")), newPane.ID),
		Done:     map[string]any{"turnId": id, "originalHarness": origHarness, "compareHarness": cmp.Or(targetHarness, newPane.StringProp("harness")), "pane": newPane},
		Warnings: res.Warnings,
	}, nil
}

func pickAlternateHarness(current string) string {
	cur := strings.ToLower(strings.TrimSpace(current))
	var fallback string
	for _, h := range mux.SupportedHarnesses() {
		if domain.IsShellHarness(h.ID) || strings.EqualFold(h.ID, cur) {
			continue
		}
		if h.Installed {
			return h.ID
		}
		if fallback == "" {
			fallback = h.ID
		}
	}
	if fallback != "" {
		return fallback
	}
	if cur == "claude" {
		return "codex"
	}
	return "claude"
}

func runTurnToTask(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("turn.to_task", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	tr, err := env.Store.Get(ctx, domain.Ref{Kind: "turn", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	whole := turntext.Whole(ctx, env.Store, tr)
	prompt := strings.TrimSpace(whole.StringProp("prompt"))
	resp := strings.TrimSpace(whole.StringProp("response"))
	title := cmp.Or(tailorkit.StrArg(args, "title"), tailorkit.CompactPreview(cmp.Or(whole.StringProp("summary"), prompt, resp), 72))
	var parts []string
	if prompt != "" {
		parts = append(parts, "Prompt:\n"+prompt)
	}
	if resp != "" {
		parts = append(parts, "Response:\n"+resp)
	}
	createArgs := map[string]any{
		"title":    title,
		"body":     strings.Join(parts, "\n\n"),
		"priority": cmp.Or(tailorkit.StrArg(args, "priority"), "p2"),
	}
	if pid := tailorkit.StrArg(args, "parentId"); pid != "" {
		createArgs["parentId"] = pid
	}
	paneID := strings.TrimSpace(whole.StringProp("paneId"))
	if paneID != "" {
		if p, perr := env.Store.Get(ctx, domain.Ref{Kind: "pane", ID: paneID}); perr == nil {
			if cwd := strings.TrimSpace(p.StringProp("cwd")); cwd != "" {
				createArgs["cwd"] = cwd
			}
		}
	}
	if projID := strings.TrimSpace(whole.StringProp("projectId")); projID != "" {
		createArgs["projectId"] = projID
	} else if env.RecordProjects != nil {
		if projs := env.RecordProjects(ctx, whole.Ref()); len(projs) > 0 {
			createArgs["projectId"] = projs[0]
		}
	}
	res, err := env.Execute(ctx, "task.create", createArgs)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	taskRec, _ := res.Done.(domain.Record)
	if taskRec.ID != "" {
		_, _ = env.Store.Relate(ctx, taskRec.Ref(), "from_turn", whole.Ref(), nil)
		if paneID != "" {
			_, _ = env.Store.Relate(ctx, domain.Ref{Kind: "pane", ID: paneID}, "references", taskRec.Ref(), nil)
		}
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Created task %s from turn %s", taskRec.ID, id),
		Done:    map[string]any{"task": taskRec, "turnId": id},
	}, nil
}

func runTurnSavePrompt(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("turn.save_prompt", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	tr, err := env.Store.Get(ctx, domain.Ref{Kind: "turn", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	whole := turntext.Whole(ctx, env.Store, tr)
	prompt := strings.TrimSpace(whole.StringProp("prompt"))
	if prompt == "" {
		return tailorkit.Outcome{}, errors.New("turn has no prompt text to save")
	}
	title := cmp.Or(tailorkit.StrArg(args, "title"), tailorkit.CompactPreview(prompt, 56))
	category := cmp.Or(tailorkit.StrArg(args, "category"), "general")
	rec, err := env.Store.Create(ctx, "prompt", "", map[string]any{
		"title":     title,
		"body":      prompt,
		"category":  category,
		"scopeKind": "general",
		"source":    "turn",
		"turnId":    id,
	})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	_, _ = env.Store.Relate(ctx, rec.Ref(), "from_turn", whole.Ref(), nil)
	if env.InheritProjs != nil {
		env.InheritProjs(ctx, rec, nil, whole.Ref())
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Saved prompt %s (%s) from turn %s", rec.Title(), rec.ID, id),
		Done:    rec,
	}, nil
}

func runTurnCopyPrompt(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("turn.copy_prompt", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	tr, err := env.Store.Get(ctx, domain.Ref{Kind: "turn", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	whole := turntext.Whole(ctx, env.Store, tr)
	prompt := strings.TrimSpace(whole.StringProp("prompt"))
	if prompt == "" {
		return tailorkit.Outcome{}, errors.New("turn has no prompt text to copy")
	}
	if env.CopyClipboard != nil {
		env.CopyClipboard(prompt)
	}
	if env.StoreRegister != nil {
		env.StoreRegister(prompt, tailorkit.CompactPreview(prompt, 40))
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Copied prompt from turn %s (%d chars)", id, len(prompt)),
		Data:    map[string]any{"turnId": id, "prompt": prompt},
	}, nil
}
