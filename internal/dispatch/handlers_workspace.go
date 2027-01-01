package dispatch

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/scheduler/dailyat"
	"ofam.dev/mabuchii/internal/web/webshare"
)

func (d *Dispatcher) dispatchWorkspaceAction(ctx context.Context, actionID string, args map[string]any) (Result, bool, error) {
	switch actionID {
	case "command.create":
		title, cmdText := strings.TrimSpace(strArg(args, "title")), strings.TrimSpace(strArg(args, "command"))
		if title == "" || cmdText == "" {
			return Result{}, true, errors.New("title and command are required")
		}
		props := map[string]any{"title": title, "command": cmdText, "starred": boolArg(args, "starred", false)}
		copyNonEmptyArgs(props, args, "cwd", "description", "taskId", "projectId")
		rec, err := d.store.Create(ctx, "command", "", props)
		if err != nil {
			return Result{}, true, err
		}
		taskID := strings.TrimSpace(strArg(args, "taskId"))
		if taskID != "" {
			_, _ = d.store.Relate(ctx, rec.Ref(), "attached_to", domain.Ref{Kind: "task", ID: taskID}, nil)
		}
		d.applyInheritedProjects(ctx, rec, parseStringListArg(strArg(args, "projectId")), domain.Ref{Kind: "task", ID: taskID}, domain.Ref{Kind: "pane", ID: rec.StringProp("paneId")})
		if fresh, ferr := d.store.Get(ctx, rec.Ref()); ferr == nil {
			rec = fresh
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Saved command %s (%s)", rec.Title(), rec.ID), Done: rec}, true, nil

	case "command.list", "command.pick":
		recs, err := d.store.List(ctx, domain.Query{Kind: "command", Limit: 500})
		if err != nil {
			return Result{}, true, err
		}
		starredOnly := actionID == "command.pick" || boolArg(args, "starredOnly", false)
		out := slices.DeleteFunc(recs, func(rec domain.Record) bool {
			return rec.BoolProp("archived") || (starredOnly && !rec.BoolProp("starred"))
		})
		return Result{ActionID: actionID, Message: fmt.Sprintf("%d command(s)", len(out)), Data: out}, true, nil

	case "command.run":
		id := strings.TrimSpace(strArg(args, "id"))
		if id == "" {
			return Result{}, true, errors.New("command id is required")
		}
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "command", ID: id})
		if err != nil {
			return Result{}, true, err
		}
		cmdText := strings.TrimSpace(rec.StringProp("command"))
		if cmdText == "" {
			return Result{}, true, fmt.Errorf("command %q has empty command text", rec.Title())
		}
		runArgs := map[string]any{"command": cmdText, "title": rec.Title()}
		for _, k := range []string{"cwd", "taskId", "projectId"} {
			if v := cmp.Or(strings.TrimSpace(strArg(args, k)), strings.TrimSpace(rec.StringProp(k))); v != "" {
				runArgs[k] = v
			}
		}
		if runArgs["projectId"] == nil {
			if pids := d.projectsOfRecord(ctx, rec.Ref()); len(pids) > 0 {
				runArgs["projectId"] = pids[0]
			}
		}
		copyNonEmptyArgs(runArgs, args, "parentId")
		res, err := d.Execute(ctx, "pane.run_shell", runArgs)
		res.ActionID = actionID
		return res, true, err

	case "page.create":
		title := strings.TrimSpace(strArg(args, "title"))
		if title == "" {
			return Result{}, true, errors.New("title is required")
		}
		pageKind := strings.ToLower(strings.TrimSpace(strArg(args, "kind")))
		if pageKind == "" {
			pageKind = "markdown"
			if args["blocks"] != nil {
				pageKind = "blocks"
			}
		}
		if pageKind != "markdown" && pageKind != "blocks" && pageKind != "extension" && pageKind != "pane" {
			return Result{}, true, fmt.Errorf("unsupported page kind %q (expected markdown, blocks, extension, or pane)", pageKind)
		}
		props := map[string]any{"title": title, "pageKind": pageKind, "body": d.rewriteMarkdownLinks(ctx, strArg(args, "body"))}
		copyNonEmptyArgs(props, args, "summary", "slug", "projectId", "binary", "command", "extensionId")
		if origin := strings.ToLower(strings.TrimSpace(strArg(args, "origin"))); origin != "" {
			if origin != "requested" && origin != "auto" {
				return Result{}, true, fmt.Errorf("unsupported page origin %q (expected requested or auto)", origin)
			}
			props["origin"] = origin
		}
		if rawArgs := parseStringListArg(args["args"]); len(rawArgs) > 0 {
			props["args"] = rawArgs
		}
		if _, has := args["pinned"]; has {
			props["pinned"] = boolArg(args, "pinned", false)
		}
		if rawBlocks := args["blocks"]; rawBlocks != nil {
			props["blocks"] = parseBlocksArg(rawBlocks)
		}
		taskID := cmp.Or(strings.TrimSpace(strArg(args, "taskId")), domain.Env("TASK_ID"))
		paneID, slug := d.callerPaneID(ctx, args), strings.TrimSpace(strArg(args, "slug"))
		targetID, existingPage, foundExisting := d.resolvePageCreateTarget(ctx, title, slug)
		if targetID != "" && strings.TrimSpace(domain.FormatValue(props["slug"])) == "" {
			props["slug"] = targetID
		}
		if foundExisting {
			d.preservePageCheckboxes(ctx, existingPage, props, boolArg(args, "resetChecks", false))
		}
		if taskID != "" {
			props["taskId"] = taskID
		}
		if paneID != "" {
			if !foundExisting || strArg(args, "paneId") != "" || strings.TrimSpace(existingPage.StringProp("paneId")) == "" {
				props["paneId"] = paneID
			}
		}
		var rec domain.Record
		var err error
		if targetID != "" {
			rec, err = d.store.Upsert(ctx, "page", targetID, props)
		} else {
			rec, err = d.store.Create(ctx, "page", "", props)
		}
		if err != nil {
			return Result{}, true, err
		}
		if taskID != "" {
			_, _ = d.store.Relate(ctx, rec.Ref(), "attached_to", domain.Ref{Kind: "task", ID: taskID}, nil)
		}
		if paneID != "" {
			_, _ = d.store.Relate(ctx, rec.Ref(), "produced_by", domain.Ref{Kind: "pane", ID: paneID}, nil)
			d.relatePaneArtifact(ctx, paneID, rec.Ref())
		}
		d.applyInheritedProjects(ctx, rec, parseStringListArg(args["projectId"]), domain.Ref{Kind: "task", ID: taskID}, domain.Ref{Kind: "pane", ID: paneID})
		if fresh, ferr := d.store.Get(ctx, rec.Ref()); ferr == nil {
			rec = fresh
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Created page %s (%s)", rec.Title(), rec.ID), Done: rec, UIEffect: "page.open"}, true, nil

	case "page.update":
		id := strings.TrimSpace(strArg(args, "id"))
		if id == "" {
			return Result{}, true, errors.New("page id is required")
		}
		patch := map[string]any{}
		for _, k := range []string{"title", "body", "summary"} {
			if raw := args[k]; raw != nil {
				patch[k] = domain.FormatValue(raw)
			}
		}
		if raw := args["kind"]; raw != nil {
			patch["pageKind"] = domain.FormatValue(raw)
		}
		if raw := args["blocks"]; raw != nil {
			patch["blocks"] = parseBlocksArg(raw)
		}
		for _, k := range []string{"pinned", "unread"} {
			if args[k] != nil {
				patch[k] = boolArg(args, k, false)
			}
		}
		if raw := args["origin"]; raw != nil {
			origin := strings.ToLower(strings.TrimSpace(domain.FormatValue(raw)))
			if origin != "requested" && origin != "auto" {
				return Result{}, true, fmt.Errorf("unsupported page origin %q (expected requested or auto)", origin)
			}
			patch["origin"] = origin
		}
		if body, ok := patch["body"].(string); ok {
			patch["body"] = d.rewriteMarkdownLinks(ctx, body)
		}
		if existing, gerr := d.store.Get(ctx, domain.Ref{Kind: "page", ID: id}); gerr == nil {
			d.preservePageCheckboxes(ctx, existing, patch, boolArg(args, "resetChecks", false))
		}
		rec, err := d.patchWithRules(ctx, domain.Ref{Kind: "page", ID: id}, patch)
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Updated page %s (%s)", rec.Title(), rec.ID), Done: rec}, true, nil

	case "page.list":
		recs, err := d.store.List(ctx, domain.Query{Kind: "page", Limit: 500})
		if err != nil {
			return Result{}, true, err
		}
		taskFilter, projFilter, pinnedOnly := strings.TrimSpace(strArg(args, "taskId")), strings.TrimSpace(strArg(args, "projectId")), boolArg(args, "pinnedOnly", false)
		out := slices.DeleteFunc(recs, func(rec domain.Record) bool {
			return rec.BoolProp("archived") || (pinnedOnly && !rec.BoolProp("pinned")) ||
				(taskFilter != "" && rec.StringProp("taskId") != taskFilter) ||
				(projFilter != "" && rec.StringProp("projectId") != projFilter)
		})
		return Result{ActionID: actionID, Message: fmt.Sprintf("%d page(s)", len(out)), Data: out}, true, nil

	case "page.open":
		id := strings.TrimSpace(strArg(args, "id"))
		if id == "" {
			return Result{ActionID: actionID, Message: "Open custom pages picker", UIEffect: "page.open"}, true, nil
		}
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "page", ID: id})
		if err != nil {
			return Result{}, true, err
		}
		if d.ownersHand(ctx) {
			if err := d.store.NoteOnPage(ctx, rec.ID, domain.PageSeen(time.Now())); err != nil {
				return Result{}, true, err
			}
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Opened page %s", rec.Title()), Done: rec, UIEffect: "page.open"}, true, nil

	case "page.tabs":
		list, err := d.pageTabs(ctx)
		return Result{ActionID: actionID, Message: list.summary(), Data: list}, true, err

	case "page.move", "page.hide", "page.show", "page.pin", "page.unpin", "page.unhide", "page.group", "page.ungroup", "page.order", "page.take_back":
		return d.dispatchPageOrder(ctx, actionID, args)

	case "page.close_tab":
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "page", ID: strings.TrimSpace(strArg(args, "id"))})
		if err != nil {
			return Result{}, true, err
		}
		if err := d.store.NoteOnPage(ctx, rec.ID, domain.PageTabClosed(time.Now())); err != nil {
			return Result{}, true, err
		}
		msg := "Closed the tab of " + rec.Title() + ". The page is still in g v"
		if rec.BoolProp("pinned") {
			msg = rec.Title() + " is pinned: g b on the page takes its tab off"
		}
		return Result{ActionID: actionID, Message: msg, Done: rec}, true, nil

	case "page.cycle_template":
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "page", ID: strings.TrimSpace(strArg(args, "id"))})
		if err != nil {
			return Result{}, true, err
		}
		next := cmp.Or(strings.TrimSpace(strArg(args, "template")), domain.NextTemplate(rec.Template()))
		if !slices.Contains(domain.Templates(), next) {
			return Result{}, true, fmt.Errorf("there is no template %q. Possible: %s", next, strings.Join(domain.Templates(), ", "))
		}
		after, err := d.setPropertyWithRules(ctx, rec.Ref(), domain.TemplateProp, next)
		return Result{ActionID: actionID, Message: rec.Title() + " has the template " + next, Done: after}, true, err

	case "web.open":
		u := strings.TrimSpace(strArg(args, "url"))
		if u == "" {
			u = d.activeWebURL()
		}
		if u != "" {
			cleanURL := RetargetLocalWebURL(u, d.activeWebURL())
			openExternalAsync(d.authLocalWebURL(cleanURL))
			return Result{ActionID: actionID, Message: "Opened Web UI -> " + cleanURL, Done: map[string]any{"url": cleanURL}, UIEffect: "web.open"}, true, nil
		}
		return Result{ActionID: actionID, Message: "Web UI not running (run `mabu web open` or `mabu web serve`)", UIEffect: "web.open"}, true, nil

	case "web.copy_token":
		info := d.resolveWebAuthInfo(ctx)
		tok, _ := info["token"].(string)
		if tok == "" {
			return Result{}, true, errors.New("web auth token not found (is the Mabuchii Web UI running?)")
		}
		copyClipboardAsync(tok)
		webURL, _ := info["webUrl"].(string)
		lanURL, _ := info["lanUrl"].(string)
		msg := "Copied Web auth token"
		if webURL != "" {
			msg += " · " + webURL
		}
		if lanURL != "" {
			msg += " · LAN " + lanURL
		}
		return Result{ActionID: actionID, Message: msg, Data: info, Done: info}, true, nil

	case "web.show_token":
		info := d.resolveWebAuthInfo(ctx)
		tok, _ := info["token"].(string)
		if boolArg(args, "copy", false) && tok != "" {
			copyClipboardAsync(tok)
		}
		webURL, _ := info["webUrl"].(string)
		lanURL, _ := info["lanUrl"].(string)
		msg := "Web UI token"
		if webURL != "" {
			msg += " · " + webURL
		}
		if lanURL != "" {
			msg += " · LAN " + lanURL
		}
		return Result{ActionID: actionID, Message: msg, Data: info, Done: info, UIEffect: "web.show_token"}, true, nil

	case "web.share_start":
		if d.mux == nil {
			return Result{}, true, errors.New("daemon connection required to start web share tunnel")
		}
		starter, ok := d.mux.(interface {
			StartWebShare(ttlMinutes int, password, provider string) (webshare.Status, error)
		})
		if !ok {
			return Result{}, true, errors.New("web share tunnel requires the Mabuchii daemon")
		}
		st, err := starter.StartWebShare(intArg(args, "ttlMinutes"), strArg(args, "password"), strArg(args, "provider"))
		if err != nil {
			return Result{}, true, err
		}
		if boolArg(args, "copy", false) {
			copyClipboardAsync(fmt.Sprintf("%s\nPassword: %s", st.UploadURL, st.Password))
		}
		msg := fmt.Sprintf("Web share active (%s) -> %s · password: %s", st.Provider, st.UploadURL, st.Password)
		return Result{ActionID: actionID, Message: msg, Data: st, Done: st}, true, nil

	case "web.share_stop":
		if d.mux == nil {
			return Result{}, true, errors.New("daemon connection required to stop web share tunnel")
		}
		stopper, ok := d.mux.(interface {
			StopWebShare() (webshare.Status, error)
		})
		if !ok {
			return Result{}, true, errors.New("web share tunnel requires the Mabuchii daemon")
		}
		st, err := stopper.StopWebShare()
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: "Stopped ephemeral web share tunnel", Data: st, Done: st}, true, nil

	case "schedule.create":
		title := strArg(args, "title")
		if title == "" {
			return Result{}, true, errors.New("title is required")
		}
		every, atTime := cmp.Or(max(0, intArg(args, "everySeconds")), 300), strings.TrimSpace(strArg(args, "atTime"))
		nextRun, err := dailyat.FirstRun(atTime, every, time.Now())
		if err != nil {
			return Result{}, true, err
		}
		rec, err := d.store.Create(ctx, "schedule", "", map[string]any{
			"title": title, "enabled": boolArg(args, "enabled", true), "everySeconds": every, "atTime": atTime,
			"maxRuns": intArg(args, "maxRuns"), "runCount": 0, "action": strArg(args, "action"),
			"harness": cmp.Or(strArg(args, "harness"), d.store.DefaultHarness(ctx)), "prompt": strArg(args, "prompt"),
			"checklistId": strArg(args, "checklistId"), "taskId": strArg(args, "taskId"), "nextRunAt": nextRun.Format(time.RFC3339),
		})
		if err != nil {
			return Result{}, true, err
		}
		d.applyInheritedProjects(ctx, rec, parseStringListArg(args["projectId"]), domain.Ref{Kind: "checklist", ID: strArg(args, "checklistId")}, domain.Ref{Kind: "task", ID: strArg(args, "taskId")})
		cadence := fmt.Sprintf("every %ds", every)
		if atTime != "" {
			cadence = "daily at " + atTime
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Created schedule %s (%s)", rec.Title(), cadence), Done: rec}, true, nil

	case "schedule.toggle":
		ref := domain.Ref{Kind: "schedule", ID: strArg(args, "id")}
		rec, err := d.store.Get(ctx, ref)
		if err != nil {
			return Result{}, true, err
		}
		next := !rec.BoolProp("enabled")
		patch := map[string]any{"enabled": next}
		if next && rec.StringProp("nextRunAt") == "" {
			if nextRun, err := dailyat.FirstRun(rec.StringProp("atTime"), rec.IntProp("everySeconds"), time.Now()); err == nil {
				patch["nextRunAt"] = nextRun.Format(time.RFC3339)
			}
		}
		updated, err := d.patchWithRules(ctx, ref, patch)
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Schedule %s enabled=%v", rec.Title(), next), Done: updated}, true, nil

	case "schedule.run_now":
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "schedule", ID: strArg(args, "id")})
		if err != nil {
			return Result{}, true, err
		}
		d.mu.RLock()
		sched := d.scheduler
		d.mu.RUnlock()
		if sched == nil {
			return Result{}, true, errors.New("scheduler not attached")
		}
		st, err := sched.FireSchedule(ctx, rec, time.Now().UTC())
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Triggered %s -> %s", rec.Title(), st)}, true, nil

	case "pomodoro.start", "pomodoro.pause", "pomodoro.stop", "pomodoro.reset", "pomodoro.toggle", "pomodoro.pick":
		res, err := d.dispatchPomodoro(ctx, actionID, args)
		return res, true, err
	}
	return Result{}, false, nil
}

