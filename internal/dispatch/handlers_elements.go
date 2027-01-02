package dispatch

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/turns"
)

func (d *Dispatcher) dispatchElementAction(ctx context.Context, actionID string, args map[string]any) (Result, bool, error) {
	switch actionID {
	case "pr.diff":
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "pr", ID: strArg(args, "id")})
		if err != nil {
			return Result{}, true, err
		}
		repo, num := rec.StringProp("repo"), rec.StringProp("number")
		var warnings []string
		if !noExec() && repo != "" && num != "" {
			cwd := d.resolvePRCwd(ctx, strArg(args, "cwd"), rec, true)
			cmdCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
			defer cancel()
			cmd, ghBin, err := d.ghCommand(cmdCtx, cwd, "pr", "diff", num, "-R", repo, "--stat")
			if err == nil {
				out, runErr := cmd.CombinedOutput()
				if runErr == nil && len(bytes.TrimSpace(out)) > 0 {
					diffTxt := strings.TrimSpace(string(out))
					_, _ = d.setPropertyWithRules(ctx, rec.Ref(), "diffStat", diffTxt)
					return Result{ActionID: actionID, Message: fmt.Sprintf("PR #%s diff loaded (%d bytes)", num, len(diffTxt)), Data: diffTxt}, true, nil
				}
				if runErr != nil {
					warnings = append(warnings, fmt.Sprintf("gh pr diff failed (bin=%s, dir=%s): %s", ghBin, cmd.Dir, strings.TrimSpace(string(out))))
				}
			} else if d.store.SettingString(ctx, domain.GHBinSetting, "") != "" {
				warnings = append(warnings, err.Error())
			}
		}
		msg := fmt.Sprintf("PR #%s (%s) on branch %s · checks=%s", num, repo, rec.StringProp("branch"), rec.StringProp("checks"))
		return Result{ActionID: actionID, Message: msg, Data: rec, Warnings: warnings}, true, nil

	case "pr.review":
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "pr", ID: strArg(args, "id")})
		if err != nil {
			return Result{}, true, err
		}
		harness := d.launchHarness(ctx, args, "")
		prompt := PRReviewPrompt(rec)
		if d.mux != nil {
			spawnArgs := map[string]any{
				"harness": harness, "title": fmt.Sprintf("Review PR #%s", rec.StringProp("number")),
				"taskId": rec.StringProp("taskId"), "prompt": prompt,
			}
			passLaunchChoice(spawnArgs, args)
			spRes, err := d.Execute(ctx, "pane.spawn", spawnArgs)
			if err != nil {
				return Result{}, true, err
			}
			if pRec, ok := spRes.Data.(domain.Record); ok {
				_, _ = d.store.Relate(ctx, pRec.Ref(), "reviews", rec.Ref(), nil)
			}
			return Result{ActionID: actionID, Message: fmt.Sprintf("Launched %s review pane for %s", harness, rec.ID), Done: spRes.Data, UIEffect: "focus_agents"}, true, nil
		}
		turnRec, err := turns.For(d.store).Begin(ctx, turns.BeginInput{
			Role: "user", Status: "queued", Harness: harness, Prompt: prompt, TaskID: rec.StringProp("taskId"),
			InitiatedBy: d.turnInitiatedBy(ctx, domain.Record{}), Unread: true,
		})
		if err != nil {
			return Result{}, true, err
		}
		_, _ = d.store.Relate(ctx, turnRec.Ref(), "reviews", rec.Ref(), nil)
		return Result{ActionID: actionID, Message: fmt.Sprintf("Queued %s review for %s", harness, rec.ID), Done: turnRec}, true, nil

	case "pr.approve":
		res, err := d.askPullApproval(ctx, actionID, args)
		return res, true, err

	case "prs.read_now":
		if err := d.store.AskSourceRead(ctx, domain.PullsSource, time.Now(), true); err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: "Asked the reader to read your pull requests now"}, true, nil

	case "prs.open_link":
		u, err := url.Parse(strings.TrimSpace(strArg(args, "url")))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return Result{}, true, errors.New("that is no web address, so nothing is opened")
		}
		cleanURL := RetargetLocalWebURL(u.String(), d.activeWebURL())
		openExternalAsync(d.authLocalWebURL(cleanURL))
		return Result{ActionID: actionID, Message: "Opened " + domain.OthersText(cleanURL), Done: cleanURL}, true, nil

	case "slack.promote_task":
		ref := domain.Ref{Kind: "slack_message", ID: strArg(args, "id")}
		msgRec, err := d.store.Get(ctx, ref)
		if err != nil {
			return Result{}, true, err
		}
		taskRes, err := d.Execute(ctx, "task.create", map[string]any{
			"title":    fmt.Sprintf("[%s] %s", msgRec.StringProp("channel"), msgRec.Title()),
			"priority": "p2",
			"harness":  d.store.DefaultHarness(ctx),
		})
		if err != nil {
			return Result{}, true, err
		}
		taskRec := taskRes.Data.(domain.Record)
		_, _ = d.store.Relate(ctx, taskRec.Ref(), "promoted_from", msgRec.Ref(), nil)
		d.applyInheritedProjects(ctx, taskRec, nil, msgRec.Ref())
		_, _ = d.setPropertyWithRules(ctx, ref, "unread", false)
		return Result{ActionID: actionID, Message: fmt.Sprintf("Promoted %s -> %s", msgRec.ID, taskRec.Ref()), Done: taskRec}, true, nil

	case "video.transcribe", "video.extract_frames":
		ref := domain.Ref{Kind: "video", ID: strArg(args, "id")}
		if _, err := d.store.Get(ctx, ref); err != nil {
			return Result{}, true, err
		}
		return Result{}, true, fmt.Errorf("%s is not implemented yet; %s was not modified", actionID, ref)

	case "link.summarize":
		ref := domain.Ref{Kind: "link", ID: strArg(args, "id")}
		rec, err := d.store.Get(ctx, ref)
		if err != nil {
			return Result{}, true, err
		}
		harness := d.launchHarness(ctx, args, "")
		if d.mux != nil {
			spawnArgs := map[string]any{
				"harness": harness, "title": "Summarize · " + rec.Title(), "taskId": rec.StringProp("taskId"),
				"prompt": LinkSummarizePrompt(rec),
			}
			passLaunchChoice(spawnArgs, args)
			_, _ = d.Execute(ctx, "pane.spawn", spawnArgs)
		}
		updated, err := d.patchWithRules(ctx, ref, map[string]any{
			"status":  "summarized",
			"summary": fmt.Sprintf("Dispatched %s to summarize %s", harness, rec.StringProp("url")),
		})
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Summarized %s via %s", rec.ID, harness), Done: updated}, true, nil

	case "question.ask":
		res, err := d.execQuestionAsk(ctx, actionID, args)
		return res, true, err

	case "question.answer":
		ref := domain.Ref{Kind: "question", ID: strArg(args, "id")}
		ans, patch := readAnswer(args)
		if ans == "" {
			return Result{}, true, errors.New("answer is required")
		}
		rec, err := d.patchWithRules(ctx, ref, patch)
		if err != nil {
			return Result{}, true, err
		}
		d.resumeWaitingAgentTasks(ctx, rec)
		if d.answersSystemAsk(ctx, rec) {
			return Result{ActionID: actionID, Message: "Look at it once more", Done: rec}, true, nil
		}
		if handled, message, err := d.answersMabuchii(ctx, rec); handled {
			return Result{ActionID: actionID, Message: message, Done: rec}, true, err
		}
		ans = replyText(rec)
		d.scanUserPrompt(ctx, rec.StringProp("paneId"), rec.StringProp("taskId"), ans)
		if rec.StringProp("paneId") != "" && d.mux != nil {
			if sending, err := d.answerQuestion(ctx, rec, PaneText{Text: ans, TaskID: rec.StringProp("taskId")}); err == nil && sending.Note() != "" {
				return Result{ActionID: actionID, Message: "Answer saved, " + sending.Note(), Done: rec, Warnings: []string{sending.Note()}, Meta: noPane(sending)}, true, nil
			}
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Answered %s", rec.ID), Done: rec}, true, nil

	case "question.answer_batch":
		res, err := d.execQuestionAnswerBatch(ctx, actionID, args)
		return res, true, err
	}
	return Result{}, false, nil
}

