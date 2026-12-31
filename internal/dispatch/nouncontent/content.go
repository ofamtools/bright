// Package nouncontent implements common content, agent, clipboard, and navigation actions across Mabuchii nouns.
package nouncontent

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/dispatch/nounactions"
	"ofam.dev/mabuchii/internal/dispatch/tailorkit"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/signals"
	"ofam.dev/mabuchii/internal/turntext"
)

// ActionIDs returns every catalog action ID handled by nouncontent.
func ActionIDs() []string {
	return []string{
		"snippet.send_to_pane", "snippet.ask_agent",
		"code_file.ask_agent",
		"agent_task.open_turn", "agent_task.promote_to_task",
		"turn.copy_response", "turn.open_transcript",
		"pane.open_transcript", "pane.copy_snapshot",
		"comment.goto_target", "comment.to_task",
		"summary_report.goto_source",
		"pr.copy_number",
		"link.copy_markdown",
	}
}

type handlerFunc func(context.Context, tailorkit.Env, map[string]any) (tailorkit.Outcome, error)

// Run executes one common noun content/navigation action.
func Run(ctx context.Context, env tailorkit.Env, actionID string, args map[string]any) (tailorkit.Outcome, error) {
	if env.Store == nil {
		return tailorkit.Outcome{}, fmt.Errorf("%s: store is nil", actionID)
	}
	handlers := map[string]handlerFunc{
		"snippet.send_to_pane":       runSnippetSendToPane,
		"snippet.ask_agent":          runSnippetAskAgent,
		"code_file.ask_agent":        runCodeFileAskAgent,
		"agent_task.open_turn":       runAgentTaskOpenTurn,
		"agent_task.promote_to_task": runAgentTaskPromoteToTask,
		"turn.copy_response":         runTurnCopyResponse,
		"turn.open_transcript":       runTurnOpenTranscript,
		"pane.open_transcript":       runPaneOpenTranscript,
		"pane.copy_snapshot":         runPaneCopySnapshot,
		"comment.goto_target":        runCommentGotoTarget,
		"comment.to_task":            runCommentToTask,
		"summary_report.goto_source": runSummaryReportGotoSource,
		"pr.copy_number":             runPRCopyNumber,
		"link.copy_markdown":         runLinkCopyMarkdown,
	}
	if fn, ok := handlers[actionID]; ok {
		return fn(ctx, env, args)
	}
	return tailorkit.Outcome{}, fmt.Errorf("unknown common noun content action %q", actionID)
}

func copyText(env tailorkit.Env, text, label string) {
	if env.CopyClipboard != nil {
		env.CopyClipboard(text)
	}
	if env.StoreRegister != nil {
		env.StoreRegister(text, label)
	}
}

