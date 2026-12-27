package dispatch

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"bright/internal/domain"
)

func (d *Dispatcher) dispatchWorkspaceAction(ctx context.Context, actionID string, args map[string]any) (Result, bool, error) {
	switch actionID {
	case "command.create":
		title := strings.TrimSpace(strArg(args, "title"))
		cmdText := strings.TrimSpace(strArg(args, "command"))
		if title == "" {
			return Result{}, true, errors.New("title is required")
		}
		if cmdText == "" {
			return Result{}, true, errors.New("command is required")
		}
		props := map[string]any{
			"title":   title,
			"command": cmdText,
			"starred": boolArg(args, "starred", false),
		}
		if cwd := strings.TrimSpace(strArg(args, "cwd")); cwd != "" {
			props["cwd"] = cwd
		}
		if desc := strings.TrimSpace(strArg(args, "description")); desc != "" {
			props["description"] = desc
		}
		taskID := strings.TrimSpace(strArg(args, "taskId"))
		if taskID != "" {
			props["taskId"] = taskID
		}
		projectID := strings.TrimSpace(strArg(args, "projectId"))
		if projectID != "" {
			props["projectId"] = projectID
		}
		rec, err := d.store.Create(ctx, "command", "", props)
		if err != nil {
			return Result{}, true, err
		}
		if taskID != "" {
			_, _ = d.store.Relate(ctx, rec.Ref(), "attached_to", domain.Ref{Kind: "task", ID: taskID}, nil)
		}
		d.applyInheritedProjects(ctx, rec, parseStringListArg(projectID), domain.Ref{Kind: "task", ID: taskID})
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
		out := make([]domain.Record, 0, len(recs))
		for _, rec := range recs {
			if rec.BoolProp("archived") {
				continue
			}
			if starredOnly && !rec.BoolProp("starred") {
				continue
			}
			out = append(out, rec)
		}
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
		runArgs := map[string]any{
			"command": cmdText,
			"title":   rec.Title(),
		}
		if cwd := cmp.Or(strings.TrimSpace(strArg(args, "cwd")), strings.TrimSpace(rec.StringProp("cwd"))); cwd != "" {
			runArgs["cwd"] = cwd
		}
		if taskID := cmp.Or(strings.TrimSpace(strArg(args, "taskId")), strings.TrimSpace(rec.StringProp("taskId"))); taskID != "" {
			runArgs["taskId"] = taskID
		}
		if projectID := cmp.Or(strings.TrimSpace(strArg(args, "projectId")), strings.TrimSpace(rec.StringProp("projectId"))); projectID != "" {
			runArgs["projectId"] = projectID
		} else if pids := d.projectsOfRecord(ctx, rec.Ref()); len(pids) > 0 {
			runArgs["projectId"] = pids[0]
		}
		if parentID := strings.TrimSpace(strArg(args, "parentId")); parentID != "" {
			runArgs["parentId"] = parentID
		}
		res, err := d.Execute(ctx, "pane.run_shell", runArgs)
		if err != nil {
			return Result{}, true, err
		}
		res.ActionID = actionID
		return res, true, nil

	case "page.create":
		title := strings.TrimSpace(strArg(args, "title"))
		if title == "" {
			return Result{}, true, errors.New("title is required")
		}
		pageKind := strings.ToLower(strings.TrimSpace(strArg(args, "kind")))
		if pageKind == "" {
			if args["blocks"] != nil {
				pageKind = "blocks"
			} else {
				pageKind = "markdown"
			}
		}
		if pageKind != "markdown" && pageKind != "blocks" {
			return Result{}, true, fmt.Errorf("unsupported page kind %q (expected markdown or blocks)", pageKind)
		}
		props := map[string]any{
			"title":    title,
			"pageKind": pageKind,
			"body":     strArg(args, "body"),
		}
		// A page that is written again under its slug keeps its summary and its pin.
		if summary := strings.TrimSpace(strArg(args, "summary")); summary != "" {
			props["summary"] = summary
		}
		if _, has := args["pinned"]; has {
			props["pinned"] = boolArg(args, "pinned", false)
		}
		if rawBlocks, has := args["blocks"]; has && rawBlocks != nil {
			props["blocks"] = parseBlocksArg(rawBlocks)
		}
		slug := strings.TrimSpace(strArg(args, "slug"))
		if slug != "" {
			props["slug"] = slug
		}
		taskID := cmp.Or(strings.TrimSpace(strArg(args, "taskId")), strings.TrimSpace(os.Getenv("BRIGHT_TASK_ID")))
		if taskID != "" {
			props["taskId"] = taskID
		}
		if projectID := strings.TrimSpace(strArg(args, "projectId")); projectID != "" {
			props["projectId"] = projectID
		}
		paneID := cmp.Or(strings.TrimSpace(strArg(args, "paneId")), strings.TrimSpace(os.Getenv("BRIGHT_PANE_ID")))
		if paneID != "" {
			props["paneId"] = paneID
		}
		var (
			rec domain.Record
			err error
		)
		if slug != "" {
			rec, err = d.store.Upsert(ctx, "page", slug, props)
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
		d.applyInheritedProjects(ctx, rec, parseStringListArg(args["projectId"]),
			domain.Ref{Kind: "task", ID: taskID},
			domain.Ref{Kind: "pane", ID: paneID},
		)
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
			if raw, has := args[k]; has && raw != nil {
				patch[k] = domain.FormatValue(raw)
			}
		}
		if raw, has := args["kind"]; has && raw != nil {
			patch["pageKind"] = domain.FormatValue(raw)
		}
		if rawBlocks, has := args["blocks"]; has && rawBlocks != nil {
			patch["blocks"] = parseBlocksArg(rawBlocks)
		}
		for _, k := range []string{"pinned", "unread"} {
			if raw, has := args[k]; has && raw != nil {
				patch[k] = boolArg(args, k, false)
			}
		}
		rec, err := d.store.Patch(ctx, domain.Ref{Kind: "page", ID: id}, patch)
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Updated page %s (%s)", rec.Title(), rec.ID), Done: rec}, true, nil

	case "page.list":
		recs, err := d.store.List(ctx, domain.Query{Kind: "page", Limit: 500})
		if err != nil {
			return Result{}, true, err
		}
		taskFilter := strings.TrimSpace(strArg(args, "taskId"))
		projFilter := strings.TrimSpace(strArg(args, "projectId"))
		pinnedOnly := boolArg(args, "pinnedOnly", false)
		out := make([]domain.Record, 0, len(recs))
		for _, rec := range recs {
			if rec.BoolProp("archived") {
				continue
			}
			if pinnedOnly && !rec.BoolProp("pinned") {
				continue
			}
			if taskFilter != "" && rec.StringProp("taskId") != taskFilter {
				continue
			}
			if projFilter != "" && rec.StringProp("projectId") != projFilter {
				continue
			}
			out = append(out, rec)
		}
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
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: list.summary(), Data: list}, true, nil

	case "page.move", "page.hide", "page.unhide", "page.group", "page.ungroup", "page.order", "page.take_back":
		return d.dispatchPageOrder(ctx, actionID, args)

	case "page.close_tab":
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "page", ID: strings.TrimSpace(strArg(args, "id"))})
		if err != nil {
			return Result{}, true, err
		}
		if err := d.store.NoteOnPage(ctx, rec.ID, domain.PageTabClosed(time.Now())); err != nil {
			return Result{}, true, err
		}
		message := "Closed the tab of " + rec.Title() + ". The page is still in g v"
		if rec.BoolProp("pinned") {
			message = rec.Title() + " is pinned: g b on the page takes its tab off"
		}
		return Result{ActionID: actionID, Message: message, Done: rec}, true, nil

	case "page.cycle_template":
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "page", ID: strings.TrimSpace(strArg(args, "id"))})
		if err != nil {
			return Result{}, true, err
		}
		next := strings.TrimSpace(strArg(args, "template"))
		if next == "" {
			next = domain.NextTemplate(rec.Template())
		} else if !slices.Contains(domain.Templates(), next) {
			return Result{}, true, fmt.Errorf("there is no template %q. Possible: %s", next, strings.Join(domain.Templates(), ", "))
		}
		after, err := d.store.SetProperty(ctx, rec.Ref(), domain.TemplateProp, next)
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: rec.Title() + " has the template " + next, Done: after}, true, nil

	case "web.open":
		url := strings.TrimSpace(strArg(args, "url"))
		if url == "" && d.mux != nil {
			type webURLProvider interface{ WebURL() string }
			if wp, ok := d.mux.(webURLProvider); ok {
				url = strings.TrimSpace(wp.WebURL())
			}
		}
		if url != "" {
			openExternalAsync(url)
			return Result{ActionID: actionID, Message: "Opened Web UI -> " + url, Done: map[string]any{"url": url}, UIEffect: "web.open"}, true, nil
		}
		return Result{ActionID: actionID, Message: "Web UI not running (run `bright web open` or `bright web serve`)", UIEffect: "web.open"}, true, nil

	case "schedule.create":
		title := strArg(args, "title")
		if title == "" {
			return Result{}, true, errors.New("title is required")
		}
		every := intArg(args, "everySeconds")
		if every <= 0 {
			every = 300
		}
		harness := strArg(args, "harness")
		if harness == "" {
			harness = d.store.DefaultHarness(ctx)
		}
		rec, err := d.store.Create(ctx, "schedule", "", map[string]any{
			"title":        title,
			"enabled":      boolArg(args, "enabled", true),
			"everySeconds": every,
			"maxRuns":      intArg(args, "maxRuns"),
			"runCount":     0,
			"action":       strArg(args, "action"),
			"harness":      harness,
			"prompt":       strArg(args, "prompt"),
			"taskId":       strArg(args, "taskId"),
			"nextRunAt":    time.Now().UTC().Add(time.Duration(every) * time.Second).Format(time.RFC3339),
		})
		if err != nil {
			return Result{}, true, err
		}
		d.applyInheritedProjects(ctx, rec, parseStringListArg(args["projectId"]), domain.Ref{Kind: "task", ID: strArg(args, "taskId")})
		return Result{ActionID: actionID, Message: fmt.Sprintf("Created schedule %s (every %ds)", rec.Title(), every), Done: rec}, true, nil

	case "schedule.toggle":
		ref := domain.Ref{Kind: "schedule", ID: strArg(args, "id")}
		rec, err := d.store.Get(ctx, ref)
		if err != nil {
			return Result{}, true, err
		}
		next := !rec.BoolProp("enabled")
		patch := map[string]any{"enabled": next}
		if next && rec.StringProp("nextRunAt") == "" {
			every := rec.IntProp("everySeconds")
			if every <= 0 {
				every = 300
			}
			patch["nextRunAt"] = time.Now().UTC().Add(time.Duration(every) * time.Second).Format(time.RFC3339)
		}
		updated, err := d.store.Patch(ctx, ref, patch)
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Schedule %s enabled=%v", rec.Title(), next), Done: updated}, true, nil

	case "schedule.run_now":
		ref := domain.Ref{Kind: "schedule", ID: strArg(args, "id")}
		rec, err := d.store.Get(ctx, ref)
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

	case "pomodoro.start":
		res, err := d.updatePomodoro(ctx, strArg(args, "id"), "focus")
		return res, true, err
	case "pomodoro.pause":
		res, err := d.updatePomodoro(ctx, strArg(args, "id"), "paused")
		return res, true, err
	case "pomodoro.stop":
		res, err := d.updatePomodoro(ctx, strArg(args, "id"), "stopped")
		return res, true, err
	case "pomodoro.reset":
		res, err := d.updatePomodoro(ctx, strArg(args, "id"), "reset")
		return res, true, err
	case "pomodoro.toggle":
		rec, err := d.resolvePomodoro(ctx, strArg(args, "id"))
		if err != nil {
			return Result{}, true, err
		}
		st := rec.StringProp("state")
		if st == "focus" || st == "break" {
			res, err := d.updatePomodoro(ctx, rec.ID, "paused")
			return res, true, err
		}
		res, err := d.updatePomodoro(ctx, rec.ID, "focus")
		return res, true, err

	case "pomodoro.pick":
		id := strArg(args, "id")
		if id == "" {
			id = "pomo-default"
		}
		state := strArg(args, "state")
		if state == "" {
			return Result{ActionID: actionID, Message: "Open Pomodoro picker", UIEffect: actionID, Meta: args}, true, nil
		}
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "pomodoro", ID: id})
		if err != nil {
			return Result{}, true, err
		}
		patch := map[string]any{"state": state}
		switch state {
		case "focus":
			mins := rec.IntProp("focusMinutes")
			if mins <= 0 {
				mins = 25
			}
			if rec.IntProp("remainingSec") <= 0 || rec.StringProp("state") == "stopped" || rec.StringProp("state") == "break" {
				patch["remainingSec"] = mins * 60
			}
		case "break":
			mins := rec.IntProp("breakMinutes")
			if mins <= 0 {
				mins = 5
			}
			patch["remainingSec"] = mins * 60
		case "stopped":
			mins := rec.IntProp("focusMinutes")
			if mins <= 0 {
				mins = 25
			}
			patch["remainingSec"] = mins * 60
		}
		updated, err := d.store.Patch(ctx, rec.Ref(), patch)
		if err != nil {
			return Result{}, true, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Pomodoro %s -> %s", updated.Title(), state), Done: updated}, true, nil
	}
	return Result{}, false, nil
}