// PRReviewPrompt returns the auto-generated prompt used by pr.review.
func PRReviewPrompt(rec domain.Record) string {
	return fmt.Sprintf(
		"Review PR #%s (%s): %s [%s]\n\n"+
			"Audit the diff read-only and emit ACCEPT or REVISE with file:line evidence. "+
			"Emit REVISE on any violation of:\n"+
			"1. Constitutional Laws (no hidden/omitted props, no artificial read-only/CRUD limits, instances as data with no Go special cases, stop-and-document on perceived limits).\n"+
			"2. Single-System, Data-From-Behavior & 3-Bucket Rule (one Property pipeline, one reusable modal, one renderer per surface, no magic policy numbers lacking a setting/noun property, no hardcoded UI key hints, opt-out settings for UI/layout changes).\n"+
			"3. Strict encapsulation & dependency boundaries (internal/archtest).\n"+
			"4. o-family package ownership (flag reusable logic added/duplicated in mabuchii/internal/ when an owning ofam.dev/* / ~/proj/o-* library should own it first).",
		rec.StringProp("number"), rec.StringProp("repo"), rec.Title(), rec.StringProp("url"),
	)
}

// LinkSummarizePrompt returns the auto-generated prompt used by link.summarize.
func LinkSummarizePrompt(rec domain.Record) string {
	return domain.WrapSummaryPrompt(fmt.Sprintf("Summarize this link concisely: %s (%s)", rec.StringProp("url"), rec.Title()))
}

