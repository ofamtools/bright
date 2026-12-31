package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// BulkError records a per-record error during a bulk operation without aborting sibling records.
type BulkError struct {
	Ref   string `json:"ref"`
	Error string `json:"error"`
}

// BulkSummary is the immutable structured report returned by bulk.* actions.
type BulkSummary struct {
	Operation string      `json:"operation"`
	Count     int         `json:"count"`
	Updated   []string    `json:"updated"`
	Errors    []BulkError `json:"errors"`
	Cleared   bool        `json:"cleared"`
}

func (d *Dispatcher) hasUIHook() bool {
	d.mu.RLock()
	has := d.uiHook != nil
	d.mu.RUnlock()
	return has
}

func (d *Dispatcher) listMarkedRecords(ctx context.Context, kind string) ([]domain.Record, error) {
	return d.store.List(ctx, domain.Query{Kind: strings.TrimSpace(kind), Filters: map[string]string{"marked": "true"}})
}

func (d *Dispatcher) dispatchMarkAndBulkAction(ctx context.Context, actionID string, args map[string]any) (Result, bool, error) {
	var (
		res Result
		err error
	)
	switch actionID {
	case "record.clear_marks":
		res, err = d.dispatchRecordClearMarks(ctx, actionID, args)
	case "bulk.apply":
		res, err = d.dispatchBulkApply(ctx, actionID, args)
	case "bulk.tag", "bulk.archive":
		res, err = d.dispatchBulkShorthand(ctx, actionID, args)
	case "pane.spawn_shell", "pane.spawn_editor":
		res, err = d.dispatchCompanionPaneSpawn(ctx, actionID, args)
	default:
		return Result{}, false, nil
	}
	return res, true, err
}

func (d *Dispatcher) dispatchRecordClearMarks(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	kind := strArg(args, "kind")
	marked, err := d.listMarkedRecords(ctx, kind)
	if err != nil {
		return Result{}, err
	}
	clearedRefs := make([]string, 0, len(marked))
	for _, rec := range marked {
		if _, err := d.setPropertyWithRules(ctx, rec.Ref(), "marked", false); err != nil {
			return Result{}, err
		}
		clearedRefs = append(clearedRefs, rec.Ref().String())
	}
	msg := "No marked records to clear"
	if len(clearedRefs) > 0 {
		if kind != "" {
			msg = fmt.Sprintf("Cleared %d %s mark(s)", len(clearedRefs), kind)
		} else {
			msg = fmt.Sprintf("Cleared %d mark(s)", len(clearedRefs))
		}
	}
	return Result{ActionID: actionID, Message: msg, Done: map[string]any{"count": len(clearedRefs), "refs": clearedRefs}}, nil
}

func (d *Dispatcher) dispatchBulkShorthand(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	op := "archive"
	if actionID == "bulk.tag" {
		switch mode := cmp.Or(strings.ToLower(strings.TrimSpace(strArg(args, "mode"))), "add"); mode {
		case "add":
			op = "add_tag"
		case "remove":
			op = "remove_tag"
		default:
			return Result{}, fmt.Errorf("invalid bulk.tag mode %q (expected add or remove)", mode)
		}
	}
	callArgs := map[string]any{"operation": op, "clearMarks": boolArg(args, "clearMarks", true)}
	for _, k := range []string{"tags", "tag", "refs"} {
		if raw, ok := args[k]; ok {
			callArgs[k] = raw
		}
	}
	copyNonEmptyArgs(callArgs, args, "kind")
	res, err := d.dispatchBulkApply(ctx, "bulk.apply", callArgs)
	if err != nil {
		return Result{}, err
	}
	res.ActionID = actionID
	return res, nil
}

func (d *Dispatcher) resolveBulkTargets(ctx context.Context, args map[string]any) ([]domain.Record, []BulkError, error) {
	if rawRefs, has := args["refs"]; has && rawRefs != nil && domain.FormatValue(rawRefs) != "" {
		parsed := parseRefListArg(rawRefs)
		seen := map[domain.Ref]bool{}
		targets := make([]domain.Record, 0, len(parsed))
		var errs []BulkError
		for _, ref := range parsed {
			if ref.IsZero() || seen[ref] {
				continue
			}
			seen[ref] = true
			rec, err := d.store.Get(ctx, ref)
			if err != nil {
				errs = append(errs, BulkError{Ref: ref.String(), Error: err.Error()})
				continue
			}
			targets = append(targets, rec)
		}
		return targets, errs, nil
	}
	recs, err := d.listMarkedRecords(ctx, strArg(args, "kind"))
	return recs, nil, err
}