func (d *Dispatcher) resolvePomodoro(ctx context.Context, id string) (domain.Record, error) {
	if id != "" {
		if rec, err := d.store.Get(ctx, domain.Ref{Kind: "pomodoro", ID: id}); err == nil {
			return rec, nil
		}
	}
	if rec, err := d.store.Get(ctx, domain.Ref{Kind: "pomodoro", ID: "pomo-default"}); err == nil {
		return rec, nil
	}
	list, err := d.store.List(ctx, domain.Query{Kind: "pomodoro", Limit: 1})
	if err == nil && len(list) > 0 {
		return list[0], nil
	}
	return domain.Record{}, errors.New("no pomodoro timer configured")
}

func (d *Dispatcher) updatePomodoro(ctx context.Context, id, target string) (Result, error) {
	rec, err := d.resolvePomodoro(ctx, id)
	if err != nil {
		return Result{}, err
	}
	ref := rec.Ref()
	mins := rec.IntProp("focusMinutes")
	if mins <= 0 {
		mins = 25
	}
	patch := map[string]any{}
	switch target {
	case "focus":
		patch["state"] = "focus"
		if rec.IntProp("remainingSec") <= 0 || rec.StringProp("state") == "stopped" {
			patch["remainingSec"] = mins * 60
		}
	case "paused":
		patch["state"] = "paused"
	case "stopped":
		patch["state"] = "stopped"
		patch["remainingSec"] = mins * 60
	case "reset":
		patch["state"] = "stopped"
		patch["remainingSec"] = mins * 60
	}
	updated, err := d.store.Patch(ctx, ref, patch)
	if err != nil {
		return Result{}, err
	}
	return Result{ActionID: "pomodoro." + target, Message: fmt.Sprintf("Pomodoro %s -> %s", updated.Title(), updated.StringProp("state")), Done: updated}, nil
}

func parseBlocksArg(raw any) any {
	if s, ok := raw.(string); ok {
		s = strings.TrimSpace(s)
		if s == "" {
			return []any{}
		}
		var parsed any
		if err := json.Unmarshal([]byte(s), &parsed); err == nil {
			return parsed
		}
	}
	return raw
}
