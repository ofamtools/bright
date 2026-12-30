// Package tailormeta implements tailored tag.*, message.*, setting.*, binding.*, scope.*, rule.*, and verb.* actions.
package tailormeta

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/dispatch/tailorkit"
	"ofam.dev/mabuchii/internal/domain"
)

// ActionIDs returns every catalog action ID handled by tailormeta.
func ActionIDs() []string {
	return []string{
		"tag.prune_unused", "tag.merge",
		"message.schedule", "message.allow_sender", "message.redirect", "message.broadcast",
		"setting.reset_default", "binding.reset_default",
		"scope.save_current", "rule.recent_changes", "verb.record_next",
	}
}

// Run executes one tailored meta/tag/message action.
func Run(ctx context.Context, env tailorkit.Env, actionID string, args map[string]any) (tailorkit.Outcome, error) {
	if env.Store == nil {
		return tailorkit.Outcome{}, fmt.Errorf("%s: store is nil", actionID)
	}
	switch actionID {
	case "tag.prune_unused":
		return runTagPruneUnused(ctx, env, args)
	case "tag.merge":
		return runTagMerge(ctx, env, args)
	case "message.schedule":
		return runMessageSchedule(ctx, env, args)
	case "message.allow_sender":
		return runMessageAllowSender(ctx, env, args)
	case "message.redirect":
		return runMessageRedirect(ctx, env, args)
	case "message.broadcast":
		return runMessageBroadcast(ctx, env, args)
	case "setting.reset_default":
		return runSettingResetDefault(ctx, env, args)
	case "binding.reset_default":
		return runBindingResetDefault(ctx, env, args)
	case "scope.save_current":
		return runScopeSaveCurrent(ctx, env, args)
	case "rule.recent_changes":
		return runRuleRecentChanges(ctx, env, args)
	case "verb.record_next":
		return runVerbRecordNext(ctx, env, args)
	default:
		return tailorkit.Outcome{}, fmt.Errorf("unknown meta tailor action %q", actionID)
	}
}

func runTagPruneUnused(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	dryRun := tailorkit.BoolArg(args, "dryRun", false)
	tags, err := env.Store.List(ctx, domain.Query{Kind: "tag", Limit: 1000})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	var refs []domain.Ref
	var names []string
	for _, tg := range tags {
		if tg.BoolProp("archived") {
			continue
		}
		name := cmp.Or(strings.TrimSpace(tg.StringProp("name")), tg.ID)
		used := false
		if recs, lerr := env.Store.List(ctx, domain.Query{Tag: name, Limit: 5}); lerr == nil {
			for _, r := range recs {
				if r.Kind != "tag" && !r.BoolProp("archived") {
					used = true
					break
				}
			}
		}
		if !used {
			if rels, rerr := env.Store.Related(ctx, tg.Ref(), "tagged"); rerr == nil && len(rels) > 0 {
				used = true
			}
		}
		if !used {
			refs = append(refs, tg.Ref())
			names = append(names, name)
		}
	}
	if len(refs) > 0 && !dryRun {
		if _, err := env.Store.ArchiveBatch(ctx, refs); err != nil {
			return tailorkit.Outcome{}, err
		}
	}
	verb := "Pruned"
	if dryRun {
		verb = "Would prune"
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("%s %d unused tag(s)", verb, len(names)),
		Done:    map[string]any{"prunedCount": len(names), "tags": names, "dryRun": dryRun},
	}, nil
}

func resolveTagByNameOrID(ctx context.Context, env tailorkit.Env, query string) (domain.Record, string) {
	norm := domain.NormalizeTagName(query)
	if rec, err := env.Store.Get(ctx, domain.Ref{Kind: "tag", ID: query}); err == nil {
		return rec, cmp.Or(rec.StringProp("name"), norm)
	}
	if tags, err := env.Store.List(ctx, domain.Query{Kind: "tag", Limit: 1000}); err == nil {
		for _, tg := range tags {
			if strings.EqualFold(tg.StringProp("name"), norm) || strings.EqualFold(tg.ID, norm) {
				return tg, cmp.Or(tg.StringProp("name"), norm)
			}
		}
	}
	return domain.Record{}, norm
}

