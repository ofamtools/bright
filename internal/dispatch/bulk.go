package dispatch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"bright/internal/domain"
)

// BulkError records a per-record error during a bulk operation without aborting
// sibling records.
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
	recs, err := d.store.List(ctx, domain.Query{
		Kind:    strings.TrimSpace(kind),
		Filters: map[string]string{"marked": "true"},
	})
	if err != nil {
		return nil, err
	}
	return recs, nil
}

func (d *Dispatcher) dispatchMarkAndBulkAction(ctx context.Context, actionID string, args map[string]any) (Result, bool, error) {
	switch actionID {
	case "record.toggle_mark":
		res, err := d.dispatchRecordToggleMark(ctx, actionID, args)
		return res, true, err
	case "record.clear_marks":
		res, err := d.dispatchRecordClearMarks(ctx, actionID, args)
		return res, true, err
	case "bulk.apply":
		res, err := d.dispatchBulkApply(ctx, actionID, args)
		return res, true, err
	case "bulk.tag":
		res, err := d.dispatchBulkTag(ctx, actionID, args)
		return res, true, err
	case "bulk.archive":
		res, err := d.dispatchBulkArchive(ctx, actionID, args)
		return res, true, err
	case "pane.spawn_shell", "pane.spawn_editor":
		res, err := d.dispatchCompanionPaneSpawn(ctx, actionID, args)
		return res, true, err
	default:
		return Result{}, false, nil
	}
}

func (d *Dispatcher) dispatchRecordToggleMark(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	ref := domain.Ref{Kind: strArg(args, "kind"), ID: strArg(args, "id")}
	if ref.IsZero() {
		return Result{}, errors.New("kind and id are required")
	}
	rec, err := d.store.Get(ctx, ref)
	if err != nil {
		return Result{}, err
	}
	next := !rec.BoolProp("marked")
	if raw, has := args["marked"]; has && raw != nil && raw != "" {
		next = boolArg(args, "marked", next)
	}
	updated, err := d.setPropertyWithRules(ctx, rec.Ref(), "marked", next)
	if err != nil {
		return Result{}, err
	}
	return Result{
		ActionID: actionID,
		Message:  fmt.Sprintf("%s marked=%v", rec.Ref(), next),
		Done:     updated,
	}, nil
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
	return Result{
		ActionID: actionID,
		Message:  msg,
		Done: map[string]any{
			"count": len(clearedRefs),
			"refs":  clearedRefs,
		},
	}, nil
}

func (d *Dispatcher) dispatchBulkTag(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	mode := strings.ToLower(strings.TrimSpace(strArg(args, "mode")))
	if mode == "" {
		mode = "add"
	}
	op := "add_tag"
	switch mode {
	case "add":
		op = "add_tag"
	case "remove":
		op = "remove_tag"
	default:
		return Result{}, fmt.Errorf("invalid bulk.tag mode %q (expected add or remove)", mode)
	}
	callArgs := map[string]any{
		"operation":  op,
		"clearMarks": boolArg(args, "clearMarks", true),
	}
	if raw, ok := args["tags"]; ok {
		callArgs["tags"] = raw
	}
	if raw, ok := args["tag"]; ok {
		callArgs["tag"] = raw
	}
	if raw, ok := args["refs"]; ok {
		callArgs["refs"] = raw
	}
	if kind := strArg(args, "kind"); kind != "" {
		callArgs["kind"] = kind
	}
	res, err := d.dispatchBulkApply(ctx, "bulk.apply", callArgs)
	if err != nil {
		return Result{}, err
	}
	res.ActionID = actionID
	return res, nil
}

func (d *Dispatcher) dispatchBulkArchive(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	callArgs := map[string]any{
		"operation":  "archive",
		"clearMarks": boolArg(args, "clearMarks", true),
	}
	if raw, ok := args["refs"]; ok {
		callArgs["refs"] = raw
	}
	if kind := strArg(args, "kind"); kind != "" {
		callArgs["kind"] = kind
	}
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
	if err != nil {
		return nil, nil, err
	}
	return recs, nil, nil
}

