package dispatch

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"bright/internal/domain"
	"bright/internal/mux"
	"bright/internal/store"
)

func (d *Dispatcher) dispatchBuiltin(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	switch actionID {
	// --- Universal Record & Schema ---
	case "record.list":
		recs, err := d.store.List(ctx, domain.Query{
			Kind:   strArg(args, "kind"),
			Search: strArg(args, "search"),
			Limit:  intArg(args, "limit"),
		})
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%d record(s)", len(recs)), Data: recs}, nil

	case "record.show":
		ref := domain.Ref{Kind: strArg(args, "kind"), ID: strArg(args, "id")}
		rec, err := d.store.Get(ctx, ref)
		if err != nil {
			return Result{}, err
		}
		rels, _ := d.store.Related(ctx, ref, "")
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("%s · %s", rec.Ref(), rec.Title()),
			Data:     map[string]any{"record": rec, "relations": rels},
		}, nil

	case "record.create":
		kind := strArg(args, "kind")
		if kind == "" {
			return Result{}, errors.New("kind is required")
		}
		props := jsonMapArg(args, "props")
		if title := strArg(args, "title"); title != "" {
			props["title"] = title
		}
		rec, err := d.store.Create(ctx, kind, strArg(args, "id"), props)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Created %s", rec.Ref()), Data: rec}, nil

	case "record.set":
		ref := domain.Ref{Kind: strArg(args, "kind"), ID: strArg(args, "id")}
		key := strArg(args, "key")
		if ref.IsZero() || key == "" {
			return Result{}, errors.New("kind, id, and key are required")
		}
		rec, err := d.store.SetProperty(ctx, ref, key, parseTypedValue(strArg(args, "value")))
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Set %s.%s", rec.Ref(), key), Data: rec}, nil

	case "record.delete":
		ref := domain.Ref{Kind: strArg(args, "kind"), ID: strArg(args, "id")}
		closedLive := false
		if ref.Kind == "pane" && d.mux != nil {
			if err := d.mux.Close(ref.ID); err == nil {
				closedLive = true
			}
		}
		if err := d.store.Delete(ctx, ref); err != nil {
			if !(closedLive && errors.Is(err, store.ErrNotFound)) {
				return Result{}, err
			}
		}
		if closedLive {
			return Result{ActionID: actionID, Message: fmt.Sprintf("Killed & closed %s", ref), Data: ref}, nil
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Deleted %s", ref), Data: ref}, nil

	case "record.duplicate":
		ref := domain.Ref{Kind: strArg(args, "kind"), ID: strArg(args, "id")}
		orig, err := d.store.Get(ctx, ref)
		if err != nil {
			return Result{}, err
		}
		cpProps := orig.Clone().Props
		if title := orig.StringProp("title"); title != "" {
			cpProps["title"] = title + " (copy)"
		}
		dup, err := d.store.Create(ctx, orig.Kind, "", cpProps)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Duplicated -> %s", dup.Ref()), Data: dup}, nil

	case "record.undo":
		msg, err := d.store.Undo(ctx)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: msg}, nil

	case "relation.add":
		from := domain.Ref{Kind: strArg(args, "fromKind"), ID: strArg(args, "fromId")}
		to := domain.Ref{Kind: strArg(args, "toKind"), ID: strArg(args, "toId")}
		rel, err := d.store.Relate(ctx, from, strArg(args, "edge"), to, nil)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Related %s -[%s]-> %s", from, rel.Edge, to), Data: rel}, nil

	case "relation.list":
		ref := domain.Ref{Kind: strArg(args, "kind"), ID: strArg(args, "id")}
		rels, err := d.store.Related(ctx, ref, strArg(args, "edge"))
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%d relation(s)", len(rels)), Data: rels}, nil

	case "noun.define":
		kind := strings.ToLower(strArg(args, "kind"))
		if kind == "" {
			return Result{}, errors.New("kind is required")
		}
		plural := strArg(args, "plural")
		if plural == "" {
			plural = strings.ToUpper(kind[:1]) + kind[1:] + "s"
		}
		icon := strArg(args, "icon")
		if icon == "" {
			icon = "◆"
		}
		color := strArg(args, "color")
		if color == "" {
			color = "cyan"
		}
		rec, err := d.store.Upsert(ctx, "noun", kind, map[string]any{
			"plural":      plural,
			"icon":        icon,
			"color":       color,
			"minorMode":   strArg(args, "minorMode"),
			"description": strArg(args, "description"),
			"columns":     []string{"title", "status"},
			"properties": []map[string]any{
				{"name": "title", "type": "string"},
				{"name": "status", "type": "string"},
			},
		})
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Defined noun %q (zero migrations)", kind), Data: rec}, nil

	case "noun.list":
		schemas, err := d.store.NounSchemas(ctx)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%d noun(s)", len(schemas)), Data: schemas}, nil

	// --- Tasks ---
	case "task.list":
		filters := map[string]string{}
		if st := strArg(args, "status"); st != "" {
			filters["status"] = st
		}
		recs, err := d.store.List(ctx, domain.Query{Kind: "task", Filters: filters})
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%d task(s)", len(recs)), Data: recs}, nil

	case "task.create":
		title := strArg(args, "title")
		if title == "" {
			return Result{}, errors.New("title is required")
		}
		level := 1
		parentID := strArg(args, "parentId")
		if parentID != "" {
			if parent, err := d.store.Get(ctx, domain.Ref{Kind: "task", ID: parentID}); err == nil {
				level = parent.IntProp("level") + 1
			} else {
				level = 2
			}
		}
		rec, err := d.store.Create(ctx, "task", "", map[string]any{
			"title":    title,
			"status":   "todo",
			"priority": strArg(args, "priority"),
			"level":    level,
			"parentId": parentID,
			"harness":  strArg(args, "harness"),
			"cwd":      strArg(args, "cwd"),
		})
		if err != nil {
			return Result{}, err
		}
		if parentID != "" {
			_, _ = d.store.Relate(ctx, rec.Ref(), "child_of", domain.Ref{Kind: "task", ID: parentID}, nil)
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Created task %s", rec.ID), Data: rec}, nil

	case "task.cycle_status":
		id := strArg(args, "id")
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "task", ID: id})
		if err != nil {
			return Result{}, err
		}
		order := []string{"todo", "in_progress", "review", "done"}
		cur := rec.StringProp("status")
		next := order[0]
		for i, st := range order {
			if st == cur {
				next = order[(i+1)%len(order)]
				break
			}
		}
		updated, err := d.store.SetProperty(ctx, rec.Ref(), "status", next)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Task %s -> %s", id, next), Data: updated}, nil

	case "task.dispatch_agent":
		id := strArg(args, "id")
		taskRec, err := d.store.Get(ctx, domain.Ref{Kind: "task", ID: id})
		if err != nil {
			return Result{}, err
		}
		harness := strArg(args, "harness")
		if harness == "" {
			harness = taskRec.StringProp("harness")
		}
		if harness == "" {
			harness = "claude"
		}
		prompt := strArg(args, "prompt")
		if prompt == "" {
			prompt = fmt.Sprintf("Work on task %s: %s", taskRec.ID, taskRec.Title())
		}
		cwd := strArg(args, "cwd")
		if cwd == "" {
			cwd = taskRec.StringProp("cwd")
		}
		spawnRes, err := d.Execute(ctx, "pane.spawn", map[string]any{
			"harness": harness,
			"title":   fmt.Sprintf("%s · %s", harness, taskRec.Title()),
			"cwd":     cwd,
			"taskId":  taskRec.ID,
			"prompt":  prompt,
		})
		if err != nil {
			return Result{}, err
		}
		_, _ = d.store.SetProperty(ctx, taskRec.Ref(), "status", "in_progress")
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("Dispatched %s for %s", harness, taskRec.ID),
			Data:     spawnRes.Data,
			UIEffect: "focus_agents",
		}, nil

	case "task.run_pipeline":
		id := strArg(args, "id")
		pipes, err := d.store.List(ctx, domain.Query{Kind: "pipeline", Filters: map[string]string{"taskId": id}})
		if err != nil {
			return Result{}, err
		}
		if len(pipes) == 0 {
			allPipes, _ := d.store.List(ctx, domain.Query{Kind: "pipeline"})
			if len(allPipes) == 0 {
				return Result{}, fmt.Errorf("no pipelines configured for task %s", id)
			}
			pipes = allPipes[:1]
		}
		return d.Execute(ctx, "pipeline.run", map[string]any{"id": pipes[0].ID})

	// --- Panes & Multiplexer ---
	case "pane.list":
		if d.mux != nil {
			live := d.mux.List()
			if len(live) > 0 {
				return Result{ActionID: actionID, Message: fmt.Sprintf("%d live pane(s)", len(live)), Data: live}, nil
			}
		}
		recs, err := d.store.List(ctx, domain.Query{Kind: "pane"})
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%d pane(s)", len(recs)), Data: recs}, nil

	case "pane.spawn":
		harness := strArg(args, "harness")
		if harness == "" {
			harness = "claude"
		}
		title := strArg(args, "title")
		cmdOverride := strArg(args, "command")
		cwd := strArg(args, "cwd")
		taskID := strArg(args, "taskId")
		prompt := strArg(args, "prompt")

		var paneRec domain.Record
		if d.mux != nil {
			var hSpec *mux.HarnessSpec
			if rec, err := d.store.Get(ctx, domain.Ref{Kind: "harness", ID: harness}); err == nil {
				hs := mux.HarnessFromRecord(rec)
				hSpec = &hs
			}
			info, err := d.mux.Spawn(mux.SpawnOptions{
				Title:         title,
				Harness:       harness,
				HarnessSpec:   hSpec,
				Command:       cmdOverride,
				Cwd:           cwd,
				TaskID:        taskID,
				InitialPrompt: prompt,
			})
			if err != nil {
				return Result{}, err
			}
			paneRec, err = d.store.Upsert(ctx, "pane", info.ID, map[string]any{
				"title":     info.Title,
				"harness":   info.Harness,
				"model":     info.Model,
				"runStatus": info.Status,
				"command":   info.Command,
				"cwd":       info.Cwd,
				"taskId":    taskID,
			})
			if err != nil {
				return Result{}, err
			}
		} else {
			h := mux.BuiltinHarness(harness)
			if title == "" {
				title = h.Title
			}
			var err error
			paneRec, err = d.store.Create(ctx, "pane", "", map[string]any{
				"title":     title,
				"harness":   harness,
				"model":     h.Model,
				"runStatus": "idle",
				"command":   h.Binary,
				"cwd":       cwd,
				"taskId":    taskID,
			})
			if err != nil {
				return Result{}, err
			}
		}
		if taskID != "" {
			_, _ = d.store.Relate(ctx, paneRec.Ref(), "works_on", domain.Ref{Kind: "task", ID: taskID}, nil)
		}
		if prompt != "" {
			_, _ = d.store.Create(ctx, "turn", "", map[string]any{
				"role":    "user",
				"status":  "working",
				"harness": harness,
				"prompt":  prompt,
				"paneId":  paneRec.ID,
				"taskId":  taskID,
				"unread":  true,
			})
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Spawned %s (%s)", paneRec.ID, harness), Data: paneRec}, nil

	case "pane.send":
		id := strArg(args, "id")
		text := strArg(args, "text")
		if id == "" || text == "" {
			return Result{}, errors.New("id and text are required")
		}
		submit := boolArg(args, "submit", true)
		if d.mux != nil {
			if err := d.mux.SendLine(id, text, submit); err != nil {
				return Result{}, err
			}
		}
		paneRec, _ := d.store.Get(ctx, domain.Ref{Kind: "pane", ID: id})
		turnRec, _ := d.store.Create(ctx, "turn", "", map[string]any{
			"role":    "user",
			"status":  "working",
			"harness": paneRec.StringProp("harness"),
			"prompt":  text,
			"paneId":  id,
			"taskId":  paneRec.StringProp("taskId"),
			"unread":  true,
		})
		return Result{ActionID: actionID, Message: fmt.Sprintf("Sent prompt to %s", id), Data: turnRec}, nil

	case "pane.snapshot":
		id := strArg(args, "id")
		if d.mux == nil {
			return Result{}, errors.New("no live multiplexer in headless CLI invocation")
		}
		txt, err := d.mux.SnapshotText(id)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Snapshot of %s (%d bytes)", id, len(txt)), Data: txt}, nil

	case "pane.stop":
		id := strArg(args, "id")
		if d.mux != nil {
			_ = d.mux.Close(id)
		}
		rec, err := d.store.SetProperty(ctx, domain.Ref{Kind: "pane", ID: id}, "runStatus", "exited")
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Killed & closed pane %s", id), Data: rec}, nil

	case "pane.assign_task":
		id := strArg(args, "id")
		taskID := strArg(args, "taskId")
		rec, err := d.store.SetProperty(ctx, domain.Ref{Kind: "pane", ID: id}, "taskId", taskID)
		if err != nil {
			return Result{}, err
		}
		_, _ = d.store.Relate(ctx, rec.Ref(), "works_on", domain.Ref{Kind: "task", ID: taskID}, nil)
		return Result{ActionID: actionID, Message: fmt.Sprintf("Assigned %s -> task:%s", id, taskID), Data: rec}, nil

	// --- Feed Turns ---
	case "turn.create":
		rec, err := d.store.Create(ctx, "turn", "", map[string]any{
			"role":    strArg(args, "role"),
			"status":  strArg(args, "status"),
			"harness": strArg(args, "harness"),
			"prompt":  strArg(args, "prompt"),
			"paneId":  strArg(args, "paneId"),
			"taskId":  strArg(args, "taskId"),
			"unread":  true,
		})
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Created turn %s", rec.ID), Data: rec}, nil

	case "turn.reply":
		id := strArg(args, "id")
		text := strArg(args, "text")
		orig, err := d.store.Get(ctx, domain.Ref{Kind: "turn", ID: id})
		if err != nil {
			return Result{}, err
		}
		if text == "" {
			text = "Continue and summarize next steps."
		}
		paneID := orig.StringProp("paneId")
		harness := orig.StringProp("harness")
		if harness == "" {
			harness = "claude"
		}
		if d.mux != nil {
			if paneID != "" {
				if pInfo, ok := d.mux.Get(paneID); ok && pInfo.Alive {
					_ = d.mux.SendLine(paneID, text, true)
				} else {
					paneID = ""
				}
			}
			if paneID == "" {
				if spRes, err := d.Execute(ctx, "pane.spawn", map[string]any{
					"harness": harness,
					"taskId":  orig.StringProp("taskId"),
					"prompt":  text,
				}); err == nil {
					if pRec, ok := spRes.Data.(domain.Record); ok {
						paneID = pRec.ID
					}
				}
			}
		}
		replyRec, err := d.store.Create(ctx, "turn", "", map[string]any{
			"role":    "user",
			"status":  "working",
			"harness": orig.StringProp("harness"),
			"prompt":  text,
			"paneId":  paneID,
			"taskId":  orig.StringProp("taskId"),
			"unread":  true,
		})
		if err != nil {
			return Result{}, err
		}
		_, _ = d.store.Relate(ctx, replyRec.Ref(), "replies_to", orig.Ref(), nil)
		return Result{ActionID: actionID, Message: fmt.Sprintf("Replied to %s -> %s", id, replyRec.ID), Data: replyRec}, nil

	case "turn.toggle_read":
		id := strArg(args, "id")
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "turn", ID: id})
		if err != nil {
			return Result{}, err
		}
		next := !rec.BoolProp("unread")
		updated, err := d.store.SetProperty(ctx, rec.Ref(), "unread", next)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Turn %s unread=%v", id, next), Data: updated}, nil

	case "turn.toggle_star":
		id := strArg(args, "id")
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "turn", ID: id})
		if err != nil {
			return Result{}, err
		}
		next := !rec.BoolProp("starred")
		updated, err := d.store.SetProperty(ctx, rec.Ref(), "starred", next)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Turn %s starred=%v", id, next), Data: updated}, nil

	case "turn.summarize":
		id := strArg(args, "id")
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "turn", ID: id})
		if err != nil {
			return Result{}, err
		}
		summary := fmt.Sprintf("[%s/%s] %s", rec.StringProp("harness"), rec.StringProp("status"), rec.StringProp("prompt"))
		updated, err := d.store.SetProperty(ctx, rec.Ref(), "summary", summary)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: "Summarized " + id, Data: updated}, nil

	// --- Pipelines ---
	case "pipeline.list":
		recs, err := d.store.List(ctx, domain.Query{Kind: "pipeline"})
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%d pipeline(s)", len(recs)), Data: recs}, nil

	case "pipeline.run":
		id := strArg(args, "id")
		if d.pipeline == nil {
			return Result{}, errors.New("pipeline engine not configured")
		}
		runRec, err := d.pipeline.Run(ctx, id)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Pipeline %s -> %s (%s)", id, runRec.StringProp("status"), runRec.ID), Data: runRec}, nil

	case "pipeline.status":
		runRec, err := d.store.Get(ctx, domain.Ref{Kind: "run", ID: strArg(args, "runId")})
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Run %s: %s", runRec.ID, runRec.StringProp("status")), Data: runRec}, nil

	// --- Element-Specific Minor Mode Handlers (PR, Slack, Video, Link) ---
	case "pr.diff":
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "pr", ID: strArg(args, "id")})
		if err != nil {
			return Result{}, err
		}
		msg := fmt.Sprintf("PR #%s (%s) on branch %s · checks=%s", rec.StringProp("number"), rec.StringProp("repo"), rec.StringProp("branch"), rec.StringProp("checks"))
		return Result{ActionID: actionID, Message: msg, Data: rec}, nil

	case "pr.review":
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "pr", ID: strArg(args, "id")})
		if err != nil {
			return Result{}, err
		}
		harness := strArg(args, "harness")
		if harness == "" {
			harness = "claude"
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
				return Result{}, err
			}
			if pRec, ok := spRes.Data.(domain.Record); ok {
				_, _ = d.store.Relate(ctx, pRec.Ref(), "reviews", rec.Ref(), nil)
			}
			return Result{ActionID: actionID, Message: fmt.Sprintf("Launched %s review pane for %s", harness, rec.ID), Data: spRes.Data, UIEffect: "focus_agents"}, nil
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
			return Result{}, err
		}
		_, _ = d.store.Relate(ctx, turnRec.Ref(), "reviews", rec.Ref(), nil)
		return Result{ActionID: actionID, Message: fmt.Sprintf("Queued %s review for %s", harness, rec.ID), Data: turnRec}, nil

	case "pr.approve":
		rec, err := d.store.SetProperty(ctx, domain.Ref{Kind: "pr", ID: strArg(args, "id")}, "status", "approved")
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Approved %s", rec.ID), Data: rec}, nil

	case "pr.open":
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "pr", ID: strArg(args, "id")})
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: "PR URL: " + rec.StringProp("url"), Data: rec.StringProp("url")}, nil

	case "slack.reply":
		ref := domain.Ref{Kind: "slack_message", ID: strArg(args, "id")}
		rec, err := d.store.Patch(ctx, ref, map[string]any{
			"status":    "replied",
			"unread":    false,
			"lastReply": strArg(args, "text"),
		})
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Replied to %s (%s)", rec.ID, rec.StringProp("channel")), Data: rec}, nil

	case "slack.promote_task":
		ref := domain.Ref{Kind: "slack_message", ID: strArg(args, "id")}
		msgRec, err := d.store.Get(ctx, ref)
		if err != nil {
			return Result{}, err
		}
		taskRes, err := d.Execute(ctx, "task.create", map[string]any{
			"title":    fmt.Sprintf("[%s] %s", msgRec.StringProp("channel"), msgRec.Title()),
			"priority": "p1",
			"harness":  "claude",
		})
		if err != nil {
			return Result{}, err
		}
		taskRec := taskRes.Data.(domain.Record)
		_, _ = d.store.Relate(ctx, taskRec.Ref(), "promoted_from", msgRec.Ref(), nil)
		_, _ = d.store.SetProperty(ctx, ref, "unread", false)
		return Result{ActionID: actionID, Message: fmt.Sprintf("Promoted %s -> %s", msgRec.ID, taskRec.Ref()), Data: taskRec}, nil

	case "slack.resolve":
		rec, err := d.store.Patch(ctx, domain.Ref{Kind: "slack_message", ID: strArg(args, "id")}, map[string]any{
			"status": "resolved",
			"unread": false,
		})
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Resolved %s", rec.ID), Data: rec}, nil

	case "video.play":
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "video", ID: strArg(args, "id")})
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Play %s (%s)", rec.StringProp("path"), rec.StringProp("duration")), Data: rec}, nil

	case "video.transcribe":
		ref := domain.Ref{Kind: "video", ID: strArg(args, "id")}
		rec, err := d.store.Patch(ctx, ref, map[string]any{
			"status":     "transcribed",
			"transcript": "Queued transcription job via agent pipeline.",
		})
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Transcribed %s", rec.ID), Data: rec}, nil

	case "video.extract_frames":
		ref := domain.Ref{Kind: "video", ID: strArg(args, "id")}
		rec, err := d.store.Patch(ctx, ref, map[string]any{
			"status":        "clipped",
			"keyframesNote": "Deterministic keyframe extraction scheduled (1fps).",
		})
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Extracted keyframes for %s", rec.ID), Data: rec}, nil

	case "link.open":
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "link", ID: strArg(args, "id")})
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: "Open URL: " + rec.StringProp("url"), Data: rec.StringProp("url")}, nil

	case "link.summarize":
		ref := domain.Ref{Kind: "link", ID: strArg(args, "id")}
		rec, err := d.store.Get(ctx, ref)
		if err != nil {
			return Result{}, err
		}
		harness := strArg(args, "harness")
		if harness == "" {
			harness = "claude"
		}
		if d.mux != nil {
			prompt := fmt.Sprintf("Summarize this link concisely: %s (%s)", rec.StringProp("url"), rec.Title())
			_, _ = d.Execute(ctx, "pane.spawn", map[string]any{
				"harness": harness,
				"title":   "Summarize · " + rec.Title(),
				"prompt":  prompt,
			})
		}
		updated, err := d.store.Patch(ctx, ref, map[string]any{
			"status":  "summarized",
			"summary": fmt.Sprintf("Dispatched %s to summarize %s", harness, rec.StringProp("url")),
		})
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Summarized %s via %s", rec.ID, harness), Data: updated}, nil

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
			return Result{}, errors.New("taskId is required")
		}
		rel, err := d.store.Relate(ctx, domain.Ref{Kind: "task", ID: taskID}, "references", ref, nil)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Attached %s -> task:%s", ref.ID, taskID), Data: rel}, nil

	case "catalog.list":
		all := d.catalog.All()
		return Result{ActionID: actionID, Message: fmt.Sprintf("%d catalog action(s)", len(all)), Data: all}, nil
	}

	return Result{}, fmt.Errorf("no handler registered for action %q", actionID)
}