func parseBulkTags(args map[string]any) []string {
	var raw []string
	for _, k := range []string{"tags", "tag"} {
		if v, ok := args[k]; ok && v != nil {
			raw = append(raw, parseTagListArg(v)...)
		}
	}
	return normalizeUniqueStrings(raw, domain.NormalizeTagName, true)
}

func (d *Dispatcher) dispatchBulkApply(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	op := strings.ToLower(strings.TrimSpace(strArg(args, "operation")))
	if op == "" {
		if d.hasUIHook() {
			return Result{ActionID: actionID, Message: "Open bulk actions picker", UIEffect: "bulk.apply", Meta: args}, nil
		}
		return Result{}, errors.New("operation is required (add_tag, remove_tag, set_prop, assign_task, archive, star, pin, unmark)")
	}
	validOps := []string{"add_tag", "remove_tag", "set_prop", "assign_task", "archive", "star", "pin", "unmark"}
	if !slices.Contains(validOps, op) {
		return Result{}, fmt.Errorf("unsupported bulk operation %q (expected one of: %s)", op, strings.Join(validOps, ", "))
	}

	var (
		tags    []string
		propKey string
		propVal any
		taskID  string
	)
	switch op {
	case "add_tag", "remove_tag":
		if tags = parseBulkTags(args); len(tags) == 0 {
			return Result{}, fmt.Errorf("tag or tags is required for bulk operation %q", op)
		}
	case "set_prop":
		if propKey = strings.TrimSpace(strArg(args, "key")); propKey == "" {
			return Result{}, errors.New("key is required for bulk operation \"set_prop\"")
		}
		if propVal = args["value"]; propVal == nil {
			propVal = ""
		}
	case "assign_task":
		if taskID = strings.TrimSpace(strArg(args, "taskId")); taskID == "" {
			return Result{}, errors.New("taskId is required for bulk operation \"assign_task\"")
		}
	}

	clearMarks := boolArg(args, "clearMarks", true)
	targets, targetErrs, err := d.resolveBulkTargets(ctx, args)
	if err != nil {
		return Result{}, err
	}
	summary := BulkSummary{Operation: op, Updated: make([]string, 0, len(targets)), Errors: append([]BulkError{}, targetErrs...), Cleared: clearMarks}
	if len(targets) == 0 && len(summary.Errors) == 0 {
		return Result{ActionID: actionID, Message: "No marked records to process", Done: summary}, nil
	}

	if op == "archive" {
		updated, failed, err := d.bulkArchive(ctx, targets, clearMarks)
		if err != nil {
			return Result{}, err
		}
		summary.Updated, summary.Errors = append(summary.Updated, updated...), append(summary.Errors, failed...)
		targets = nil
	}
	for _, rec := range targets {
		ref := rec.Ref()
		var opErr error
		switch op {
		case "add_tag", "remove_tag":
			act := "tag.add"
			if op == "remove_tag" {
				act = "tag.remove"
			}
			for _, tg := range tags {
				if _, err := d.Execute(ctx, act, map[string]any{"kind": ref.Kind, "id": ref.ID, "tag": tg}); err != nil {
					opErr = err
					break
				}
			}
		case "set_prop":
			_, opErr = d.Execute(ctx, "record.set", map[string]any{"kind": ref.Kind, "id": ref.ID, "key": propKey, "value": propVal})
		case "assign_task":
			_, opErr = d.Execute(ctx, "task.assign", map[string]any{"kind": ref.Kind, "id": ref.ID, "add": taskID})
		case "star":
			_, opErr = d.setPropertyWithRules(ctx, ref, "starred", true)
		case "pin":
			_, opErr = d.setPropertyWithRules(ctx, ref, "pinned", true)
		case "unmark":
			_, opErr = d.setPropertyWithRules(ctx, ref, "marked", false)
		}
		if opErr != nil {
			summary.Errors = append(summary.Errors, BulkError{Ref: ref.String(), Error: opErr.Error()})
			continue
		}
		if clearMarks && op != "unmark" && rec.BoolProp("marked") {
			_, _ = d.store.SetProperty(ctx, ref, "marked", false)
		}
		summary.Updated = append(summary.Updated, ref.String())
	}
	summary.Count = len(summary.Updated)
	msg := fmt.Sprintf("Bulk %s: %d record(s) updated", op, summary.Count)
	if len(summary.Errors) > 0 {
		msg = fmt.Sprintf("Bulk %s: %d updated, %d error(s)", op, summary.Count, len(summary.Errors))
	}
	return Result{ActionID: actionID, Message: msg, Done: summary}, nil
}