func parseBulkTags(args map[string]any) []string {
	var raw []string
	if v, ok := args["tags"]; ok && v != nil {
		raw = append(raw, parseTagListArg(v)...)
	}
	if v, ok := args["tag"]; ok && v != nil {
		raw = append(raw, parseTagListArg(v)...)
	}
	seen := map[string]bool{}
	var out []string
	for _, t := range raw {
		norm := domain.NormalizeTagName(t)
		if norm == "" {
			continue
		}
		key := strings.ToLower(norm)
		if !seen[key] {
			seen[key] = true
			out = append(out, norm)
		}
	}
	return out
}

func (d *Dispatcher) dispatchBulkApply(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	op := strings.ToLower(strings.TrimSpace(strArg(args, "operation")))
	if op == "" {
		if d.hasUIHook() {
			return Result{
				ActionID: actionID,
				Message:  "Open bulk actions picker",
				UIEffect: "bulk.apply",
				Meta:     args,
			}, nil
		}
		return Result{}, errors.New("operation is required (add_tag, remove_tag, set_prop, assign_task, archive, star, pin, unmark)")
	}

	validOps := []string{"add_tag", "remove_tag", "set_prop", "assign_task", "archive", "star", "pin", "unmark"}
	if !slices.Contains(validOps, op) {
		return Result{}, fmt.Errorf("unsupported bulk operation %q (expected one of: %s)", op, strings.Join(validOps, ", "))
	}

	var tags []string
	var propKey string
	var propVal any
	var taskID string

	switch op {
	case "add_tag", "remove_tag":
		tags = parseBulkTags(args)
		if len(tags) == 0 {
			return Result{}, fmt.Errorf("tag or tags is required for bulk operation %q", op)
		}
	case "set_prop":
		propKey = strings.TrimSpace(strArg(args, "key"))
		if propKey == "" {
			return Result{}, errors.New("key is required for bulk operation \"set_prop\"")
		}
		propVal = args["value"]
		if propVal == nil {
			propVal = ""
		}
	case "assign_task":
		taskID = strings.TrimSpace(strArg(args, "taskId"))
		if taskID == "" {
			return Result{}, errors.New("taskId is required for bulk operation \"assign_task\"")
		}
	}

	clearMarks := boolArg(args, "clearMarks", true)
	targets, targetErrs, err := d.resolveBulkTargets(ctx, args)
	if err != nil {
		return Result{}, err
	}

	summary := BulkSummary{
		Operation: op,
		Updated:   make([]string, 0, len(targets)),
		Errors:    make([]BulkError, 0, len(targetErrs)),
		Cleared:   clearMarks,
	}
	summary.Errors = append(summary.Errors, targetErrs...)

	if len(targets) == 0 && len(summary.Errors) == 0 {
		return Result{
			ActionID: actionID,
			Message:  "No marked records to process",
			Done:     summary,
		}, nil
	}

	for _, rec := range targets {
		ref := rec.Ref()
		var opErr error
		switch op {
		case "add_tag":
			for _, tg := range tags {
				if _, err := d.Execute(ctx, "tag.add", map[string]any{"kind": ref.Kind, "id": ref.ID, "tag": tg}); err != nil {
					opErr = err
					break
				}
			}
		case "remove_tag":
			for _, tg := range tags {
				if _, err := d.Execute(ctx, "tag.remove", map[string]any{"kind": ref.Kind, "id": ref.ID, "tag": tg}); err != nil {
					opErr = err
					break
				}
			}
		case "set_prop":
			_, opErr = d.Execute(ctx, "record.set", map[string]any{
				"kind":  ref.Kind,
				"id":    ref.ID,
				"key":   propKey,
				"value": propVal,
			})
		case "assign_task":
			_, opErr = d.Execute(ctx, "task.assign", map[string]any{
				"kind": ref.Kind,
				"id":   ref.ID,
				"add":  taskID,
			})
		case "archive":
			_, opErr = d.Execute(ctx, "record.delete", map[string]any{
				"kind":      ref.Kind,
				"id":        ref.ID,
				"permanent": false,
			})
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
	return Result{
		ActionID: actionID,
		Message:  msg,
		Done:     summary,
	}, nil
}

func (d *Dispatcher) dispatchCompanionPaneSpawn(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	parentID := strings.TrimSpace(strArg(args, "parentId"))
	cwd := strings.TrimSpace(strArg(args, "cwd"))
	taskID := strings.TrimSpace(strArg(args, "taskId"))
	laneID := strings.TrimSpace(strArg(args, "laneId"))
	projectID := strings.TrimSpace(strArg(args, "projectId"))
	title := strings.TrimSpace(strArg(args, "title"))
	cmdText := strings.TrimSpace(strArg(args, "command"))
	pathArg := strings.TrimSpace(strArg(args, "path"))
	editorArg := strings.TrimSpace(strArg(args, "editor"))

	// In TUI mode when invoked without explicit target/context (e.g. Command Palette),
	// defer to the active TUI handler so it can resolve the focused pane & side dock.
	if d.hasUIHook() && parentID == "" && cwd == "" && taskID == "" && laneID == "" && projectID == "" && title == "" && cmdText == "" && pathArg == "" && editorArg == "" {
		spec, _ := d.catalog.Get(actionID)
		return Result{
			ActionID: actionID,
			Message:  spec.Title,
			UIEffect: actionID,
			Meta:     args,
		}, nil
	}

	var parentTitle string
	if parentID != "" {
		if parentRec, err := d.store.Get(ctx, domain.Ref{Kind: "pane", ID: parentID}); err == nil {
			parentTitle = parentRec.Title()
			if cwd == "" {
				cwd = strings.TrimSpace(parentRec.StringProp("cwd"))
			}
			if taskID == "" {
				taskID = strings.TrimSpace(parentRec.StringProp("taskId"))
			}
			if laneID == "" {
				laneID = strings.TrimSpace(parentRec.StringProp("laneId"))
			}
			if projectID == "" {
				projectID = strings.TrimSpace(parentRec.StringProp("projectId"))
			}
		}
	}

	sideRole := "shell"
	prompt := cmdText
	if actionID == "pane.spawn_editor" {
		sideRole = "editor"
		editorBin := editorArg
		if editorBin == "" {
			editorBin = strings.TrimSpace(os.Getenv("VISUAL"))
		}
		if editorBin == "" {
			editorBin = strings.TrimSpace(os.Getenv("EDITOR"))
		}
		if editorBin == "" {
			editorBin = "vi"
		}
		target := pathArg
		if target == "" {
			target = cwd
		}
		if target == "" {
			target = "."
		}
		prompt = editorBin + " " + ShellQuote(target)
		if title == "" {
			base := filepath.Base(target)
			if base == "" || base == "." || base == "/" {
				if parentTitle != "" {
					title = parentTitle + " · editor"
				} else {
					title = "Editor"
				}
			} else {
				title = "Edit " + base
			}
		}
	} else if title == "" {
		if parentTitle != "" {
			title = parentTitle + " · shell"
		} else {
			title = "Shell"
		}
	}

	spawnArgs := map[string]any{
		"harness":       "shell",
		"title":         title,
		"_skipLaneWarn": true,
	}
	if prompt != "" {
		spawnArgs["prompt"] = prompt
	}
	if cwd != "" {
		spawnArgs["cwd"] = cwd
	}
	if taskID != "" {
		spawnArgs["taskId"] = taskID
	}
	if laneID != "" {
		spawnArgs["laneId"] = laneID
	}
	if projectID != "" {
		spawnArgs["projectId"] = projectID
	}
	if parentID != "" {
		spawnArgs["parentId"] = parentID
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
func ShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
