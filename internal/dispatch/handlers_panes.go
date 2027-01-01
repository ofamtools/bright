package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/turns"
	"ofam.dev/mabuchii/internal/turntext"
	"ofam.dev/mabuchii/internal/workers"
)

func (d *Dispatcher) dispatchPaneAndTurnAction(ctx context.Context, actionID string, args map[string]any) (Result, bool, error) {
	switch actionID {
	case "subagent.list":
		res, err := d.listSubagents(ctx, actionID, strings.TrimSpace(strArg(args, "paneId")))
		return res, true, err

	case "pane.list":
		if d.mux != nil {
			if live := d.mux.List(); len(live) > 0 {
				return Result{ActionID: actionID, Message: fmt.Sprintf("%d live pane(s)", len(live)), Data: live}, true, nil
			}
		}
		recs, err := d.store.List(ctx, domain.Query{Kind: "pane"})
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%d pane(s)", len(recs)), Data: recs}, true, nil

	case "pane.spawn":
		profile := d.launchProfile(ctx, args)
		profileID := cmp.Or(profile.ID, strings.TrimSpace(strArg(args, "profileId")))
		harness := cmp.Or(strArg(args, "harness"), profile.StringProp("harness"), d.store.DefaultHarness(ctx))
		model := cmp.Or(strArg(args, "model"), profileModel(profile))
		title, cmdOverride, cwd, taskID := strArg(args, "title"), strArg(args, "command"), strArg(args, "cwd"), strArg(args, "taskId")
		laneID, parentID := strings.TrimSpace(strArg(args, "laneId")), strings.TrimSpace(strArg(args, "parentId"))
		orchestratorPaneID := cmp.Or(strings.TrimSpace(strArg(args, "orchestratorPaneId")), parentID, d.currentStorePaneID(ctx))
		parentID = cmp.Or(parentID, orchestratorPaneID)
		if laneID == "" {
			laneID = d.defaultSpawnLaneID(ctx, parentID)
		}
		prompt := d.stripPrompt(ctx, strArg(args, "prompt"))
		skipLaneWarn := boolArg(args, "_skipLaneWarn", false)

		var parentRefs []domain.Ref
		for _, p := range [][2]string{{"task", taskID}, {"lane", laneID}, {"pane", parentID}} {
			if p[1] != "" {
				parentRefs = append(parentRefs, domain.Ref{Kind: p[0], ID: p[1]})
			}
		}
		noProject := boolArg(args, withoutProject, false)
		var projIDs []string
		if !noProject {
			projIDs = d.resolveInheritedProjects(ctx, parseStringListArg(args["projectId"]), parentRefs...)
		}
		primaryProj := ""
		if len(projIDs) > 0 {
			primaryProj = projIDs[0]
		}
		if cwd == "" && len(projIDs) > 0 {
			cwd = d.projectDefaultCwd(ctx, projIDs)
		}
		cwd = cmp.Or(cwd, strings.TrimSpace(profile.StringProp("cwd")))

		handoffRec, hasHandoff, herr := d.prepareSpawnHandoff(ctx, args, cwd, laneID, taskID, primaryProj)
		if herr != nil {
			return Result{}, true, herr
		}
		spawnEnv := envArg(args)
		if hasHandoff {
			spawnEnv = append(spawnEnv, domain.DualEnv("HANDOFF_ID", handoffRec.ID)...)
			block := domain.FormatHandoffBlock(handoffRec)
			if strings.TrimSpace(prompt) == "" {
				prompt = block
			} else {
				prompt = prompt + "\n\n" + block
			}
		}

		paneProps := map[string]any{"taskId": taskID}
		for _, kv := range [][2]string{{"profileId", profileID}, {"laneId", laneID}, {"projectId", primaryProj}, {"parentId", parentID}, {"pageId", strings.TrimSpace(strArg(args, "pageId"))}, {"handoffId", handoffRec.ID}} {
			if kv[1] != "" {
				paneProps[kv[0]] = kv[1]
			}
		}
		var (
			paneRec domain.Record
			err     error
		)
		if d.mux != nil {
			var hSpec *mux.HarnessSpec
			if rec, gerr := d.store.Get(ctx, domain.Ref{Kind: "harness", ID: harness}); gerr == nil {
				hs := mux.HarnessFromRecord(rec)
				hSpec = &hs
			}
			info, serr := d.mux.Spawn(mux.SpawnOptions{
				Title: title, Harness: harness, HarnessSpec: withProfileArgs(hSpec, profile),
				Model: model, Command: cmdOverride, Cwd: cwd,
				TaskID: taskID, LaneID: laneID, ProjectID: primaryProj, InitialPrompt: prompt, Env: spawnEnv,
			})
			if serr != nil {
				return Result{}, true, serr
			}
			prompt = cmp.Or(info.Prompt, prompt)
			paneProps["title"], paneProps["harness"], paneProps["model"] = info.Title, info.Harness, info.Model
			paneProps["runStatus"], paneProps["command"], paneProps["cwd"] = info.Status, info.Command, info.Cwd
			paneRec, err = d.store.Upsert(ctx, "pane", info.ID, paneProps)
		} else {
			h := mux.BuiltinHarness(harness)
			if rec, gerr := d.store.Get(ctx, domain.Ref{Kind: "harness", ID: harness}); gerr == nil {
				h = mux.HarnessFromRecord(rec)
			}
			paneProps["title"], paneProps["harness"], paneProps["model"] = cmp.Or(title, h.Title), harness, cmp.Or(model, h.Model)
			paneProps["runStatus"], paneProps["command"], paneProps["cwd"] = "idle", h.Binary, cwd
			paneRec, err = d.store.Create(ctx, "pane", "", paneProps)
		}
		if err != nil {
			return Result{}, true, err
		}
		if taskID != "" {
			_, _ = d.store.Relate(ctx, paneRec.Ref(), EdgeWorksOn, domain.Ref{Kind: "task", ID: taskID}, nil)
			if rootID, ok := d.store.DispatchedParentTask(ctx, taskID); ok {
				_, _ = d.store.Relate(ctx, paneRec.Ref(), "tracks", domain.Ref{Kind: "task", ID: rootID}, nil)
			}
		}
		if !noProject {
			d.applyInheritedProjects(ctx, paneRec, projIDs)
		}
		d.recordCwdUsage(ctx, paneRec.StringProp("cwd"), primaryProj)
		paneRec = d.syncPaneLaneGraph(ctx, paneRec, laneID, orchestratorPaneID)
		if hasHandoff {
			d.bindSpawnHandoff(ctx, handoffRec, paneRec)
		}
		if prompt != "" {
			turnRec, err := turns.For(d.store).Begin(ctx, turns.BeginInput{
				Role: "user", Status: "working", Harness: harness, Prompt: prompt,
				PaneID: paneRec.ID, TaskID: taskID, LaneID: strings.TrimSpace(paneRec.StringProp("laneId")),
				InitiatedBy: d.turnInitiatedBy(ctx, paneRec), Unread: true,
			})
			if err != nil {
				return Result{}, true, fmt.Errorf("record feed turn for %s: %w", paneRec.ID, err)
			}
			if !noProject {
				d.applyInheritedProjects(ctx, turnRec, projIDs, paneRec.Ref())
			}
			d.scanUserPrompt(ctx, paneRec.ID, taskID, prompt)
		}
		warnings := append(d.paneSoftWarnings(ctx, paneRec, skipLaneWarn), d.modelNotKnown(ctx, harness, model, cmdOverride)...)
		return Result{ActionID: actionID, Message: fmt.Sprintf("Spawned %s (%s)", paneRec.ID, harness), Done: paneRec, Warnings: warnings}, true, nil

	case "pane.run_shell":
		cmdText := cmp.Or(strings.TrimSpace(strArg(args, "command")), strings.TrimSpace(strArg(args, "prompt")))
		if cmdText == "" {
			return Result{}, true, errors.New("command is required")
		}
		title := cmp.Or(strings.TrimSpace(strArg(args, "title")), shellFirstLineTitle(cmdText, 36))
		spawnArgs := map[string]any{"harness": "shell", "title": title, "prompt": cmdText, "_skipLaneWarn": true}
		copyNonEmptyArgs(spawnArgs, args, "cwd", "taskId", "laneId", "projectId", "parentId")
		res, err := d.Execute(ctx, "pane.spawn", spawnArgs)
		if err != nil {
			return Result{}, true, err
		}
		res.ActionID = actionID
		return res, true, nil

	case "agent.event":
		paneID, state, summary := strArg(args, "pane"), strArg(args, "state"), strArg(args, "summary")
		if paneID == "" || state == "" {
			return Result{}, true, errors.New("pane and state are required")
		}
		if setter, ok := d.mux.(interface{ SetAgentStatus(paneID, status string) }); ok {
			setter.SetAgentStatus(paneID, state)
		}
		_, _ = d.store.Upsert(ctx, "pane", paneID, map[string]any{"runStatus": state})
		_, _ = turns.For(d.store).Settle(ctx, paneID, func(newest map[string]domain.Record) (domain.Record, map[string]any, bool) {
			tr, ok := newest[paneID]
			if !ok {
				return domain.Record{}, nil, false
			}
			if state == "idle" {
				state = "done"
			}
			patch := map[string]any{"status": domain.TurnStatus(tr.StringProp("status"), state, 0)}
			if summary != "" {
				patch["response"] = summary
			}
			return tr, patch, true
		})
		return Result{ActionID: actionID, Message: fmt.Sprintf("Agent %s -> %s", paneID, state)}, true, nil

	case "pane.send":
		id, text := strArg(args, "id"), d.stripPrompt(ctx, strArg(args, "text"))
		if id == "" || text == "" {
			return Result{}, true, errors.New("id and text are required")
		}
		idemKey := strings.TrimSpace(strArg(args, "idempotencyKey"))
		if idemKey != "" {
			defer d.lockIdempotencyKey(id, idemKey)()
			existing, found, err := d.findIdempotentSend(ctx, id, idemKey, "turn", "message")
			if err != nil {
				return Result{}, true, err
			}
			if found {
				return idempotentDuplicateResult(actionID, idemKey, existing), true, nil
			}
		}
		sending, err := d.SendToPane(ctx, PaneText{PaneID: id, Text: text, NoEnter: !boolArg(args, "submit", true), IdempotencyKey: idemKey, Feed: true})
		if err != nil {
			return Result{}, true, err
		}
		if !sending.Sent {
			return sending.result(actionID), true, nil
		}
		paneRec, _ := d.store.Get(ctx, domain.Ref{Kind: "pane", ID: id})
		if d.ownersHand(ctx) && !store.IsByAgent(ctx) {
			if existing, lerr := d.store.List(ctx, domain.Query{Kind: "turn", Filters: map[string]string{"paneId": id}}); lerr == nil {
				turnOwner := turns.For(d.store)
				for _, tr := range existing {
					if domain.IsFinishedUnreadTurn(tr) {
						_, _ = turnOwner.SetProperty(ctx, tr, "unread", false)
					}
				}
			}
			if paneRec.BoolProp("unread") {
				_, _ = d.store.SetProperty(ctx, paneRec.Ref(), "unread", false)
			}
		}
		var extra map[string]any
		if idemKey != "" {
			extra = map[string]any{"idempotencyKey": idemKey}
		}
		turnRec, err := turns.For(d.store).Begin(ctx, turns.BeginInput{
			Role: "user", Status: "working", Harness: paneRec.StringProp("harness"),
			Prompt: text, PaneID: id, TaskID: paneRec.StringProp("taskId"),
			InitiatedBy: d.turnInitiatedBy(ctx, paneRec), Unread: true, Extra: extra,
		})
		if err != nil {
			return Result{}, true, fmt.Errorf("record feed turn for %s: %w", id, err)
		}
		d.applyInheritedProjects(ctx, turnRec, nil, domain.Ref{Kind: "pane", ID: id}, domain.Ref{Kind: "task", ID: paneRec.StringProp("taskId")})
		d.scanUserPrompt(ctx, id, paneRec.StringProp("taskId"), text)
		workers.AutoTagAndSummarizeOutgoing(ctx, d.store, turnRec.ID, paneRec.StringProp("taskId"), id)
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
		id, taskID := strArg(args, "id"), strArg(args, "taskId")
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

	case "pane.toggle_active_scope":
		res, err := d.toggleActivePanes(ctx, actionID, args)
		return res, true, err

	case "turn.create":
		rec, err := turns.For(d.store).Begin(ctx, turns.BeginInput{
			Role: strArg(args, "role"), Status: strArg(args, "status"),
			Harness: cmp.Or(strArg(args, "harness"), d.store.DefaultHarness(ctx)),
			Prompt:  strArg(args, "prompt"), PaneID: strArg(args, "paneId"), TaskID: strArg(args, "taskId"),
			InitiatedBy: cmp.Or(strArg(args, "initiatedBy"), d.turnInitiatedBy(ctx, d.paneRecord(ctx, strArg(args, "paneId")))), Unread: true,
		})
		if err != nil {
			return Result{}, true, err
		}
		d.applyInheritedProjects(ctx, rec, parseStringListArg(args["projectId"]), domain.Ref{Kind: "pane", ID: strArg(args, "paneId")}, domain.Ref{Kind: "task", ID: strArg(args, "taskId")})
		return Result{ActionID: actionID, Message: fmt.Sprintf("Created turn %s", rec.ID), Done: rec}, true, nil

	case "turn.reply":
		id, text := strArg(args, "id"), d.stripPrompt(ctx, strArg(args, "text"))
		orig, err := d.store.Get(ctx, domain.Ref{Kind: "turn", ID: id})
		if err != nil {
			return Result{}, true, err
		}
		if strings.TrimSpace(text) == "" {
			return Result{}, true, errors.New("reply text is required (never sends fabricated filler)")
		}
		paneID, harness := orig.StringProp("paneId"), cmp.Or(orig.StringProp("harness"), d.store.DefaultHarness(ctx))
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
				replySpawnArgs := map[string]any{"harness": d.launchHarness(ctx, args, harness), "taskId": orig.StringProp("taskId"), "prompt": text}
				passLaunchChoice(replySpawnArgs, args)
				spRes, err := d.Execute(ctx, "pane.spawn", replySpawnArgs)
				if err != nil {
					return Result{}, true, err
				}
				if pRec, ok := spRes.Data.(domain.Record); ok {
					paneID, harness, spawnedNew = pRec.ID, cmp.Or(pRec.StringProp("harness"), harness), true
				}
			}
		}
		var replyRec domain.Record
		if spawnedNew && paneID != "" {
			if list, lerr := d.store.List(ctx, domain.Query{Kind: "turn", Filters: map[string]string{"paneId": paneID}}); lerr == nil && len(list) > 0 {
				replyRec = list[0]
			}
		}
		if replyRec.ID == "" {
			replyRec, err = turns.For(d.store).Begin(ctx, turns.BeginInput{
				Role: "user", Status: "working", Harness: harness, Prompt: text,
				PaneID: paneID, TaskID: orig.StringProp("taskId"),
				InitiatedBy: d.turnInitiatedBy(ctx, d.paneRecord(ctx, paneID)), Unread: true,
			})
			if err != nil {
				return Result{}, true, err
			}
		}
		if orig.BoolProp("unread") {
			_, _ = turns.For(d.store).SetProperty(ctx, orig, "unread", false)
		}
		_, _ = d.store.Relate(ctx, replyRec.Ref(), "replies_to", orig.Ref(), nil)
		if !spawnedNew || !boolArg(args, withoutProject, false) {
			d.applyInheritedProjects(ctx, replyRec, nil, orig.Ref(), domain.Ref{Kind: "pane", ID: paneID}, domain.Ref{Kind: "task", ID: orig.StringProp("taskId")})
		}
		if !spawnedNew {
			d.scanUserPrompt(ctx, paneID, orig.StringProp("taskId"), text)
		}
		workers.AutoTagAndSummarizeOutgoing(ctx, d.store, replyRec.ID, orig.StringProp("taskId"), paneID)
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

	case "turn.summarize":
		id := strArg(args, "id")
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "turn", ID: id})
		if err != nil {
			return Result{}, true, err
		}
		summary := workers.TurnSummaryWithoutModel(ctx, d.store, turntext.Whole(ctx, d.store, rec))
		if summary == "" {
			return Result{ActionID: actionID, Message: workers.NothingToSummarize, Done: rec}, true, nil
		}
		updated, err := turns.For(d.store).SetProperty(ctx, rec, "summary", summary)
		if err != nil {
			return Result{}, true, err
		}
		_ = d.store.SaveSummaryCall(ctx, store.SummaryCall{TurnID: id, Result: store.SummaryByHand, At: time.Now()})
		if pid := rec.StringProp("paneId"); pid != "" {
			_, _, _ = UpsertPaneSummaryReport(d.forSender(ctx), d.store, pid)
		}
		return Result{ActionID: actionID, Message: "Summarized " + id, Done: updated}, true, nil

	case "turn.summarize_again":
		res, err := d.summarizeAgain(ctx, strArg(args, "id"), time.Now())
		res.ActionID = actionID
		return res, true, err
	}
	return Result{}, false, nil
}