func (d *Dispatcher) dispatchCompanionPaneSpawn(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	parentID, cwd := strings.TrimSpace(strArg(args, "parentId")), strings.TrimSpace(strArg(args, "cwd"))
	taskID, laneID, projectID := strings.TrimSpace(strArg(args, "taskId")), strings.TrimSpace(strArg(args, "laneId")), strings.TrimSpace(strArg(args, "projectId"))
	title, cmdText, pathArg, editorArg := strings.TrimSpace(strArg(args, "title")), strings.TrimSpace(strArg(args, "command")), strings.TrimSpace(strArg(args, "path")), strings.TrimSpace(strArg(args, "editor"))
	if d.hasUIHook() && parentID == "" && cwd == "" && taskID == "" && laneID == "" && projectID == "" && title == "" && cmdText == "" && pathArg == "" && editorArg == "" {
		spec, _ := d.catalog.Get(actionID)
		return Result{ActionID: actionID, Message: spec.Title, UIEffect: actionID, Meta: args}, nil
	}

	var parentTitle string
	if parentID != "" {
		if p, err := d.store.Get(ctx, domain.Ref{Kind: "pane", ID: parentID}); err == nil {
			parentTitle = p.Title()
			cwd = cmp.Or(cwd, strings.TrimSpace(p.StringProp("cwd")))
			taskID = cmp.Or(taskID, strings.TrimSpace(p.StringProp("taskId")))
			laneID = cmp.Or(laneID, strings.TrimSpace(p.StringProp("laneId")))
			projectID = cmp.Or(projectID, strings.TrimSpace(p.StringProp("projectId")))
		}
	}

	sideRole, prompt := "shell", cmdText
	if actionID == "pane.spawn_editor" {
		sideRole = "editor"
		editorBin := cmp.Or(editorArg, strings.TrimSpace(os.Getenv("VISUAL")), strings.TrimSpace(os.Getenv("EDITOR")), "vi")
		target := cmp.Or(pathArg, cwd, ".")
		prompt = editorBin + " " + ShellQuote(target)
		if title == "" {
			if base := filepath.Base(target); base != "" && base != "." && base != "/" {
				title = "Edit " + base
			} else if parentTitle != "" {
				title = parentTitle + " · editor"
			} else {
				title = "Editor"
			}
		}
	} else if title == "" {
		if parentTitle != "" {
			title = parentTitle + " · shell"
		} else {
			title = "Shell"
		}
	}

	spawnArgs := map[string]any{"harness": "shell", "title": title, "_skipLaneWarn": true}
	for _, kv := range [][2]string{{"prompt", prompt}, {"cwd", cwd}, {"taskId", taskID}, {"laneId", laneID}, {"projectId", projectID}, {"parentId", parentID}} {
		if kv[1] != "" {
			spawnArgs[kv[0]] = kv[1]
		}
	}
	res, err := d.Execute(ctx, "pane.spawn", spawnArgs)
	if err != nil {
		return Result{}, err
	}
	if rec, ok := res.Data.(domain.Record); ok {
		if patched, perr := d.store.Patch(ctx, rec.Ref(), map[string]any{"sideRole": sideRole}); perr == nil {
			res.Done = patched
		}
		if parentID != "" {
			_, _ = d.store.Relate(ctx, rec.Ref(), "child_of", domain.Ref{Kind: "pane", ID: parentID}, nil)
		}
	}
	res.ActionID = actionID
	res.UIEffect = actionID
	return res, nil
}

// ShellQuote makes a text one word for sh.
func ShellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