func (d *Dispatcher) dispatchPomodoro(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	id := strArg(args, "id")
	if actionID == "pomodoro.pick" {
		state := strArg(args, "state")
		if state == "" {
			return Result{ActionID: actionID, Message: "Open Pomodoro picker", UIEffect: actionID, Meta: args}, nil
		}
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "pomodoro", ID: cmp.Or(id, "pomo-default")})
		if err != nil {
			return Result{}, err
		}
		return d.applyPomodoroState(ctx, actionID, rec, state)
	}
	rec, err := d.resolvePomodoro(ctx, id)
	if err != nil {
		return Result{}, err
	}
	target := map[string]string{"pomodoro.start": "focus", "pomodoro.pause": "paused", "pomodoro.stop": "stopped", "pomodoro.reset": "reset"}[actionID]
	if actionID == "pomodoro.toggle" {
		if st := rec.StringProp("state"); st == "focus" || st == "break" {
			target = "paused"
		} else {
			target = "focus"
		}
	}
	return d.applyPomodoroState(ctx, "pomodoro."+target, rec, target)
}

func (d *Dispatcher) applyPomodoroState(ctx context.Context, actionID string, rec domain.Record, target string) (Result, error) {
	focusMins, breakMins := cmp.Or(max(0, rec.IntProp("focusMinutes")), 25), cmp.Or(max(0, rec.IntProp("breakMinutes")), 5)
	state := target
	if target == "reset" {
		state = "stopped"
	}
	patch := map[string]any{"state": state}
	if target == "break" {
		patch["remainingSec"] = breakMins * 60
	} else if target == "stopped" || target == "reset" || (target == "focus" && (rec.IntProp("remainingSec") <= 0 || rec.StringProp("state") == "stopped" || rec.StringProp("state") == "break")) {
		patch["remainingSec"] = focusMins * 60
	}
	updated, err := d.patchWithRules(ctx, rec.Ref(), patch)
	if err != nil {
		return Result{}, err
	}
	return Result{ActionID: actionID, Message: fmt.Sprintf("Pomodoro %s -> %s", updated.Title(), updated.StringProp("state")), Done: updated}, nil
}

func (d *Dispatcher) resolvePomodoro(ctx context.Context, id string) (domain.Record, error) {
	for _, cand := range []string{id, "pomo-default"} {
		if cand != "" {
			if rec, err := d.store.Get(ctx, domain.Ref{Kind: "pomodoro", ID: cand}); err == nil {
				return rec, nil
			}
		}
	}
	if list, err := d.store.List(ctx, domain.Query{Kind: "pomodoro", Limit: 1}); err == nil && len(list) > 0 {
		return list[0], nil
	}
	return domain.Record{}, errors.New("no pomodoro timer configured")
}

func parseBlocksArg(raw any) any {
	if s, ok := raw.(string); ok {
		if s = strings.TrimSpace(s); s == "" {
			return []any{}
		}
		var parsed any
		if json.Unmarshal([]byte(s), &parsed) == nil {
			return parsed
		}
	}
	return raw
}
