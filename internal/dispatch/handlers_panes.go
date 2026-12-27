package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/mux"
	"bright/internal/store"
	"bright/internal/turntext"
)

func (d *Dispatcher) dispatchPaneAndTurnAction(ctx context.Context, actionID string, args map[string]any) (Result, bool, error) {
	switch actionID {
	// --- Panes & Multiplexer ---
	case "pane.list":
		if d.mux != nil {
			live := d.mux.List()
			if len(live) > 0 {
				return Result{ActionID: actionID, Message: fmt.Sprintf("%d live pane(s)", len(live)), Data: live}, true, nil
			}
		}
		recs, err := d.store.List(ctx, domain.Query{Kind: "pane"})
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%d pane(s)", len(recs)), Data: recs}, true, nil

	case "pane.spawn":
		profileID := strings.TrimSpace(strArg(args, "profileId"))
		var profRec domain.Record
		var hasProfile bool
		if profileID != "" {
			if rec, err := d.store.Get(ctx, domain.Ref{Kind: "profile", ID: profileID}); err == nil {
				profRec = rec
				hasProfile = true
			}
		}
		harness := strArg(args, "harness")
		if harness == "" && hasProfile {
			harness = profRec.StringProp("harness")
		}
		if harness == "" {
			harness = d.store.DefaultHarness(ctx)
		}
		model := strArg(args, "model")
		if model == "" && hasProfile {
			if pm := profRec.StringProp("model"); domain.NamesModel(pm) && !strings.EqualFold(harness, "shell") {
				model = pm
			}
		}
		title := strArg(args, "title")
		cmdOverride := strArg(args, "command")
		cwd := strArg(args, "cwd")
		taskID := strArg(args, "taskId")
		laneID := strings.TrimSpace(strArg(args, "laneId"))
		parentID := strings.TrimSpace(strArg(args, "parentId"))
		orchestratorPaneID := strings.TrimSpace(strArg(args, "orchestratorPaneId"))
		if orchestratorPaneID == "" && parentID != "" {
			orchestratorPaneID = parentID
		}
		if orchestratorPaneID == "" {
			orchestratorPaneID = d.currentStorePaneID(ctx)
		}
		if parentID == "" && orchestratorPaneID != "" {
			parentID = orchestratorPaneID
		}
		prompt := strArg(args, "prompt")
		skipLaneWarn := boolArg(args, "_skipLaneWarn", false)

		var parentRefs []domain.Ref
		if taskID != "" {
			parentRefs = append(parentRefs, domain.Ref{Kind: "task", ID: taskID})
		}
		if laneID != "" {
			parentRefs = append(parentRefs, domain.Ref{Kind: "lane", ID: laneID})
		}
		if parentID != "" {
			parentRefs = append(parentRefs, domain.Ref{Kind: "pane", ID: parentID})
		}
		projIDs := d.resolveInheritedProjects(ctx, parseStringListArg(args["projectId"]), parentRefs...)
		primaryProj := ""
		if len(projIDs) > 0 {
			primaryProj = projIDs[0]
		}
		if cwd == "" && len(projIDs) > 0 {
			cwd = d.projectDefaultCwd(ctx, projIDs)
		}
		if cwd == "" && hasProfile {
			cwd = strings.TrimSpace(profRec.StringProp("cwd"))
		}

		var paneRec domain.Record
		if d.mux != nil {
			var hSpec *mux.HarnessSpec
			if rec, err := d.store.Get(ctx, domain.Ref{Kind: "harness", ID: harness}); err == nil {
				hs := mux.HarnessFromRecord(rec)
				hSpec = &hs
			}
			if hasProfile {
				if extra := strings.TrimSpace(profRec.StringProp("extraArgs")); extra != "" && !strings.EqualFold(harness, "shell") {
					if hSpec == nil {
						hs := mux.BuiltinHarness(harness)
						hSpec = &hs
					}
					if strings.TrimSpace(hSpec.InteractiveArgs) == "" {
						hSpec.InteractiveArgs = extra
					} else {
						hSpec.InteractiveArgs = strings.TrimSpace(hSpec.InteractiveArgs) + " " + extra
					}
				}
			}
			info, err := d.mux.Spawn(mux.SpawnOptions{
				Title:         title,
				Harness:       harness,
				HarnessSpec:   hSpec,
				Model:         model,
				Command:       cmdOverride,
				Cwd:           cwd,
				TaskID:        taskID,
				LaneID:        laneID,
				ProjectID:     primaryProj,
				InitialPrompt: prompt,
			})
			if err != nil {
				return Result{}, true, err
			}
			prompt = cmp.Or(info.Prompt, prompt)
			paneProps := map[string]any{
				"title":     info.Title,
				"harness":   info.Harness,
				"model":     info.Model,
				"runStatus": info.Status,
				"command":   info.Command,
				"cwd":       info.Cwd,
				"taskId":    taskID,
			}
			if profileID != "" {
				paneProps["profileId"] = profileID
			}
			if laneID != "" {
				paneProps["laneId"] = laneID
			}
			if primaryProj != "" {
				paneProps["projectId"] = primaryProj
			}
			if parentID != "" {
				paneProps["parentId"] = parentID
			}
			paneRec, err = d.store.Upsert(ctx, "pane", info.ID, paneProps)
			if err != nil {
				return Result{}, true, err
			}
		} else {
			h := mux.BuiltinHarness(harness)
			if rec, err := d.store.Get(ctx, domain.Ref{Kind: "harness", ID: harness}); err == nil {
				h = mux.HarnessFromRecord(rec)
			}
			if title == "" {
				title = h.Title
			}
			var err error
			paneProps := map[string]any{
				"title":     title,
				"harness":   harness,
				"model":     cmp.Or(model, h.Model),
				"runStatus": "idle",
				"command":   h.Binary,
				"cwd":       cwd,
				"taskId":    taskID,
			}
			if profileID != "" {
				paneProps["profileId"] = profileID
			}
			if laneID != "" {
				paneProps["laneId"] = laneID
			}
			if primaryProj != "" {
				paneProps["projectId"] = primaryProj
			}
			if parentID != "" {
				paneProps["parentId"] = parentID
			}
			paneRec, err = d.store.Create(ctx, "pane", "", paneProps)
			if err != nil {
				return Result{}, true, err
			}
		}
		if taskID != "" {
			_, _ = d.store.Relate(ctx, paneRec.Ref(), EdgeWorksOn, domain.Ref{Kind: "task", ID: taskID}, nil)
		}
		d.applyInheritedProjects(ctx, paneRec, projIDs)
		d.recordCwdUsage(ctx, paneRec.StringProp("cwd"), primaryProj)
		paneRec = d.syncPaneLaneGraph(ctx, paneRec, laneID, orchestratorPaneID)
		if prompt != "" {
			turnProps := map[string]any{
				"role":    "user",
				"status":  "working",
				"harness": harness,
				"prompt":  prompt,
				"paneId":  paneRec.ID,
				"taskId":  taskID,
				"unread":  true,
			}
			if lid := strings.TrimSpace(paneRec.StringProp("laneId")); lid != "" {
				turnProps["laneId"] = lid
			}
			turnRec, err := d.store.Create(ctx, "turn", "", turnProps)
			if err != nil {
				return Result{}, true, fmt.Errorf("record feed turn for %s: %w", paneRec.ID, err)
			}
			d.applyInheritedProjects(ctx, turnRec, projIDs, paneRec.Ref())
			d.scanUserPrompt(ctx, paneRec.ID, taskID, prompt)
		}
		warnings := append(d.paneSoftWarnings(ctx, paneRec, skipLaneWarn), d.modelNotKnown(ctx, harness, model, cmdOverride)...)
		return Result{ActionID: actionID, Message: fmt.Sprintf("Spawned %s (%s)", paneRec.ID, harness), Done: paneRec, Warnings: warnings}, true, nil

	case "pane.run_shell":
		cmdText := strings.TrimSpace(strArg(args, "command"))
		if cmdText == "" {
			cmdText = strings.TrimSpace(strArg(args, "prompt"))
		}
		if cmdText == "" {
			return Result{}, true, errors.New("command is required")
		}
		title := strings.TrimSpace(strArg(args, "title"))
		if title == "" {
			firstLine := strings.TrimSpace(strings.SplitN(cmdText, "\n", 2)[0])
			if r := []rune(firstLine); len(r) > 36 {
				firstLine = string(r[:36]) + "…"
			}
			title = firstLine
		}
		spawnArgs := map[string]any{
			"harness":       "shell",
			"title":         title,
			"prompt":        cmdText,
			"_skipLaneWarn": true,
		}
		if cwd := strings.TrimSpace(strArg(args, "cwd")); cwd != "" {
			spawnArgs["cwd"] = cwd
		}
		if taskID := strings.TrimSpace(strArg(args, "taskId")); taskID != "" {
			spawnArgs["taskId"] = taskID
		}
		if laneID := strings.TrimSpace(strArg(args, "laneId")); laneID != "" {
			spawnArgs["laneId"] = laneID
		}
		if projectID := strings.TrimSpace(strArg(args, "projectId")); projectID != "" {
			spawnArgs["projectId"] = projectID
		}
		if parentID := strings.TrimSpace(strArg(args, "parentId")); parentID != "" {
			spawnArgs["parentId"] = parentID
		}
		res, err := d.Execute(ctx, "pane.spawn", spawnArgs)
		if err != nil {
			return Result{}, true, err
		}
		res.ActionID = actionID
		return res, true, nil

	case "agent.event":
		paneID := strArg(args, "pane")
		state := strArg(args, "state")
		summary := strArg(args, "summary")
		if paneID == "" || state == "" {
			return Result{}, true, errors.New("pane and state are required")
		}
		_, _ = d.store.Upsert(ctx, "pane", paneID, map[string]any{"runStatus": state})
		newest, _ := d.store.SettleTurns(ctx, paneID)
		if tr, ok := newest[paneID]; ok {
			if state == "idle" {
				state = "done" // an agent that reports idle has finished its turn
			}
			patch := map[string]any{"status": domain.TurnStatus(tr.StringProp("status"), state, 0)}
			if summary != "" {
				patch["response"] = summary
			}
			_, _ = d.store.Patch(ctx, tr.Ref(), patch)
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Agent %s -> %s", paneID, state)}, true, nil

	case "pane.send":
		id := strArg(args, "id")
		text := strArg(args, "text")
		if id == "" || text == "" {
			return Result{}, true, errors.New("id and text are required")
		}
		submit := boolArg(args, "submit", true)
		sending, err := d.SendToPane(ctx, PaneText{PaneID: id, Text: text, NoEnter: !submit, Feed: true})
		if err != nil {
			return Result{}, true, err
		}
		if !sending.Sent {
			return sending.result(actionID), true, nil
		}
		paneRec, _ := d.store.Get(ctx, domain.Ref{Kind: "pane", ID: id})
		turnRec, err := d.store.Create(ctx, "turn", "", map[string]any{
			"role":    "user",
			"status":  "working",
			"harness": paneRec.StringProp("harness"),
			"prompt":  text,
			"paneId":  id,
			"taskId":  paneRec.StringProp("taskId"),
			"unread":  true,
		})
		if err != nil {
			return Result{}, true, fmt.Errorf("record feed turn for %s: %w", id, err)
		}
		d.applyInheritedProjects(ctx, turnRec, nil,
			domain.Ref{Kind: "pane", ID: id},
			domain.Ref{Kind: "task", ID: paneRec.StringProp("taskId")},
		)
		d.scanUserPrompt(ctx, id, paneRec.StringProp("taskId"), text)
		AutoTagAndSummarizeOutgoing(ctx, d.store, turnRec.ID, paneRec.StringProp("taskId"), id)
		return Result{ActionID: actionID, Message: fmt.Sprintf("Sent prompt to %s", id), Done: turnRec}, true, nil

	case "pane.snapshot":
		id := strArg(args, "id")
		if d.mux == nil {
			return Result{}, true, errors.New("no live multiplexer in headless CLI invocation")
		}
		txt, err := d.mux.SnapshotText(id)
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Snapshot of %s (%d bytes)", id, len(txt)), Data: txt}, true, nil

	case "pane.copy_mode":
		id := strArg(args, "id")
		var txt string
		if id != "" && d.mux != nil {
			if t, err := d.mux.SnapshotText(id); err == nil {
				txt = t
			}
		}
		return Result{ActionID: actionID, Message: "Copy mode " + cmp.Or(id, "active pane"), Done: txt, UIEffect: "copy_mode"}, true, nil

	case "pane.stop":
		id := strArg(args, "id")
		if d.mux != nil {
			_ = d.mux.Close(id)
		}
		rec, err := d.store.SetProperty(ctx, domain.Ref{Kind: "pane", ID: id}, "runStatus", "exited")
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Killed & closed pane %s", id), Done: rec}, true, nil

	case "pane.assign_task":
		id := strArg(args, "id")
		taskID := strArg(args, "taskId")
		rec, err := d.store.SetProperty(ctx, domain.Ref{Kind: "pane", ID: id}, "taskId", taskID)
		if err != nil {
			return Result{}, true, err
		}
		_, _ = d.store.Relate(ctx, rec.Ref(), "works_on", domain.Ref{Kind: "task", ID: taskID}, nil)
		for _, pid := range d.projectsOfRecord(ctx, domain.Ref{Kind: "task", ID: taskID}) {
			_, _ = d.store.Relate(ctx, rec.Ref(), EdgeInProject, domain.Ref{Kind: "project", ID: pid}, nil)
			d.inheritPaneCwdToProject(ctx, rec, domain.Ref{Kind: "project", ID: pid})
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Assigned %s -> task:%s", id, taskID), Done: rec}, true, nil

	case "pane.pick_layout":
		layout := strArg(args, "layout")
		if layout == "" {
			return Result{ActionID: actionID, Message: "Open layout picker", UIEffect: actionID, Meta: args}, true, nil
		}
		_, _ = d.store.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "mux.layout"}, "value", layout)
		return Result{ActionID: actionID, Message: "Mux layout -> " + layout, UIEffect: actionID, Meta: map[string]any{"layout": layout}}, true, nil

	case "pane.pick":
		return Result{ActionID: actionID, Message: "Open picker: " + actionID, UIEffect: actionID, Meta: args}, true, nil

	// --- Feed Turns ---
	case "turn.create":
		harness := strArg(args, "harness")
		if harness == "" {
			harness = d.store.DefaultHarness(ctx)
		}
		rec, err := d.store.Create(ctx, "turn", "", map[string]any{
			"role":    strArg(args, "role"),
			"status":  strArg(args, "status"),
			"harness": harness,
			"prompt":  strArg(args, "prompt"),
			"paneId":  strArg(args, "paneId"),
			"taskId":  strArg(args, "taskId"),
			"unread":  true,
		})
		if err != nil {
			return Result{}, true, err
		}
		d.applyInheritedProjects(ctx, rec, parseStringListArg(args["projectId"]),
			domain.Ref{Kind: "pane", ID: strArg(args, "paneId")},
			domain.Ref{Kind: "task", ID: strArg(args, "taskId")},
		)
		return Result{ActionID: actionID, Message: fmt.Sprintf("Created turn %s", rec.ID), Done: rec}, true, nil

	case "turn.reply":
		id := strArg(args, "id")
		text := strArg(args, "text")
		orig, err := d.store.Get(ctx, domain.Ref{Kind: "turn", ID: id})
		if err != nil {
			return Result{}, true, err
		}
		if strings.TrimSpace(text) == "" {
			return Result{}, true, errors.New("reply text is required (never sends fabricated filler)")
		}
		paneID := orig.StringProp("paneId")
		harness := orig.StringProp("harness")
		if harness == "" {
			harness = d.store.DefaultHarness(ctx)
		}
		var spawnedNew bool
		if d.mux != nil {
			if paneID != "" {
				if pInfo, ok := d.mux.Get(paneID); ok && pInfo.Alive {
					sending, err := d.SendToPane(ctx, PaneText{PaneID: paneID, Text: text, TaskID: orig.StringProp("taskId"), ReplyToTurnID: orig.ID, Feed: true})
					if err != nil {
						return Result{}, true, err
					}
					if !sending.Sent {
						return sending.result(actionID), true, nil
					}
				} else {
					paneID = ""
				}
			}
			if paneID == "" {
				replySpawnArgs := map[string]any{
					"harness": harness,
					"taskId":  orig.StringProp("taskId"),
					"prompt":  text,
				}
				if pid := strings.TrimSpace(strArg(args, "profileId")); pid != "" {
					replySpawnArgs["profileId"] = pid
				}
				if mod := strings.TrimSpace(strArg(args, "model")); mod != "" {
					replySpawnArgs["model"] = mod
				}
				if projID := strings.TrimSpace(strArg(args, "projectId")); projID != "" {
					replySpawnArgs["projectId"] = projID
				}
				if cwdArg := strings.TrimSpace(strArg(args, "cwd")); cwdArg != "" {
					replySpawnArgs["cwd"] = cwdArg
				}
				spRes, err := d.Execute(ctx, "pane.spawn", replySpawnArgs)
				if err != nil {
					return Result{}, true, err
				}
				if pRec, ok := spRes.Data.(domain.Record); ok {
					paneID = pRec.ID
					harness = cmp.Or(pRec.StringProp("harness"), harness)
					spawnedNew = true
				}
			}
		}
		var replyRec domain.Record
		if spawnedNew && paneID != "" {
			if turns, lerr := d.store.List(ctx, domain.Query{Kind: "turn", Filters: map[string]string{"paneId": paneID}}); lerr == nil && len(turns) > 0 {
				replyRec = turns[0]
			}
		}
		if replyRec.ID == "" {
			replyRec, err = d.store.Create(ctx, "turn", "", map[string]any{
				"role":    "user",
				"status":  "working",
				"harness": harness,
				"prompt":  text,
				"paneId":  paneID,
				"taskId":  orig.StringProp("taskId"),
				"unread":  true,
			})
			if err != nil {
				return Result{}, true, err
			}
		}
		_, _ = d.store.Relate(ctx, replyRec.Ref(), "replies_to", orig.Ref(), nil)
		d.applyInheritedProjects(ctx, replyRec, nil, orig.Ref(), domain.Ref{Kind: "pane", ID: paneID}, domain.Ref{Kind: "task", ID: orig.StringProp("taskId")})
		if !spawnedNew {
			d.scanUserPrompt(ctx, paneID, orig.StringProp("taskId"), text)
		}
		AutoTagAndSummarizeOutgoing(ctx, d.store, replyRec.ID, orig.StringProp("taskId"), paneID)
		return Result{ActionID: actionID, Message: fmt.Sprintf("Replied to %s -> %s", id, replyRec.ID), Done: replyRec}, true, nil

	case "turn.answer":
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "turn", ID: strArg(args, "id")})
		if err != nil {
			return Result{}, true, err
		}
		replies := domain.Replies(turntext.Whole(ctx, d.store, rec).StringProp("response"))
		data := map[string]any{"id": rec.ID, "answer": "", "earlierReplies": []string{}, domain.ReplyTimesProp: domain.RecordStringSlice(rec.Props[domain.ReplyTimesProp])}
		if n := len(replies); n > 0 {
			data["answer"], data["earlierReplies"] = replies[n-1], replies[:n-1]
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Answer of %s", rec.ID), Data: data}, true, nil

	case "turn.toggle_read":
		id := strArg(args, "id")
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "turn", ID: id})
		if err != nil {
			return Result{}, true, err
		}
		next := !rec.BoolProp("unread")
		updated, err := d.setPropertyWithRules(ctx, rec.Ref(), "unread", next)
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Turn %s unread=%v", id, next), Done: updated}, true, nil

	case "turn.toggle_star":
		id := strArg(args, "id")
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "turn", ID: id})
		if err != nil {
			return Result{}, true, err
		}
		next := !rec.BoolProp("starred")
		updated, err := d.setPropertyWithRules(ctx, rec.Ref(), "starred", next)
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Turn %s starred=%v", id, next), Done: updated}, true, nil

	case "turn.summarize":
		id := strArg(args, "id")
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "turn", ID: id})
		if err != nil {
			return Result{}, true, err
		}
		summary := domain.BuildTurnSummary(turntext.Read(ctx, d.store, rec))
		if summary == "" {
			return Result{ActionID: actionID, Message: nothingToSummarize, Done: rec}, true, nil
		}
		updated, err := d.store.SetProperty(ctx, rec.Ref(), "summary", summary)
		if err != nil {
			return Result{}, true, err
		}
		_ = d.store.SaveSummaryCall(ctx, store.SummaryCall{TurnID: id, Result: store.SummaryByHand, At: time.Now()})
		if pid := rec.StringProp("paneId"); pid != "" {
			_, _, _ = UpsertPaneSummaryReport(d.forSender(ctx), d.store, pid)
		}
		return Result{ActionID: actionID, Message: "Summarized " + id, Done: updated}, true, nil
	}
	return Result{}, false, nil
}