func (d *Dispatcher) createQuestionRecord(ctx context.Context, item, outer map[string]any, title, qKind, dir, groupID, groupTitle string, groupOrder int) (domain.Record, error) {
	ans := d.rewriteMarkdownLinks(ctx, strArg(item, "answer"))
	st := "open"
	if ans != "" {
		st = "answered"
	}
	taskID, paneID := strArg(outer, "taskId"), strArg(outer, "paneId")
	props := map[string]any{
		"title": title, "details": d.rewriteMarkdownLinks(ctx, strArg(item, "details")), "questionKind": qKind, "direction": dir,
		"choices": choicesOf(item), "recommended": strArg(item, "recommended"), "several": several(item),
		"laneId": laneOf(outer), "groupId": groupID, "groupTitle": groupTitle,
		"status": st, "answer": ans, "taskId": taskID, "paneId": paneID,
	}
	if groupOrder > 0 {
		props["groupOrder"] = groupOrder
	}
	if sz := cmp.Or(strArg(item, "size"), strArg(outer, "size")); sz != "" {
		props["size"] = sz
	}
	if tags := parseStringListArg(item["tags"]); len(tags) > 0 {
		props["tags"] = tags
	} else if tags := parseStringListArg(outer["tags"]); len(tags) > 0 {
		props["tags"] = tags
	}
	waitsForIt(props, outer)
	rec, err := d.store.Create(ctx, domain.FiledAs("question", "", props), "", props)
	if err != nil {
		return domain.Record{}, err
	}
	d.attachQuestionRelations(ctx, rec, taskID, strings.TrimSpace(rec.StringProp("paneId")), "", parseStringListArg(outer["projectId"]))
	return rec, nil
}

func (d *Dispatcher) attachQuestionRelations(ctx context.Context, rec domain.Record, taskID, paneID, laneID string, explicitProjects []string) {
	var parentRefs []domain.Ref
	for _, link := range [][3]string{{"task", taskID, "asks"}, {"pane", paneID, "captured"}, {"lane", laneID, "asks"}} {
		if link[1] != "" {
			ref := domain.Ref{Kind: link[0], ID: link[1]}
			_, _ = d.store.Relate(ctx, ref, link[2], rec.Ref(), nil)
			parentRefs = append(parentRefs, ref)
		}
	}
	d.applyInheritedProjects(ctx, rec, explicitProjects, parentRefs...)
}

// resumeWaitingAgentTasks clears stale needs_you status on agent_task records owned by q's pane
// once no other open agent decisions remain waiting on that pane.
func (d *Dispatcher) resumeWaitingAgentTasks(ctx context.Context, q domain.Record) {
	paneID := strings.TrimSpace(q.StringProp("paneId"))
	if paneID == "" {
		return
	}
	for _, kind := range []string{"question", "decision"} {
		open, err := d.store.List(ctx, domain.Query{Kind: kind, Filters: map[string]string{"paneId": paneID, "status": "open"}})
		if err != nil {
			continue
		}
		for _, other := range open {
			if other.ID != q.ID && !other.BoolProp("archived") && domain.AskKind(other) != domain.AskQuestion {
				return
			}
		}
	}
	tasks, err := d.store.List(ctx, domain.Query{Kind: "agent_task", Filters: map[string]string{"paneId": paneID}})
	if err != nil {
		return
	}
	for _, at := range tasks {
		if at.BoolProp("archived") || domain.AgentTaskStatusOf(at) != domain.AgentTaskNeedsYou {
			continue
		}
		_, _ = d.store.Patch(ctx, at.Ref(), map[string]any{"agentStatus": string(domain.AgentTaskWorking)})
	}
}

