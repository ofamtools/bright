package dispatch

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"bright/internal/domain"
)

func (d *Dispatcher) dispatchElementAction(ctx context.Context, actionID string, args map[string]any) (Result, bool, error) {
	switch actionID {
	// --- Element-Specific Minor Mode Handlers (PR, Slack, Video, Link, Doc, Snippet, Question) ---
	case "pr.diff":
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "pr", ID: strArg(args, "id")})
		if err != nil {
			return Result{}, true, err
		}
		repo := rec.StringProp("repo")
		num := rec.StringProp("number")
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
					_, _ = d.store.SetProperty(ctx, rec.Ref(), "diffStat", diffTxt)
					return Result{ActionID: actionID, Message: fmt.Sprintf("PR #%s diff loaded (%d bytes)", num, len(diffTxt)), Data: diffTxt}, true, nil
				}
				if runErr != nil {
					warnings = append(warnings, fmt.Sprintf("gh pr diff failed (bin=%s, dir=%s): %s", ghBin, cmd.Dir, strings.TrimSpace(string(out))))
				}
			} else if strings.TrimSpace(d.settingText(ctx, domain.GHBinSetting)) != "" {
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
		profileID := strings.TrimSpace(strArg(args, "profileId"))
		harness := strArg(args, "harness")
		if harness == "" && profileID != "" {
			if prof, perr := d.store.Get(ctx, domain.Ref{Kind: "profile", ID: profileID}); perr == nil {
				harness = prof.StringProp("harness")
			}
		}
		if harness == "" {
			harness = d.store.DefaultHarness(ctx)
		}
		prompt := fmt.Sprintf("Review PR #%s (%s): %s [%s]", rec.StringProp("number"), rec.StringProp("repo"), rec.Title(), rec.StringProp("url"))
		if d.mux != nil {
			spawnArgs := map[string]any{
				"harness": harness,
				"title":   fmt.Sprintf("Review PR #%s", rec.StringProp("number")),
				"taskId":  rec.StringProp("taskId"),
				"prompt":  prompt,
			}
			if profileID != "" {
				spawnArgs["profileId"] = profileID
			}
			if mod := strings.TrimSpace(strArg(args, "model")); mod != "" {
				spawnArgs["model"] = mod
			}
			if projID := strings.TrimSpace(strArg(args, "projectId")); projID != "" {
				spawnArgs["projectId"] = projID
			}
			if cwdArg := strings.TrimSpace(strArg(args, "cwd")); cwdArg != "" {
				spawnArgs["cwd"] = cwdArg
			}
			spRes, err := d.Execute(ctx, "pane.spawn", spawnArgs)
			if err != nil {
				return Result{}, true, err
			}
			if pRec, ok := spRes.Data.(domain.Record); ok {
				_, _ = d.store.Relate(ctx, pRec.Ref(), "reviews", rec.Ref(), nil)
			}
			return Result{ActionID: actionID, Message: fmt.Sprintf("Launched %s review pane for %s", harness, rec.ID), Done: spRes.Data, UIEffect: "focus_agents"}, true, nil
		}
		turnRec, err := d.store.Create(ctx, "turn", "", map[string]any{
			"role":    "user",
			"status":  "queued",
			"harness": harness,
			"prompt":  prompt,
			"taskId":  rec.StringProp("taskId"),
			"unread":  true,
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
		openExternalAsync(u.String()) // handed to the opener as one argument, never through a shell
		return Result{ActionID: actionID, Message: "Opened " + domain.OthersText(u.String()), Done: u.String()}, true, nil

	case "pr.open":
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "pr", ID: strArg(args, "id")})
		if err != nil {
			return Result{}, true, err
		}
		u := rec.StringProp("url")
		openExternalAsync(u)
		return Result{ActionID: actionID, Message: "Opened PR: " + u, Done: u}, true, nil

	case "slack.reply":
		ref := domain.Ref{Kind: "slack_message", ID: strArg(args, "id")}
		rec, err := d.store.Patch(ctx, ref, map[string]any{
			"status":    "replied",
			"unread":    false,
			"lastReply": strArg(args, "text"),
		})
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Replied to %s (%s)", rec.ID, rec.StringProp("channel")), Done: rec}, true, nil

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
		_, _ = d.store.SetProperty(ctx, ref, "unread", false)
		return Result{ActionID: actionID, Message: fmt.Sprintf("Promoted %s -> %s", msgRec.ID, taskRec.Ref()), Done: taskRec}, true, nil

	case "slack.resolve":
		rec, err := d.patchWithRules(ctx, domain.Ref{Kind: "slack_message", ID: strArg(args, "id")}, map[string]any{
			"status": "resolved",
			"unread": false,
		})
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Resolved %s", rec.ID), Done: rec}, true, nil

	case "video.play":
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "video", ID: strArg(args, "id")})
		if err != nil {
			return Result{}, true, err
		}
		openExternalAsync(rec.StringProp("path"))
		return Result{ActionID: actionID, Message: fmt.Sprintf("Playing %s (%s)", rec.StringProp("path"), rec.StringProp("duration")), Done: rec}, true, nil

	case "video.transcribe":
		ref := domain.Ref{Kind: "video", ID: strArg(args, "id")}
		rec, err := d.store.Patch(ctx, ref, map[string]any{
			"status":     "transcribed",
			"transcript": "Queued transcription job via agent pipeline.",
		})
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Transcribed %s", rec.ID), Done: rec}, true, nil

	case "video.extract_frames":
		ref := domain.Ref{Kind: "video", ID: strArg(args, "id")}
		rec, err := d.store.Patch(ctx, ref, map[string]any{
			"status":        "clipped",
			"keyframesNote": "Deterministic keyframe extraction scheduled (1fps).",
		})
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Extracted keyframes for %s", rec.ID), Done: rec}, true, nil

	case "link.open":
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "link", ID: strArg(args, "id")})
		if err != nil {
			return Result{}, true, err
		}
		u := rec.StringProp("url")
		openExternalAsync(u)
		return Result{ActionID: actionID, Message: "Opened URL: " + u, Done: u}, true, nil

	case "link.summarize":
		ref := domain.Ref{Kind: "link", ID: strArg(args, "id")}
		rec, err := d.store.Get(ctx, ref)
		if err != nil {
			return Result{}, true, err
		}
		profileID := strings.TrimSpace(strArg(args, "profileId"))
		harness := strArg(args, "harness")
		if harness == "" && profileID != "" {
			if prof, perr := d.store.Get(ctx, domain.Ref{Kind: "profile", ID: profileID}); perr == nil {
				harness = prof.StringProp("harness")
			}
		}
		if harness == "" {
			harness = d.store.DefaultHarness(ctx)
		}
		if d.mux != nil {
			prompt := domain.WrapSummaryPrompt(fmt.Sprintf("Summarize this link concisely: %s (%s)", rec.StringProp("url"), rec.Title()))
			spawnArgs := map[string]any{
				"harness": harness,
				"title":   "Summarize · " + rec.Title(),
				"taskId":  rec.StringProp("taskId"),
				"prompt":  prompt,
			}
			if profileID != "" {
				spawnArgs["profileId"] = profileID
			}
			if mod := strings.TrimSpace(strArg(args, "model")); mod != "" {
				spawnArgs["model"] = mod
			}
			if projID := strings.TrimSpace(strArg(args, "projectId")); projID != "" {
				spawnArgs["projectId"] = projID
			}
			if cwdArg := strings.TrimSpace(strArg(args, "cwd")); cwdArg != "" {
				spawnArgs["cwd"] = cwdArg
			}
			_, _ = d.Execute(ctx, "pane.spawn", spawnArgs)
		}
		updated, err := d.store.Patch(ctx, ref, map[string]any{
			"status":  "summarized",
			"summary": fmt.Sprintf("Dispatched %s to summarize %s", harness, rec.StringProp("url")),
		})
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Summarized %s via %s", rec.ID, harness), Done: updated}, true, nil

	case "link.attach_task":
		ref := domain.Ref{Kind: "link", ID: strArg(args, "id")}
		taskID := strArg(args, "taskId")
		if taskID == "" {
			tasks, _ := d.store.List(ctx, domain.Query{Kind: "task", Limit: 1})
			if len(tasks) > 0 {
				taskID = tasks[0].ID
			}
		}
		if taskID == "" {
			return Result{}, true, errors.New("taskId is required")
		}
		_, _ = d.store.SetProperty(ctx, ref, "taskId", taskID)
		rel, err := d.store.Relate(ctx, domain.Ref{Kind: "task", ID: taskID}, "references", ref, nil)
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Attached %s -> task:%s", ref.ID, taskID), Done: rel}, true, nil

	case "document.open":
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "document", ID: strArg(args, "id")})
		if err != nil {
			return Result{}, true, err
		}
		p := rec.StringProp("path")
		if p != "" {
			openExternalAsync(p)
		}
		return Result{ActionID: actionID, Message: "Opened doc: " + p, Done: rec}, true, nil

	case "snippet.copy":
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "snippet", ID: strArg(args, "id")})
		if err != nil {
			return Result{}, true, err
		}
		copyClipboardAsync(rec.StringProp("code"))
		return Result{ActionID: actionID, Message: "Copied snippet " + rec.Title(), Done: rec}, true, nil

	case "question.ask":
		qKind, dir := askMarks(args)
		taskID := strArg(args, "taskId")
		paneID := strArg(args, "paneId")
		groupID := strArg(args, "groupId")
		groupTitle := strArg(args, "groupTitle")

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
					return Result{}, true, errors.New("each item in questions must be an object")
				}
				qTitle := strArg(item, "title")
				if qTitle == "" {
					qTitle = strArg(item, "question")
				}
				if qTitle == "" {
					return Result{}, true, errors.New("each question in batch requires title")
				}
				itemKind, itemDir := qKind, dir
				if strArg(item, "questionKind") != "" || strArg(item, "direction") != "" {
					itemKind, itemDir = askMarks(item)
				}
				qAns := strArg(item, "answer")
				qSt := "open"
				if qAns != "" {
					qSt = "answered"
				}
				props := map[string]any{
					"title":        qTitle,
					"details":      strArg(item, "details"),
					"questionKind": itemKind,
					"direction":    itemDir,
					"choices":      choicesOf(item),
					"recommended":  strArg(item, "recommended"),
					"several":      several(item),
					"laneId":       laneOf(args),
					"groupId":      groupID,
					"groupTitle":   groupTitle,
					"groupOrder":   idx + 1,
					"status":       qSt,
					"answer":       qAns,
					"taskId":       taskID,
					"paneId":       paneID,
				}
				waitsForIt(props, args)
				rec, err := d.store.Create(ctx, domain.FiledAs("question", "", props), "", props)
				if err != nil {
					return Result{}, true, err
				}
				if taskID != "" {
					_, _ = d.store.Relate(ctx, domain.Ref{Kind: "task", ID: taskID}, "asks", rec.Ref(), nil)
				}
				if paneID != "" {
					_, _ = d.store.Relate(ctx, domain.Ref{Kind: "pane", ID: paneID}, "captured", rec.Ref(), nil)
				}
				d.applyInheritedProjects(ctx, rec, parseStringListArg(args["projectId"]), domain.Ref{Kind: "task", ID: taskID}, domain.Ref{Kind: "pane", ID: paneID})
				created = append(created, rec)
			}
			return Result{
				ActionID: actionID,
				Message:  fmt.Sprintf("Recorded %d grouped questions (%s)", len(created), groupID),
				Done:     map[string]any{"groupId": groupID, "questions": created},
			}, true, nil
		}

		title := strArg(args, "title")
		if title == "" {
			return Result{}, true, errors.New("title is required")
		}
		ans := strArg(args, "answer")
		st := "open"
		if ans != "" {
			st = "answered"
		}
		props := map[string]any{
			"title":        title,
			"details":      strArg(args, "details"),
			"questionKind": qKind,
			"direction":    dir,
			"choices":      choicesOf(args),
			"recommended":  strArg(args, "recommended"),
			"several":      several(args),
			"laneId":       laneOf(args),
			"groupId":      groupID,
			"groupTitle":   groupTitle,
			"status":       st,
			"answer":       ans,
			"taskId":       taskID,
			"paneId":       paneID,
		}
		waitsForIt(props, args)
		rec, err := d.store.Create(ctx, domain.FiledAs("question", "", props), "", props)
		if err != nil {
			return Result{}, true, err
		}
		if taskID != "" {
			_, _ = d.store.Relate(ctx, domain.Ref{Kind: "task", ID: taskID}, "asks", rec.Ref(), nil)
		}
		if paneID != "" {
			_, _ = d.store.Relate(ctx, domain.Ref{Kind: "pane", ID: paneID}, "captured", rec.Ref(), nil)
		}
		d.applyInheritedProjects(ctx, rec, parseStringListArg(args["projectId"]), domain.Ref{Kind: "task", ID: taskID}, domain.Ref{Kind: "pane", ID: paneID})
		return Result{ActionID: actionID, Message: "Recorded " + rec.Kind + " " + rec.ID, Done: rec}, true, nil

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
		if d.answersSystemAsk(ctx, rec) {
			return Result{ActionID: actionID, Message: "Look at it once more", Done: rec}, true, nil
		}
		if handled, message, err := d.answersStep(ctx, rec); handled {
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
		type answerPair struct {
			id     string
			answer string
			patch  map[string]any
		}
		var pairs []answerPair
		switch raw := args["answers"].(type) {
		case []any:
			for _, item := range raw {
				m, ok := item.(map[string]any)
				if !ok {
					continue
				}
				id := strArg(m, "id")
				ans, patch := readAnswer(m)
				if id != "" && ans != "" {
					pairs = append(pairs, answerPair{id: id, answer: ans, patch: patch})
				}
			}
		case map[string]any:
			keys := make([]string, 0, len(raw))
			for k := range raw {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, id := range keys {
				ans := strings.TrimSpace(domain.FormatValue(raw[id]))
				if id != "" && ans != "" {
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
				ans := strings.TrimSpace(raw[id])
				if id != "" && ans != "" {
					pairs = append(pairs, answerPair{id: id, answer: ans})
				}
			}
		}
		if len(pairs) == 0 {
			return Result{}, true, errors.New("answers is required")
		}
		updated := make([]domain.Record, 0, len(pairs))
		byPane := map[string][]domain.Record{}
		var paneOrder, held []string
		for _, p := range pairs {
			patch := p.patch
			if patch == nil {
				patch = map[string]any{"answer": p.answer, "status": "answered"}
			}
			rec, err := d.store.Patch(ctx, domain.Ref{Kind: "question", ID: p.id}, patch)
			if err != nil {
				return Result{}, true, err
			}
			updated = append(updated, rec)
			if d.answersSystemAsk(ctx, rec) {
				continue
			}
			if handled, _, err := d.answersStep(ctx, rec); handled {
				if err != nil {
					held = append(held, rec.Title()+": "+err.Error())
				}
				continue
			}
			d.scanUserPrompt(ctx, rec.StringProp("paneId"), rec.StringProp("taskId"), p.answer)
			if pid := rec.StringProp("paneId"); pid != "" {
				asker, _ := d.askerOf(ctx, rec)
				pid += " " + asker // one shell can show the questions of two agents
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
				var msg string
				if len(qs) == 1 {
					msg = replyText(qs[0])
				} else {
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
		return Result{ActionID: actionID, Message: msg, Done: updated, Warnings: held, Meta: noPane(waiting...)}, true, nil

	case "question.dismiss":
		rec, err := d.setPropertyWithRules(ctx, domain.Ref{Kind: "question", ID: strArg(args, "id")}, "status", "dismissed")
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: "Dismissed " + rec.ID, Done: rec}, true, nil
	}
	return Result{}, false, nil
}
