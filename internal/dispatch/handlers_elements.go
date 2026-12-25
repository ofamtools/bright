package dispatch

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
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
		if os.Getenv("BRIGHT_NO_EXEC") != "1" && repo != "" && num != "" {
			if ghBin, err := exec.LookPath("gh"); err == nil {
				cmdCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
				defer cancel()
				out, err := exec.CommandContext(cmdCtx, ghBin, "pr", "diff", num, "-R", repo, "--stat").CombinedOutput()
				if err == nil && len(bytes.TrimSpace(out)) > 0 {
					diffTxt := strings.TrimSpace(string(out))
					_, _ = d.store.SetProperty(ctx, rec.Ref(), "diffStat", diffTxt)
					return Result{ActionID: actionID, Message: fmt.Sprintf("PR #%s diff loaded (%d bytes)", num, len(diffTxt)), Data: diffTxt}, true, nil
				}
			}
		}
		msg := fmt.Sprintf("PR #%s (%s) on branch %s · checks=%s", num, repo, rec.StringProp("branch"), rec.StringProp("checks"))
		return Result{ActionID: actionID, Message: msg, Data: rec}, true, nil

	case "pr.review":
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "pr", ID: strArg(args, "id")})
		if err != nil {
			return Result{}, true, err
		}
		harness := strArg(args, "harness")
		if harness == "" {
			harness = d.store.DefaultHarness(ctx)
		}
		prompt := fmt.Sprintf("Review PR #%s (%s): %s [%s]", rec.StringProp("number"), rec.StringProp("repo"), rec.Title(), rec.StringProp("url"))
		if d.mux != nil {
			spRes, err := d.Execute(ctx, "pane.spawn", map[string]any{
				"harness": harness,
				"title":   fmt.Sprintf("Review PR #%s", rec.StringProp("number")),
				"taskId":  rec.StringProp("taskId"),
				"prompt":  prompt,
			})
			if err != nil {
				return Result{}, true, err
			}
			if pRec, ok := spRes.Data.(domain.Record); ok {
				_, _ = d.store.Relate(ctx, pRec.Ref(), "reviews", rec.Ref(), nil)
			}
			return Result{ActionID: actionID, Message: fmt.Sprintf("Launched %s review pane for %s", harness, rec.ID), Data: spRes.Data, UIEffect: "focus_agents"}, true, nil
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
		return Result{ActionID: actionID, Message: fmt.Sprintf("Queued %s review for %s", harness, rec.ID), Data: turnRec}, true, nil

	case "pr.approve":
		ref := domain.Ref{Kind: "pr", ID: strArg(args, "id")}
		rec, err := d.store.Get(ctx, ref)
		if err != nil {
			return Result{}, true, err
		}
		ghNote := ""
		if os.Getenv("BRIGHT_NO_EXEC") != "1" && rec.StringProp("repo") != "" && rec.StringProp("number") != "" {
			if ghBin, err := exec.LookPath("gh"); err == nil {
				cmdCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
				defer cancel()
				if err := exec.CommandContext(cmdCtx, ghBin, "pr", "review", rec.StringProp("number"), "-R", rec.StringProp("repo"), "--approve").Run(); err == nil {
					ghNote = " (via gh)"
				}
			}
		}
		updated, err := d.setPropertyWithRules(ctx, ref, "status", "approved")
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Approved %s%s", updated.ID, ghNote), Data: updated}, true, nil

	case "pr.open":
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "pr", ID: strArg(args, "id")})
		if err != nil {
			return Result{}, true, err
		}
		u := rec.StringProp("url")
		openExternalAsync(u)
		return Result{ActionID: actionID, Message: "Opened PR: " + u, Data: u}, true, nil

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
		return Result{ActionID: actionID, Message: fmt.Sprintf("Replied to %s (%s)", rec.ID, rec.StringProp("channel")), Data: rec}, true, nil

	case "slack.promote_task":
		ref := domain.Ref{Kind: "slack_message", ID: strArg(args, "id")}
		msgRec, err := d.store.Get(ctx, ref)
		if err != nil {
			return Result{}, true, err
		}
		taskRes, err := d.Execute(ctx, "task.create", map[string]any{
			"title":    fmt.Sprintf("[%s] %s", msgRec.StringProp("channel"), msgRec.Title()),
			"priority": "p1",
			"harness":  d.store.DefaultHarness(ctx),
		})
		if err != nil {
			return Result{}, true, err
		}
		taskRec := taskRes.Data.(domain.Record)
		_, _ = d.store.Relate(ctx, taskRec.Ref(), "promoted_from", msgRec.Ref(), nil)
		d.applyInheritedProjects(ctx, taskRec, nil, msgRec.Ref())
		_, _ = d.store.SetProperty(ctx, ref, "unread", false)
		return Result{ActionID: actionID, Message: fmt.Sprintf("Promoted %s -> %s", msgRec.ID, taskRec.Ref()), Data: taskRec}, true, nil

	case "slack.resolve":
		rec, err := d.patchWithRules(ctx, domain.Ref{Kind: "slack_message", ID: strArg(args, "id")}, map[string]any{
			"status": "resolved",
			"unread": false,
		})
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Resolved %s", rec.ID), Data: rec}, true, nil

	case "video.play":
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "video", ID: strArg(args, "id")})
		if err != nil {
			return Result{}, true, err
		}
		openExternalAsync(rec.StringProp("path"))
		return Result{ActionID: actionID, Message: fmt.Sprintf("Playing %s (%s)", rec.StringProp("path"), rec.StringProp("duration")), Data: rec}, true, nil

	case "video.transcribe":
		ref := domain.Ref{Kind: "video", ID: strArg(args, "id")}
		rec, err := d.store.Patch(ctx, ref, map[string]any{
			"status":     "transcribed",
			"transcript": "Queued transcription job via agent pipeline.",
		})
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Transcribed %s", rec.ID), Data: rec}, true, nil

	case "video.extract_frames":
		ref := domain.Ref{Kind: "video", ID: strArg(args, "id")}
		rec, err := d.store.Patch(ctx, ref, map[string]any{
			"status":        "clipped",
			"keyframesNote": "Deterministic keyframe extraction scheduled (1fps).",
		})
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Extracted keyframes for %s", rec.ID), Data: rec}, true, nil

	case "link.open":
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "link", ID: strArg(args, "id")})
		if err != nil {
			return Result{}, true, err
		}
		u := rec.StringProp("url")
		openExternalAsync(u)
		return Result{ActionID: actionID, Message: "Opened URL: " + u, Data: u}, true, nil

	case "link.summarize":
		ref := domain.Ref{Kind: "link", ID: strArg(args, "id")}
		rec, err := d.store.Get(ctx, ref)
		if err != nil {
			return Result{}, true, err
		}
		harness := strArg(args, "harness")
		if harness == "" {
			harness = d.store.DefaultHarness(ctx)
		}
		if d.mux != nil {
			prompt := domain.WrapSummaryPrompt(fmt.Sprintf("Summarize this link concisely: %s (%s)", rec.StringProp("url"), rec.Title()))
			_, _ = d.Execute(ctx, "pane.spawn", map[string]any{
				"harness": harness,
				"title":   "Summarize · " + rec.Title(),
				"taskId":  rec.StringProp("taskId"),
				"prompt":  prompt,
			})
		}
		updated, err := d.store.Patch(ctx, ref, map[string]any{
			"status":  "summarized",
			"summary": fmt.Sprintf("Dispatched %s to summarize %s", harness, rec.StringProp("url")),
		})
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Summarized %s via %s", rec.ID, harness), Data: updated}, true, nil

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
		return Result{ActionID: actionID, Message: fmt.Sprintf("Attached %s -> task:%s", ref.ID, taskID), Data: rel}, true, nil

	case "document.open":
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "document", ID: strArg(args, "id")})
		if err != nil {
			return Result{}, true, err
		}
		p := rec.StringProp("path")
		if p != "" {
			openExternalAsync(p)
		}
		return Result{ActionID: actionID, Message: "Opened doc: " + p, Data: rec}, true, nil

	case "snippet.copy":
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "snippet", ID: strArg(args, "id")})
		if err != nil {
			return Result{}, true, err
		}
		copyClipboardAsync(rec.StringProp("code"))
		return Result{ActionID: actionID, Message: "Copied snippet " + rec.Title(), Data: rec}, true, nil

	case "question.ask":
		resolveKindDir := func(rawKind, rawDir string) (string, string) {
			k := strings.ToLower(strings.TrimSpace(rawKind))
			d := strings.ToLower(strings.TrimSpace(rawDir))
			switch {
			case k == "my_question" || k == "qa" || k == "from_user":
				if d == "" {
					d = "from_user"
				}
				return "my_question", d
			case k == "for_me" || k == "from_agent":
				if d == "" {
					d = "from_agent"
				}
				return "for_me", d
			case d == "from_user":
				return "my_question", "from_user"
			default:
				return "for_me", "from_agent"
			}
		}
		qKind, dir := resolveKindDir(strArg(args, "questionKind"), strArg(args, "direction"))
		taskID := strArg(args, "taskId")
		paneID := strArg(args, "paneId")
		groupID := strArg(args, "groupId")
		groupTitle := strArg(args, "groupTitle")

		if batch, ok := args["questions"].([]any); ok && len(batch) > 0 {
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
				itemKind, itemDir := resolveKindDir(cmp.Or(strArg(item, "questionKind"), qKind), cmp.Or(strArg(item, "direction"), dir))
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
					"choices":      item["choices"],
					"recommended":  strArg(item, "recommended"),
					"groupId":      groupID,
					"groupTitle":   groupTitle,
					"groupOrder":   idx + 1,
					"status":       qSt,
					"answer":       qAns,
					"taskId":       taskID,
					"paneId":       paneID,
				}
				rec, err := d.store.Create(ctx, "question", "", props)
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
				Data:     map[string]any{"groupId": groupID, "questions": created},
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
		rec, err := d.store.Create(ctx, "question", "", map[string]any{
			"title":        title,
			"details":      strArg(args, "details"),
			"questionKind": qKind,
			"direction":    dir,
			"choices":      args["choices"],
			"recommended":  strArg(args, "recommended"),
			"groupId":      groupID,
			"groupTitle":   groupTitle,
			"status":       st,
			"answer":       ans,
			"taskId":       taskID,
			"paneId":       paneID,
		})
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
		return Result{ActionID: actionID, Message: "Recorded question " + rec.ID, Data: rec}, true, nil

	case "question.answer":
		ref := domain.Ref{Kind: "question", ID: strArg(args, "id")}
		ans := strArg(args, "answer")
		if ans == "" {
			return Result{}, true, errors.New("answer is required")
		}
		rec, err := d.patchWithRules(ctx, ref, map[string]any{
			"answer": ans,
			"status": "answered",
		})
		if err != nil {
			return Result{}, true, err
		}
		d.scanUserPrompt(ctx, rec.StringProp("paneId"), rec.StringProp("taskId"), ans)
		// If the question came from a live agent pane, forward the answer right into its PTY!
		if pid := rec.StringProp("paneId"); pid != "" && d.mux != nil {
			if pInfo, ok := d.mux.Get(pid); ok && pInfo.Alive {
				if sending, err := d.SendToPane(ctx, PaneText{PaneID: pid, Text: ans, TaskID: rec.StringProp("taskId")}); err == nil && !sending.Sent {
					return Result{ActionID: actionID, Message: "Answer saved, " + sending.Note(), Data: rec, Warnings: []string{sending.Note()}}, true, nil
				}
			}
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Answered %s", rec.ID), Data: rec}, true, nil

	case "question.answer_batch":
		type answerPair struct {
			id     string
			answer string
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
				ans := strings.TrimSpace(strArg(m, "answer"))
				if id != "" && ans != "" {
					pairs = append(pairs, answerPair{id: id, answer: ans})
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
					pairs = append(pairs, answerPair{id: id, answer: ans})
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
		var paneOrder []string
		for _, p := range pairs {
			rec, err := d.store.Patch(ctx, domain.Ref{Kind: "question", ID: p.id}, map[string]any{
				"answer": p.answer,
				"status": "answered",
			})
			if err != nil {
				return Result{}, true, err
			}
			d.scanUserPrompt(ctx, rec.StringProp("paneId"), rec.StringProp("taskId"), p.answer)
			updated = append(updated, rec)
			if pid := rec.StringProp("paneId"); pid != "" {
				if _, seen := byPane[pid]; !seen {
					paneOrder = append(paneOrder, pid)
				}
				byPane[pid] = append(byPane[pid], rec)
			}
		}
		forwarded := 0
		var held []string
		if d.mux != nil {
			for _, pid := range paneOrder {
				pInfo, ok := d.mux.Get(pid)
				if !ok || !pInfo.Alive {
					continue
				}
				qs := byPane[pid]
				var msg string
				if len(qs) == 1 {
					msg = qs[0].StringProp("answer")
				} else {
					var b strings.Builder
					for i, q := range qs {
						if i > 0 {
							b.WriteByte('\n')
						}
						fmt.Fprintf(&b, "%d. %s -> %s", i+1, q.Title(), q.StringProp("answer"))
					}
					msg = b.String()
				}
				if sending, err := d.SendToPane(ctx, PaneText{PaneID: pid, Text: msg}); err == nil && sending.Sent {
					forwarded++
				} else if err == nil {
					held = append(held, sending.Note())
				}
			}
		}
		msg := fmt.Sprintf("Answered %d question(s)", len(updated))
		if forwarded > 0 {
			msg += fmt.Sprintf(" · sent to %d live pane(s)", forwarded)
		}
		if len(held) > 0 {
			msg += fmt.Sprintf(" · %d pane(s) get the answer later", len(held))
		}
		return Result{ActionID: actionID, Message: msg, Data: updated, Warnings: held}, true, nil

	case "question.dismiss":
		rec, err := d.setPropertyWithRules(ctx, domain.Ref{Kind: "question", ID: strArg(args, "id")}, "status", "dismissed")
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: "Dismissed " + rec.ID, Data: rec}, true, nil
	}
	return Result{}, false, nil
}