func runTagMerge(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	srcArg, err := tailorkit.ReqArg("tag.merge", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	dstArg, err := tailorkit.ReqArg("tag.merge", args, "targetId")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	srcRec, srcName := resolveTagByNameOrID(ctx, env, srcArg)
	if srcName == "" {
		return tailorkit.Outcome{}, fmt.Errorf("source tag %q not found", srcArg)
	}
	dstRec, dstName := resolveTagByNameOrID(ctx, env, dstArg)
	if dstName == "" {
		return tailorkit.Outcome{}, errors.New("targetId is required")
	}
	if strings.EqualFold(srcName, dstName) {
		return tailorkit.Outcome{}, errors.New("cannot merge a tag into itself")
	}
	if dstRec.ID == "" {
		if cRes, cerr := env.Execute(ctx, "tag.create", map[string]any{"name": dstName}); cerr == nil {
			if r, ok := cRes.Done.(domain.Record); ok {
				dstRec = r
			}
		}
	}
	recs, err := env.Store.List(ctx, domain.Query{Tag: srcName, Limit: 5000})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	updated := 0
	for _, rec := range recs {
		if rec.Kind == "tag" {
			continue
		}
		if _, err := env.Execute(ctx, "tag.add", map[string]any{"kind": rec.Kind, "id": rec.ID, "tag": dstName}); err == nil {
			_, _ = env.Execute(ctx, "tag.remove", map[string]any{"kind": rec.Kind, "id": rec.ID, "tag": srcName})
			updated++
		}
	}
	if srcRec.ID != "" {
		if dstRec.ID != "" {
			_, _ = env.Store.Relate(ctx, srcRec.Ref(), "merged_into", dstRec.Ref(), nil)
		}
		_, _ = env.Store.Archive(ctx, srcRec.Ref())
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Merged #%s -> #%s across %d record(s)", srcName, dstName, updated),
		Done:    map[string]any{"source": srcName, "target": dstName, "updatedCount": updated},
	}, nil
}

func runMessageSchedule(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("message.schedule", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	rawAt, err := tailorkit.ReqArg("message.schedule", args, "sendAt")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	rec, err := env.Store.Get(ctx, domain.Ref{Kind: "message", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	if rec.StringProp("state") == domain.MessageSent {
		return tailorkit.Outcome{}, errors.New("message was already sent")
	}
	targetTime, err := tailorkit.ParseSnoozeUntil(rawAt, time.Now(), "15m")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	_ = env.Store.TakeBackOkay(ctx, rec.ID)
	iso := targetTime.UTC().Format(time.RFC3339)
	updated, err := env.Store.Patch(ctx, rec.Ref(), map[string]any{
		"sendAt":     iso,
		"state":      "scheduled",
		"approvedAt": "",
		"note":       "Scheduled for " + targetTime.Local().Format("2006-01-02 15:04"),
	})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Scheduled message %s for %s", rec.Title(), targetTime.Local().Format("2006-01-02 15:04")),
		Done:    updated,
	}, nil
}

func runMessageAllowSender(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	sender := tailorkit.StrArg(args, "sender")
	if id := tailorkit.StrArg(args, "id"); id != "" && sender == "" {
		rec, err := env.Store.Get(ctx, domain.Ref{Kind: "message", ID: id})
		if err != nil {
			return tailorkit.Outcome{}, err
		}
		sender = cmp.Or(strings.TrimSpace(rec.StringProp("fromPaneId")), strings.TrimSpace(rec.StringProp("from")))
	}
	if sender == "" {
		return tailorkit.Outcome{}, errors.New("message.allow_sender: provide id or sender")
	}
	const settingID = "message.allowed_senders"
	var current []string
	if existing, err := env.Store.Get(ctx, domain.Ref{Kind: "setting", ID: settingID}); err == nil {
		current = tailorkit.ListArg(existing.StringProp("value"))
	}
	revoke := tailorkit.BoolArg(args, "revoke", false)
	if revoke {
		current = slices.DeleteFunc(current, func(s string) bool { return strings.EqualFold(s, sender) })
	} else if !slices.ContainsFunc(current, func(s string) bool { return strings.EqualFold(s, sender) }) {
		current = append(current, sender)
	}
	val := strings.Join(current, ",")
	rec, err := env.Store.Upsert(ctx, "setting", settingID, map[string]any{
		"title":       "Auto-Approved Message Senders",
		"value":       val,
		"category":    "agents",
		"description": "Comma-separated sender pane IDs, names, or harnesses allowed to send messages without manual approval.",
	})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	verb := "Allowed"
	if revoke {
		verb = "Revoked"
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("%s sender %q (%d total allowed)", verb, sender, len(current)),
		Done:    map[string]any{"sender": sender, "allowed": current, "setting": rec},
	}, nil
}

func runMessageRedirect(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("message.redirect", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	paneID, err := tailorkit.ReqArg("message.redirect", args, "paneId")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	rec, err := env.Store.Get(ctx, domain.Ref{Kind: "message", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	if rec.StringProp("state") == domain.MessageSent {
		return tailorkit.Outcome{}, errors.New("message was already sent")
	}
	pane, err := env.Store.Get(ctx, domain.Ref{Kind: "pane", ID: paneID})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	_ = env.Store.TakeBackOkay(ctx, rec.ID)
	prevPane := rec.StringProp("paneId")
	updated, err := env.Store.Patch(ctx, rec.Ref(), map[string]any{
		"paneId":     paneID,
		"state":      domain.MessageWaiting,
		"approvedAt": "",
		"note":       fmt.Sprintf("Redirected to %s", cmp.Or(pane.Title(), paneID)),
	})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Redirected %s -> %s", rec.Title(), cmp.Or(pane.Title(), paneID)),
		Done:    map[string]any{"message": updated, "previousPaneId": prevPane, "paneId": paneID},
	}, nil
}

func runMessageBroadcast(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	text, err := tailorkit.ReqArg("message.broadcast", args, "text")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	submit := tailorkit.BoolArg(args, "submit", true)
	targets := tailorkit.ListArg(args["paneIds"])
	if len(targets) == 0 && tailorkit.BoolArg(args, "all", false) {
		if env.Mux != nil {
			for _, p := range env.Mux.List() {
				if p.Alive {
					targets = append(targets, p.ID)
				}
			}
		} else if panes, perr := env.Store.List(ctx, domain.Query{Kind: "pane", Limit: 200}); perr == nil {
			for _, p := range panes {
				if !tailorkit.IsPaneEnded(p, nil) {
					targets = append(targets, p.ID)
				}
			}
		}
	}
	if len(targets) == 0 {
		return tailorkit.Outcome{}, errors.New("message.broadcast: specify paneIds or set all=true")
	}
	results := make([]map[string]any, 0, len(targets))
	sent := 0
	for _, pid := range targets {
		res, serr := env.Execute(ctx, "message.send", map[string]any{"paneId": pid, "text": text, "submit": submit})
		entry := map[string]any{"paneId": pid}
		if serr != nil {
			entry["error"] = serr.Error()
		} else {
			sent++
			entry["message"] = res.Message
		}
		results = append(results, entry)
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Broadcast message to %d/%d pane(s)", sent, len(targets)),
		Done:    map[string]any{"sent": sent, "total": len(targets), "results": results},
	}, nil
}

func runSettingResetDefault(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("setting.reset_default", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	return env.Execute(ctx, "setting.reset", map[string]any{"id": id})
}

func runBindingResetDefault(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("binding.reset_default", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	return env.Execute(ctx, "binding.reset", map[string]any{"id": id})
}

func runScopeSaveCurrent(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	title, err := tailorkit.ReqArg("scope.save_current", args, "title")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	var projIDs, paneIDs, taskIDs []string
	if activeProj, perr := env.Store.Get(ctx, domain.Ref{Kind: "setting", ID: "project.active"}); perr == nil {
		if pid := strings.TrimSpace(activeProj.StringProp("value")); pid != "" {
			projIDs = append(projIDs, pid)
		}
	}
	if env.Mux != nil {
		for _, p := range env.Mux.List() {
			if p.Alive {
				paneIDs = append(paneIDs, p.ID)
				if p.TaskID != "" && !slices.Contains(taskIDs, p.TaskID) {
					taskIDs = append(taskIDs, p.TaskID)
				}
				if p.ProjectID != "" && !slices.Contains(projIDs, p.ProjectID) {
					projIDs = append(projIDs, p.ProjectID)
				}
			}
		}
	}
	createArgs := map[string]any{
		"title":       title,
		"projectIds":  projIDs,
		"paneIds":     paneIDs,
		"taskIds":     taskIDs,
		"defaultPage": tailorkit.StrArg(args, "defaultPage"),
		"filterQuery": tailorkit.StrArg(args, "filterQuery"),
		"activate":    tailorkit.BoolArg(args, "activate", true),
	}
	if id := tailorkit.StrArg(args, "id"); id != "" {
		if existing, gerr := env.Store.Get(ctx, domain.Ref{Kind: "scope", ID: id}); gerr == nil {
			updated, perr := env.Store.Patch(ctx, existing.Ref(), map[string]any{
				"title": title, "projectIds": projIDs, "paneIds": paneIDs, "taskIds": taskIDs,
				"defaultPage": createArgs["defaultPage"], "filterQuery": createArgs["filterQuery"],
			})
			if perr != nil {
				return tailorkit.Outcome{}, perr
			}
			if tailorkit.BoolArg(args, "activate", true) {
				_, _ = env.Execute(ctx, "scope.use", map[string]any{"id": updated.ID})
			}
			return tailorkit.Outcome{Message: fmt.Sprintf("Updated scope %s (%d projects, %d panes)", updated.Title(), len(projIDs), len(paneIDs)), Done: updated}, nil
		}
		createArgs["id"] = id
	}
	return env.Execute(ctx, "scope.create", createArgs)
}

func runRuleRecentChanges(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	limit := max(1, tailorkit.IntArg(args, "limit", 25))
	id := tailorkit.StrArg(args, "id")
	cells := [][]string{{"TIME", "RULE", "TRIGGER_COUNT", "LAST_ERROR", "SUMMARY"}}
	var rows []map[string]any
	if id != "" {
		rec, err := env.Store.Get(ctx, domain.Ref{Kind: "rule", ID: id})
		if err != nil {
			return tailorkit.Outcome{}, err
		}
		hist, err := env.Store.RecordHistory(ctx, rec.Ref(), limit)
		if err != nil {
			return tailorkit.Outcome{}, err
		}
		for _, cs := range hist {
			ts := cs.Timestamp.UTC().Format(time.RFC3339)
			rows = append(rows, map[string]any{"at": ts, "ruleId": rec.ID, "seq": cs.Seq, "summary": cs.Summary})
			cells = append(cells, []string{ts, rec.Title(), fmt.Sprint(rec.IntProp("triggerCount")), cmp.Or(rec.StringProp("lastError"), "-"), cs.Summary})
		}
		return tailorkit.Outcome{
			Message: fmt.Sprintf("%d recent change(s) for rule %s", len(rows), rec.Title()),
			Data:    tailorkit.Listing{Fields: map[string]any{"ruleId": id, "count": len(rows), "changes": rows}, Cells: cells},
		}, nil
	}
	evs, err := env.Store.Events(ctx, limit*4)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	for _, ev := range evs {
		if ev.Ref.Kind != "rule" {
			continue
		}
		ts := ev.Timestamp.UTC().Format(time.RFC3339)
		rows = append(rows, map[string]any{"at": ts, "ruleId": ev.Ref.ID, "kind": ev.Kind, "seq": ev.Seq})
		cells = append(cells, []string{ts, ev.Ref.ID, "-", "-", ev.Kind})
		if len(rows) >= limit {
			break
		}
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("%d recent rule event(s)", len(rows)),
		Data:    tailorkit.Listing{Fields: map[string]any{"count": len(rows), "changes": rows}, Cells: cells},
	}, nil
}

func runVerbRecordNext(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	title := cmp.Or(tailorkit.StrArg(args, "title"), "Recorded verb")
	actionID := tailorkit.StrArg(args, "actionId")
	markRes, markErr := env.Execute(ctx, "history.mark", map[string]any{"label": title})
	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = env.Store.Upsert(ctx, "setting", "verb.recording_mark", map[string]any{
		"title":       "Active Verb Recording Marker",
		"value":       fmt.Sprintf("%s|%s|%s", now, actionID, title),
		"category":    "general",
		"description": "Timestamp and target metadata for the next composed verb recorded from action history.",
	})
	var warnings []string
	if markErr != nil {
		warnings = append(warnings, markErr.Error())
	}
	return tailorkit.Outcome{
		Message:  fmt.Sprintf("Started recording actions for verb %q (run history.save_verb when finished)", title),
		Done:     map[string]any{"title": title, "actionId": actionID, "startedAt": now, "mark": markRes.Done},
		Warnings: warnings,
	}, nil
}