func (d *Dispatcher) handleUIHeadless(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	switch actionID {
	case "ui.theme.cycle":
		themes, _ := d.store.List(ctx, domain.Query{Kind: "theme", SortBy: "id"})
		curRec, _ := d.store.Get(ctx, domain.Ref{Kind: "setting", ID: "ui.theme"})
		cur := curRec.StringProp("value")
		if len(themes) == 0 {
			return Result{ActionID: actionID, Message: "No themes available"}, nil
		}
		next := themes[0].ID
		for i, th := range themes {
			if th.ID == cur {
				next = themes[(i+1)%len(themes)].ID
				break
			}
		}
		_, _ = d.store.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "ui.theme"}, "value", next)
		return Result{ActionID: actionID, Message: "Theme -> " + next, Data: next}, nil

	case "ui.minor_mode.toggle":
		modeID := strArg(args, "mode")
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "mode", ID: modeID})
		if err != nil {
			return Result{}, err
		}
		next := !rec.BoolProp("enabled")
		updated, err := d.store.SetProperty(ctx, rec.Ref(), "enabled", next)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Minor mode %s enabled=%v", modeID, next), Data: updated}, nil

	default:
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("UI effect %s queued", actionID),
			UIEffect: actionID,
			Meta:     args,
		}, nil
	}
}