func runSnippetSendToPane(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("snippet.send_to_pane", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	rec, err := env.Store.Get(ctx, domain.Ref{Kind: "snippet", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	code := cmp.Or(rec.StringProp("code"), rec.StringProp("body"))
	if strings.TrimSpace(code) == "" {
		return tailorkit.Outcome{}, fmt.Errorf("snippet %q has empty code", rec.Title())
	}
	var b strings.Builder
	if note := tailorkit.StrArg(args, "note"); note != "" {
		fmt.Fprintf(&b, "%s\n\n", note)
	}
	fmt.Fprintf(&b, "Snippet %q:\n```%s\n%s\n```", rec.Title(), strings.TrimSpace(rec.StringProp("language")), code)
	text := b.String()

	paneID := tailorkit.StrArg(args, "paneId")
	if paneID == "" && env.Mux != nil {
		for _, cand := range []string{strings.TrimSpace(rec.StringProp("paneId")), callerPane(ctx, env, args)} {
			if cand != "" {
				if info, ok := env.Mux.Get(cand); ok && info.Alive {
					paneID = cand
					break
				}
			}
		}
	}
	if paneID != "" {
		res, serr := env.Execute(ctx, "pane.send", map[string]any{"id": paneID, "text": text})
		return tailorkit.Outcome{Message: fmt.Sprintf("Sent snippet %s to pane %s", rec.Title(), paneID), Done: res.Done, Warnings: res.Warnings}, serr
	}
	spawnArgs := map[string]any{"title": "Snippet · " + rec.Title(), "prompt": text}
	for _, k := range []string{"taskId", "projectId"} {
		if v := strings.TrimSpace(rec.StringProp(k)); v != "" {
			spawnArgs[k] = v
		}
	}
	tailorkit.PassLaunchChoice(spawnArgs, args)
	res, err := env.Execute(ctx, "pane.spawn", spawnArgs)
	return tailorkit.Outcome{Message: fmt.Sprintf("Spawned pane with snippet %s", rec.Title()), Done: res.Done, UIEffect: "focus_agents", Warnings: res.Warnings}, err
}

func callerPane(ctx context.Context, env tailorkit.Env, args map[string]any) string {
	if env.CallerPaneID != nil {
		return env.CallerPaneID(ctx, args)
	}
	return ""
}

func runSnippetAskAgent(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("snippet.ask_agent", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	question, err := tailorkit.ReqArg("snippet.ask_agent", args, "question")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	rec, err := env.Store.Get(ctx, domain.Ref{Kind: "snippet", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	code := cmp.Or(rec.StringProp("code"), rec.StringProp("body"))
	prompt := fmt.Sprintf("Regarding snippet %q (`%s`):\n```%s\n%s\n```\n\nQuestion:\n%s",
		rec.Title(), rec.ID, strings.TrimSpace(rec.StringProp("language")), code, question)
	return askAgentAboutRecord(ctx, env, rec, prompt, "", question, args)
}

func runCodeFileAskAgent(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("code_file.ask_agent", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	question, err := tailorkit.ReqArg("code_file.ask_agent", args, "question")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	rec, err := env.Store.Get(ctx, domain.Ref{Kind: "code_file", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	path := domain.ResolveCwd(rec.StringProp("path"))
	var b strings.Builder
	fmt.Fprintf(&b, "Regarding code file %q (`%s`):\n", rec.Title(), rec.ID)
	if path != "" {
		if loc := strings.TrimSpace(rec.StringProp("location")); loc != "" {
			fmt.Fprintf(&b, "Path: %s:%s\n", path, loc)
		} else {
			fmt.Fprintf(&b, "Path: %s\n", path)
		}
	}
	fmt.Fprintf(&b, "\nQuestion:\n%s", question)
	cwd := ""
	if path != "" {
		cwd = filepath.Dir(path)
	}
	return askAgentAboutRecord(ctx, env, rec, b.String(), cwd, question, args)
}

func askAgentAboutRecord(ctx context.Context, env tailorkit.Env, rec domain.Record, prompt, cwd, question string, args map[string]any) (tailorkit.Outcome, error) {
	if paneID := tailorkit.StrArg(args, "paneId"); paneID != "" {
		res, err := env.Execute(ctx, "pane.send", map[string]any{"id": paneID, "text": prompt})
		if err != nil {
			return tailorkit.Outcome{}, err
		}
		return tailorkit.Outcome{
			Message:  fmt.Sprintf("Asked pane %s about %s", paneID, rec.Title()),
			Done:     map[string]any{"recordRef": rec.Ref().String(), "paneId": paneID, "question": question, "send": res.Done},
			Warnings: res.Warnings,
		}, nil
	}
	spawnArgs := map[string]any{"title": "Ask · " + rec.Title(), "prompt": prompt}
	if cwd != "" {
		spawnArgs["cwd"] = cwd
	}
	for _, k := range []string{"taskId", "projectId"} {
		if v := strings.TrimSpace(rec.StringProp(k)); v != "" {
			spawnArgs[k] = v
		}
	}
	tailorkit.PassLaunchChoice(spawnArgs, args)
	res, err := env.Execute(ctx, "pane.spawn", spawnArgs)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	paneRec, _ := res.Done.(domain.Record)
	if paneRec.ID != "" {
		_, _ = env.Store.Relate(ctx, paneRec.Ref(), "references", rec.Ref(), nil)
	}
	return tailorkit.Outcome{
		Message:  fmt.Sprintf("Spawned agent %s to answer about %s", paneRec.ID, rec.Title()),
		Done:     map[string]any{"recordRef": rec.Ref().String(), "paneId": paneRec.ID, "pane": paneRec, "question": question},
		UIEffect: "focus_agents",
		Warnings: res.Warnings,
	}, nil
}

func runAgentTaskOpenTurn(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("agent_task.open_turn", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	rec, err := env.Store.Get(ctx, domain.Ref{Kind: "agent_task", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	turnID := strings.TrimSpace(rec.StringProp("lastTurnId"))
	if turnID == "" {
		_, turnID = tailorkit.ResolveSourcePaneTurn(ctx, env.Store, rec)
	}
	if turnID == "" {
		return tailorkit.Outcome{}, fmt.Errorf("agent task %q has no linked turn", rec.Title())
	}
	tr, err := env.Store.Get(ctx, domain.Ref{Kind: "turn", ID: turnID})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	return nounactions.ShowRecordOutcome("Opened turn "+tr.ID, tr), nil
}

func runAgentTaskPromoteToTask(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("agent_task.promote_to_task", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	rec, err := env.Store.Get(ctx, domain.Ref{Kind: "agent_task", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	out, err := nounactions.CreateLinkedTask(ctx, env, rec, args, "promoted_from", strings.TrimSpace(rec.StringProp("request")), "p2")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	if doneMap, ok := out.Done.(map[string]any); ok {
		if taskRec, ok := doneMap["task"].(domain.Record); ok && taskRec.ID != "" {
			if strings.TrimSpace(rec.StringProp("taskId")) == "" {
				_, _ = env.Store.SetProperty(ctx, rec.Ref(), "taskId", taskRec.ID)
			}
			_, _ = env.Store.Relate(ctx, rec.Ref(), "tracks", taskRec.Ref(), nil)
		}
	}
	return out, nil
}

func runTurnCopyResponse(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("turn.copy_response", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	tr, err := env.Store.Get(ctx, domain.Ref{Kind: "turn", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	whole := turntext.Whole(ctx, env.Store, tr)
	resp := strings.TrimSpace(cmp.Or(whole.StringProp("response"), whole.StringProp("summary")))
	if resp == "" {
		return tailorkit.Outcome{}, errors.New("turn has no response text to copy")
	}
	copyText(env, resp, tailorkit.CompactPreview(resp, 40))
	return tailorkit.Outcome{Message: fmt.Sprintf("Copied response from turn %s (%d chars)", id, len(resp)), Data: map[string]any{"turnId": id, "response": resp}}, nil
}

func runTurnOpenTranscript(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("turn.open_transcript", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	tr, err := env.Store.Get(ctx, domain.Ref{Kind: "turn", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	path := domain.ResolveCwd(tr.StringProp("transcriptPath"))
	if path == "" {
		if pid := strings.TrimSpace(tr.StringProp("paneId")); pid != "" {
			if pRec, perr := env.Store.Get(ctx, domain.Ref{Kind: "pane", ID: pid}); perr == nil {
				path = domain.ResolveCwd(pRec.StringProp("transcriptPath"))
			}
		}
	}
	if path == "" {
		return tailorkit.Outcome{}, fmt.Errorf("turn %s has no transcriptPath", id)
	}
	if env.OpenExternal != nil {
		env.OpenExternal(path)
	}
	return tailorkit.Outcome{Message: "Opened transcript " + domain.ShortCwd(path), Done: map[string]any{"turnId": id, "path": path}}, nil
}

func runPaneOpenTranscript(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("pane.open_transcript", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	pRec, err := env.Store.Get(ctx, domain.Ref{Kind: "pane", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	path := domain.ResolveCwd(pRec.StringProp("transcriptPath"))
	if path == "" {
		if turns, terr := env.Store.List(ctx, domain.Query{Kind: "turn", Filters: map[string]string{"paneId": id}, Limit: 50}); terr == nil {
			for i := len(turns) - 1; i >= 0; i-- {
				if tp := domain.ResolveCwd(turns[i].StringProp("transcriptPath")); tp != "" {
					path = tp
					break
				}
			}
		}
	}
	if path == "" {
		return tailorkit.Outcome{}, fmt.Errorf("pane %s has no transcriptPath", id)
	}
	if env.OpenExternal != nil {
		env.OpenExternal(path)
	}
	return tailorkit.Outcome{Message: "Opened transcript " + domain.ShortCwd(path), Done: map[string]any{"paneId": id, "path": path}}, nil
}

func runPaneCopySnapshot(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("pane.copy_snapshot", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	if env.Mux == nil {
		return tailorkit.Outcome{}, errors.New("no live multiplexer connected")
	}
	var raw string
	if hs, ok := env.Mux.(interface {
		SnapshotHistory(paneID string) (mux.PaneHistory, error)
	}); ok {
		if h, herr := hs.SnapshotHistory(id); herr == nil && len(h.Lines) > 0 {
			raw = strings.Join(h.Lines, "\n")
		}
	}
	if raw == "" {
		var serr error
		if raw, serr = env.Mux.SnapshotText(id); serr != nil {
			return tailorkit.Outcome{}, serr
		}
	}
	cleaned := cmp.Or(strings.TrimSpace(signals.WithoutChrome(raw)), strings.TrimSpace(signals.CleanTerminalCapture(raw, 0)))
	if cleaned == "" {
		return tailorkit.Outcome{}, fmt.Errorf("pane %s snapshot has no visible text to copy", id)
	}
	copyText(env, cleaned, "Snapshot · "+id)
	return tailorkit.Outcome{Message: fmt.Sprintf("Copied cleaned snapshot of %s (%d bytes)", id, len(cleaned)), Data: map[string]any{"paneId": id, "text": cleaned, "bytes": len(cleaned)}}, nil
}

func runCommentGotoTarget(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("comment.goto_target", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	rec, err := env.Store.Get(ctx, domain.Ref{Kind: "comment", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	ref := domain.Ref{Kind: strings.TrimSpace(rec.StringProp("targetKind")), ID: strings.TrimSpace(rec.StringProp("targetId"))}
	if ref.IsZero() {
		if rels, rerr := env.Store.Related(ctx, rec.Ref(), ""); rerr == nil {
			for _, rel := range rels {
				if rel.Edge == "comments_on" || rel.Edge == "attached_to" {
					ref = tailorkit.OtherEnd(rel, rec.Ref())
					break
				}
			}
		}
	}
	if ref.IsZero() {
		return tailorkit.Outcome{}, fmt.Errorf("comment %q has no target record", rec.Title())
	}
	target, err := env.Store.Get(ctx, ref)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	return nounactions.ShowRecordOutcome(fmt.Sprintf("Opened comment target %s (%s)", target.Title(), target.Ref()), target), nil
}

func runCommentToTask(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("comment.to_task", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	rec, err := env.Store.Get(ctx, domain.Ref{Kind: "comment", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	var parts []string
	if tk, tid := strings.TrimSpace(rec.StringProp("targetKind")), strings.TrimSpace(rec.StringProp("targetId")); tk != "" && tid != "" {
		parts = append(parts, fmt.Sprintf("Target: %s:%s", tk, tid))
	}
	if body := strings.TrimSpace(rec.StringProp("body")); body != "" {
		parts = append(parts, body)
	}
	return nounactions.CreateLinkedTask(ctx, env, rec, args, "from_comment", strings.Join(parts, "\n\n"), "p2")
}

func runSummaryReportGotoSource(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("summary_report.goto_source", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	rec, err := env.Store.Get(ctx, domain.Ref{Kind: "summary_report", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	for _, ref := range []domain.Ref{
		nounactions.ParseRefString(rec.StringProp("targetRef")),
		{Kind: strings.TrimSpace(rec.StringProp("targetKind")), ID: strings.TrimSpace(rec.StringProp("targetId"))},
		{Kind: strings.TrimSpace(rec.StringProp("sourceKind")), ID: strings.TrimSpace(rec.StringProp("sourceId"))},
		{Kind: "pane", ID: strings.TrimSpace(rec.StringProp("paneId"))},
		{Kind: "task", ID: strings.TrimSpace(rec.StringProp("taskId"))},
		{Kind: "project", ID: strings.TrimSpace(rec.StringProp("projectId"))},
	} {
		if ref.Kind == "" || ref.ID == "" {
			continue
		}
		if target, gerr := env.Store.Get(ctx, ref); gerr == nil {
			return nounactions.ShowRecordOutcome(fmt.Sprintf("Opened summary source %s (%s)", target.Title(), target.Ref()), target), nil
		}
	}
	return tailorkit.Outcome{}, fmt.Errorf("summary report %q has no reachable source record", rec.Title())
}

func runPRCopyNumber(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("pr.copy_number", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	rec, err := env.Store.Get(ctx, domain.Ref{Kind: "pr", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	num := rec.IntProp("number")
	if num <= 0 {
		if prs := signals.ExtractPRs(rec.StringProp("url")); len(prs) > 0 {
			num = prs[0].Number
		}
	}
	if num <= 0 {
		return tailorkit.Outcome{}, fmt.Errorf("pr %q has no pull request number", rec.Title())
	}
	text := "#" + strconv.Itoa(num)
	copyText(env, text, rec.Title())
	return tailorkit.Outcome{Message: "Copied " + text, Data: map[string]any{"prId": id, "number": num, "text": text}}, nil
}

func runLinkCopyMarkdown(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("link.copy_markdown", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	rec, err := env.Store.Get(ctx, domain.Ref{Kind: "link", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	u := strings.TrimSpace(rec.StringProp("url"))
	if u == "" {
		return tailorkit.Outcome{}, fmt.Errorf("link %q has no url", rec.Title())
	}
	title := strings.ReplaceAll(cmp.Or(strings.TrimSpace(rec.Title()), u), "]", `\]`)
	md := fmt.Sprintf("[%s](%s)", title, u)
	copyText(env, md, title)
	return tailorkit.Outcome{Message: "Copied Markdown link: " + md, Data: map[string]any{"linkId": id, "title": title, "url": u, "markdown": md}}, nil
}