func (d *Dispatcher) execQuestionAsk(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	qKind, dir := askMarks(args)
	groupID, groupTitle := strArg(args, "groupId"), strArg(args, "groupTitle")
	if batch := askedTogether(args); len(batch) > 0 {
		if groupID == "" {
			groupID = fmt.Sprintf("grp-%d", time.Now().UnixNano())
		}
		if groupTitle == "" {
			groupTitle = strArg(args, "title")
		}
		created := make([]domain.Record, 0, len(batch))
		for idx, raw := range batch {
			item, ok := raw.(map[string]any)
			if !ok {
				return Result{}, errors.New("each item in questions must be an object")
			}
			qTitle := strArg(item, "title")
			if qTitle == "" {
				qTitle = strArg(item, "question")
			}
			if qTitle == "" {
				return Result{}, errors.New("each question in batch requires title")
			}
			itemKind, itemDir := qKind, dir
			if strArg(item, "questionKind") != "" || strArg(item, "direction") != "" {
				itemKind, itemDir = askMarks(item)
			}
			rec, err := d.createQuestionRecord(ctx, item, args, qTitle, itemKind, itemDir, groupID, groupTitle, idx+1)
			if err != nil {
				return Result{}, err
			}
			created = append(created, rec)
		}
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("Recorded %d grouped questions (%s)", len(created), groupID),
			Done:     map[string]any{"groupId": groupID, "questions": created},
		}, nil
	}
	title := strArg(args, "title")
	if title == "" {
		return Result{}, errors.New("title is required")
	}
	rec, err := d.createQuestionRecord(ctx, args, args, title, qKind, dir, groupID, groupTitle, 0)
	if err != nil {
		return Result{}, err
	}
	return Result{ActionID: actionID, Message: "Recorded " + rec.Kind + " " + rec.ID, Done: rec}, nil
}

func (d *Dispatcher) execQuestionAnswerBatch(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	type answerPair struct {
		id, answer string
		patch      map[string]any
	}
	var pairs []answerPair
	switch raw := args["answers"].(type) {
	case []any:
		for _, item := range raw {
			if m, ok := item.(map[string]any); ok {
				id := strArg(m, "id")
				if ans, patch := readAnswer(m); id != "" && ans != "" {
					pairs = append(pairs, answerPair{id: id, answer: ans, patch: patch})
				}
			}
		}
	case map[string]any:
		keys := make([]string, 0, len(raw))
		for k := range raw {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, id := range keys {
			if ans := strings.TrimSpace(domain.FormatValue(raw[id])); id != "" && ans != "" {
				_, patch := readAnswer(map[string]any{"answer": ans})
				pairs = append(pairs, answerPair{id: id, answer: ans, patch: patch})
			}
		}
	case map[string]string:
		keys := make([]string, 0, len(raw))
		for k := range raw {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, id := range keys {
			if ans := strings.TrimSpace(raw[id]); id != "" && ans != "" {
				pairs = append(pairs, answerPair{id: id, answer: ans})
			}
		}
	}
	if len(pairs) == 0 {
		return Result{}, errors.New("answers is required")
	}
	updated := make([]domain.Record, 0, len(pairs))
	byPane := map[string][]domain.Record{}
	var paneOrder, held []string
	for _, p := range pairs {
		patch := p.patch
		if patch == nil {
			patch = map[string]any{"answer": p.answer, "status": "answered", "unread": false}
		}
		rec, err := d.patchWithRules(ctx, domain.Ref{Kind: "question", ID: p.id}, patch)
		if err != nil {
			return Result{}, err
		}
		d.resumeWaitingAgentTasks(ctx, rec)
		updated = append(updated, rec)
		if d.answersSystemAsk(ctx, rec) {
			continue
		}
		if handled, _, err := d.answersMabuchii(ctx, rec); handled {
			if err != nil {
				held = append(held, rec.Title()+": "+err.Error())
			}
			continue
		}
		d.scanUserPrompt(ctx, rec.StringProp("paneId"), rec.StringProp("taskId"), p.answer)
		if pid := rec.StringProp("paneId"); pid != "" {
			asker, _ := d.askerOf(ctx, rec)
			pid += " " + asker
			if _, seen := byPane[pid]; !seen {
				paneOrder = append(paneOrder, pid)
			}
			byPane[pid] = append(byPane[pid], rec)
		}
	}
	forwarded := 0
	var waiting []Sending
	if d.mux != nil {
		for _, pid := range paneOrder {
			qs := byPane[pid]
			msg := replyText(qs[0])
			if len(qs) > 1 {
				var b strings.Builder
				for i, q := range qs {
					if i > 0 {
						b.WriteByte('\n')
					}
					fmt.Fprintf(&b, "%d. %s -> %s", i+1, q.Title(), replyText(q))
				}
				msg = b.String()
			}
			if sending, err := d.answerQuestion(ctx, qs[0], PaneText{Text: msg}); err == nil && sending.Sent {
				forwarded++
			} else if err == nil && sending.Note() != "" {
				held = append(held, sending.Note())
				waiting = append(waiting, sending)
			}
		}
	}
	msg := fmt.Sprintf("Answered %d question(s)", len(updated))
	if forwarded > 0 {
		msg += fmt.Sprintf(" · sent to %d live pane(s)", forwarded)
	}
	if len(held) > 0 {
		msg += " · " + strings.Join(held, " · ")
	}
	return Result{ActionID: actionID, Message: msg, Done: updated, Warnings: held, Meta: noPane(waiting...)}, nil
}
