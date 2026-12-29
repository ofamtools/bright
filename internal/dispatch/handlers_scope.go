package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// EdgeScopeIncludes is the canonical directed relation from a `scope` record to each bound entity.
const EdgeScopeIncludes = "includes"

func (d *Dispatcher) dispatchScopeAction(ctx context.Context, actionID string, args map[string]any) (Result, bool, error) {
	var (
		res Result
		err error
	)
	switch actionID {
	case "scope.list":
		res, err = d.dispatchScopeList(ctx, actionID, args)
	case "scope.create":
		res, err = d.dispatchScopeCreate(ctx, actionID, args)
	case "scope.use":
		res, err = d.dispatchScopeUse(ctx, actionID, args)
	case "scope.clear":
		res, err = d.dispatchScopeClear(ctx, actionID, args)
	case "scope.bind":
		res, err = d.dispatchScopeBind(ctx, actionID, args, true)
	case "scope.unbind":
		res, err = d.dispatchScopeBind(ctx, actionID, args, false)
	case "scope.active":
		res, err = d.dispatchScopeActive(ctx, actionID)
	case "scope.pick":
		res, err = d.dispatchScopePick(ctx, actionID, args)
	default:
		return Result{}, false, nil
	}
	return res, true, err
}

func (d *Dispatcher) dispatchScopeList(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	scopes, err := d.store.List(ctx, domain.Query{
		Kind: "scope", Search: strArg(args, "search"), IncludeArchived: boolArg(args, "includeArchived", false),
	})
	if err != nil {
		return Result{}, err
	}
	activeID := d.activeScopeID(ctx)
	sort.SliceStable(scopes, func(i, j int) bool {
		if ai, aj := scopes[i].ID == activeID || scopes[i].BoolProp("active"), scopes[j].ID == activeID || scopes[j].BoolProp("active"); ai != aj {
			return ai
		}
		if pi, pj := scopes[i].BoolProp("pinned"), scopes[j].BoolProp("pinned"); pi != pj {
			return pi
		}
		if ti, tj := strings.ToLower(scopes[i].Title()), strings.ToLower(scopes[j].Title()); ti != tj {
			return ti < tj
		}
		return scopes[i].ID < scopes[j].ID
	})
	activeLabel := ""
	for _, sc := range scopes {
		if sc.ID == activeID || (activeID == "" && sc.BoolProp("active")) {
			activeID = sc.ID
			spec := domain.ParseScope(sc)
			activeLabel = spec.Icon + " " + spec.Title
			break
		}
	}
	msg := fmt.Sprintf("%d scope(s) · unscoped", len(scopes))
	if activeLabel != "" {
		msg = fmt.Sprintf("%d scope(s) · active: %s", len(scopes), activeLabel)
	}
	return Result{ActionID: actionID, Message: msg, Data: scopes, Meta: map[string]any{"activeId": activeID}}, nil
}

func (d *Dispatcher) dispatchScopeCreate(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	title := strings.TrimSpace(strArg(args, "title"))
	if title == "" {
		return Result{}, errors.New("scope title is required")
	}
	listPair := func(a, b string) []string {
		return nonNilStrings(normalizeUniqueStrings(append(parseStringListArg(args[a]), parseStringListArg(args[b])...), nil, false))
	}
	props := map[string]any{
		"title": title, "description": strings.TrimSpace(strArg(args, "description")),
		"icon":        cmp.Or(strings.TrimSpace(strArg(args, "icon")), domain.DefaultScopeIcon),
		"color":       cmp.Or(strings.TrimSpace(strArg(args, "color")), domain.DefaultScopeColor),
		"projectIds":  listPair("projectIds", "projects"),
		"taskIds":     listPair("taskIds", "tasks"),
		"paneIds":     listPair("paneIds", "panes"),
		"sidePaneIds": listPair("sidePaneIds", "sidePanes"),
		"tags":        nonNilStrings(normalizeScopeTags(parseStringListArg(args["tags"]))),
		"tagMatch":    domain.NormalizeScopeTagMatch(strArg(args, "tagMatch")),
		"layout":      strings.TrimSpace(strArg(args, "layout")),
		"filterQuery": strings.TrimSpace(strArg(args, "filterQuery")),
		"defaultPage": strings.TrimSpace(strArg(args, "defaultPage")),
		"active":      false,
		"pinned":      boolArg(args, "pinned", false),
	}
	rec, err := d.store.Create(ctx, "scope", strings.TrimSpace(strArg(args, "id")), props)
	if err != nil {
		return Result{}, err
	}
	d.syncScopeIncludeEdges(ctx, rec)
	if boolArg(args, "activate", false) {
		used, err := d.activateScope(ctx, rec, args)
		if err != nil {
			return Result{}, err
		}
		spec := domain.ParseScope(used)
		return Result{
			ActionID: actionID, Message: fmt.Sprintf("Created & activated scope %s %s", spec.Icon, spec.Title),
			Done: used, Meta: map[string]any{"activeId": used.ID},
		}, nil
	}
	spec := domain.ParseScope(rec)
	return Result{ActionID: actionID, Message: fmt.Sprintf("Created scope %s %s", spec.Icon, spec.Title), Done: rec}, nil
}

func (d *Dispatcher) dispatchScopeUse(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	query := cmp.Or(strings.TrimSpace(strArg(args, "id")), strings.TrimSpace(strArg(args, "scope")), strings.TrimSpace(strArg(args, "title")))
	if query == "" {
		return Result{}, errors.New("scope id or title is required")
	}
	target, err := d.resolveScopeRecord(ctx, query)
	if err != nil {
		return Result{}, err
	}
	if target.BoolProp("archived") {
		return Result{}, fmt.Errorf("scope %s is archived", target.ID)
	}
	prevID := d.activeScopeID(ctx)
	updated, err := d.activateScope(ctx, target, args)
	if err != nil {
		return Result{}, err
	}
	spec := domain.ParseScope(updated)
	return Result{
		ActionID: actionID, Message: fmt.Sprintf("Active scope -> %s %s", spec.Icon, spec.Title),
		Done: updated, Meta: map[string]any{"activeId": updated.ID, "previousId": prevID},
	}, nil
}

func (d *Dispatcher) dispatchScopeClear(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	prevID := d.activeScopeID(ctx)
	if err := d.deactivateAllScopes(ctx, "", prevID, args); err != nil {
		return Result{}, err
	}
	if err := d.setScopeActiveSetting(ctx, ""); err != nil {
		return Result{}, err
	}
	m := map[string]any{"activeId": "", "previousId": prevID}
	return Result{ActionID: actionID, Message: "Cleared active scope (global view)", Done: m, Meta: m}, nil
}

func (d *Dispatcher) dispatchScopeBind(ctx context.Context, actionID string, args map[string]any, bind bool) (Result, error) {
	targetKind, targetID, isSidePane, tagName, err := parseScopeBindTarget(args)
	if err != nil {
		return Result{}, err
	}
	scopeQuery := cmp.Or(strings.TrimSpace(strArg(args, "scopeId")), strings.TrimSpace(strArg(args, "scope")))
	if scopeQuery == "" && (tagName != "" || cmp.Or(strArg(args, "ref"), strArg(args, "refId"), strArg(args, "projectId"), strArg(args, "taskId"), strArg(args, "paneId"), strArg(args, "sidePaneId")) != "") {
		scopeQuery = strings.TrimSpace(strArg(args, "id"))
	}
	var scopeRec domain.Record
	if scopeQuery != "" {
		scopeRec, err = d.resolveScopeRecord(ctx, scopeQuery)
	} else {
		scopeRec, err = d.requireActiveScope(ctx)
	}
	if err != nil {
		return Result{}, err
	}
	spec := domain.ParseScope(scopeRec)

	if tagName != "" {
		tags := spec.Tags
		if bind {
			tags = normalizeScopeTags(append(tags, tagName))
		} else {
			tags = slices.DeleteFunc(slices.Clone(tags), func(t string) bool { return strings.EqualFold(t, tagName) })
		}
		updated, err := d.store.Patch(ctx, scopeRec.Ref(), map[string]any{"tags": nonNilStrings(tags)})
		if err != nil {
			return Result{}, err
		}
		verb, prep := "Bound", "to"
		if !bind {
			verb, prep = "Unbound", "from"
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%s #%s %s scope %s", verb, tagName, prep, updated.Title()), Done: updated}, nil
	}

	var propKey string
	var cur []string
	var edgeMeta map[string]any
	relRef := domain.Ref{Kind: targetKind, ID: targetID}
	switch targetKind {
	case "project":
		propKey, cur = "projectIds", spec.ProjectIDs
	case "task":
		propKey, cur = "taskIds", spec.TaskIDs
	case "pane":
		if isSidePane {
			propKey, cur, edgeMeta = "sidePaneIds", spec.SidePaneIDs, map[string]any{"role": "sidePane"}
		} else {
			propKey, cur = "paneIds", spec.PaneIDs
		}
	default:
		return Result{}, fmt.Errorf("unsupported scope binding kind %q (expected project, task, pane, or sidePane)", targetKind)
	}

	patch := map[string]any{}
	if bind {
		patch[propKey] = nonNilStrings(addStringUnique(cur, targetID))
	} else {
		patch[propKey] = nonNilStrings(removeString(cur, targetID))
		if targetKind == "pane" && !isSidePane && slices.Contains(spec.SidePaneIDs, targetID) && !slices.Contains(spec.PaneIDs, targetID) {
			patch["sidePaneIds"] = nonNilStrings(removeString(spec.SidePaneIDs, targetID))
		}
	}
	updated, err := d.store.Patch(ctx, scopeRec.Ref(), patch)
	if err != nil {
		return Result{}, err
	}
	if bind {
		_, _ = d.store.Relate(ctx, updated.Ref(), EdgeScopeIncludes, relRef, edgeMeta)
		return Result{ActionID: actionID, Message: fmt.Sprintf("Bound %s to scope %s", relRef, updated.Title()), Done: updated}, nil
	}
	if !domain.ParseScope(updated).ContainsRef(relRef) {
		_ = d.store.Unrelate(ctx, updated.Ref(), EdgeScopeIncludes, relRef)
	}
	return Result{ActionID: actionID, Message: fmt.Sprintf("Unbound %s from scope %s", relRef, updated.Title()), Done: updated}, nil
}

func (d *Dispatcher) dispatchScopeActive(ctx context.Context, actionID string) (Result, error) {
	rec, ok := d.resolveActiveScope(ctx)
	if !ok {
		return Result{
			ActionID: actionID, Message: "No active scope (global view)",
			Data: map[string]any{
				"active": false, "scope": nil,
				"counts": map[string]int{"projects": 0, "tasks": 0, "panes": 0, "sidePanes": 0, "tags": 0, "total": 0},
			},
		}, nil
	}
	spec := domain.ParseScope(rec)
	spec.Active = true
	counts := map[string]int{
		"projects": len(spec.ProjectIDs), "tasks": len(spec.TaskIDs), "panes": len(spec.PaneIDs),
		"sidePanes": len(spec.SidePaneIDs), "tags": len(spec.Tags), "total": spec.BoundCount(),
	}
	return Result{
		ActionID: actionID, Message: fmt.Sprintf("Active scope: %s %s (%s)", spec.Icon, spec.Title, spec.Summary()),
		Data: map[string]any{"active": true, "scope": rec, "spec": spec, "counts": counts},
		Meta: map[string]any{"activeId": rec.ID},
	}, nil
}

func (d *Dispatcher) dispatchScopePick(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	if target := cmp.Or(strings.TrimSpace(strArg(args, "id")), strings.TrimSpace(strArg(args, "scope"))); target != "" {
		return d.dispatchScopeUse(ctx, actionID, map[string]any{"id": target})
	}
	if res, handled, err := d.askWindow(ctx, actionID, args); handled || err != nil {
		return res, err
	}
	return Result{ActionID: actionID, Message: "Open scope picker", UIEffect: actionID, Meta: args}, nil
}

func (d *Dispatcher) activateScope(ctx context.Context, target domain.Record, args map[string]any) (domain.Record, error) {
	if err := d.deactivateAllScopes(ctx, target.ID, d.activeScopeID(ctx), args); err != nil {
		return domain.Record{}, err
	}
	updated, err := d.store.Patch(ctx, target.Ref(), map[string]any{"active": true})
	if err != nil {
		return domain.Record{}, err
	}
	if err := d.setScopeActiveSetting(ctx, updated.ID); err != nil {
		return domain.Record{}, err
	}
	return updated, nil
}

func (d *Dispatcher) deactivateAllScopes(ctx context.Context, exceptID, prevID string, args map[string]any) error {
	scopes, err := d.store.List(ctx, domain.Query{Kind: "scope", IncludeArchived: true})
	if err != nil {
		return err
	}
	prevSnap := extractPrevScopeSnapshot(args)
	for _, sc := range scopes {
		if sc.ID == exceptID {
			continue
		}
		isPrev := prevID != "" && sc.ID == prevID
		if !sc.BoolProp("active") && !isPrev {
			continue
		}
		patch := map[string]any{"active": false}
		if isPrev {
			for k, v := range prevSnap {
				patch[k] = v
			}
		}
		if _, err := d.store.Patch(ctx, sc.Ref(), patch); err != nil {
			return err
		}
	}
	return nil
}

func extractPrevScopeSnapshot(args map[string]any) map[string]any {
	if len(args) == 0 {
		return nil
	}
	snap := map[string]any{}
	if page := cmp.Or(strings.TrimSpace(strArg(args, "prevPage")), strings.TrimSpace(strArg(args, "savePage"))); page != "" {
		snap["defaultPage"] = page
	}
	if layout := cmp.Or(strings.TrimSpace(strArg(args, "prevLayout")), strings.TrimSpace(strArg(args, "saveLayout"))); layout != "" {
		snap["layout"] = layout
	}
	for _, k := range []string{"prevFilterQuery", "saveFilterQuery"} {
		if _, has := args[k]; has {
			snap["filterQuery"] = strings.TrimSpace(strArg(args, k))
			break
		}
	}
	if len(snap) == 0 {
		return nil
	}
	return snap
}

func (d *Dispatcher) setScopeActiveSetting(ctx context.Context, scopeID string) error {
	ref := domain.Ref{Kind: "setting", ID: "scope.active"}
	if _, err := d.store.Get(ctx, ref); err == nil {
		_, err = d.store.SetProperty(ctx, ref, "value", scopeID)
		return err
	}
	_, err := d.store.Upsert(ctx, "setting", "scope.active", map[string]any{
		"title": "Active Workspace Scope", "value": scopeID, "valueType": "ref",
		"targetKind": "scope", "category": "workspace",
		"description": "Currently active scope record ID (empty for global unscoped view).",
	})
	return err
}

func (d *Dispatcher) activeScopeID(ctx context.Context) string {
	if setting, err := d.store.Get(ctx, domain.Ref{Kind: "setting", ID: "scope.active"}); err == nil {
		if id := strings.TrimSpace(setting.StringProp("value")); id != "" {
			return id
		}
	}
	if scopes, err := d.store.List(ctx, domain.Query{Kind: "scope"}); err == nil {
		for _, sc := range scopes {
			if sc.BoolProp("active") {
				return sc.ID
			}
		}
	}
	return ""
}

func (d *Dispatcher) resolveActiveScope(ctx context.Context) (domain.Record, bool) {
	if id := d.activeScopeID(ctx); id != "" {
		if rec, err := d.store.Get(ctx, domain.Ref{Kind: "scope", ID: id}); err == nil && !rec.BoolProp("archived") {
			return rec, true
		}
	}
	return domain.Record{}, false
}

func (d *Dispatcher) requireActiveScope(ctx context.Context) (domain.Record, error) {
	if rec, ok := d.resolveActiveScope(ctx); ok {
		return rec, nil
	}
	return domain.Record{}, errors.New("no active scope (pass scopeId or activate a scope with scope.use)")
}

func (d *Dispatcher) resolveScopeRecord(ctx context.Context, query string) (domain.Record, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return domain.Record{}, errors.New("scope id or title is required")
	}
	if rec, ok := d.findRecordByIDOrTitle(ctx, "scope", query); ok {
		return rec, nil
	}
	if rec, err := d.store.ResolveRef(ctx, "scope", query); err == nil {
		return rec, nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return domain.Record{}, err
	}
	return domain.Record{}, fmt.Errorf("scope %q not found", query)
}

func (d *Dispatcher) syncScopeIncludeEdges(ctx context.Context, scopeRec domain.Record) {
	spec := domain.ParseScope(scopeRec)
	for _, group := range []struct {
		kind string
		ids  []string
		meta map[string]any
	}{
		{"project", spec.ProjectIDs, nil},
		{"task", spec.TaskIDs, nil},
		{"pane", spec.PaneIDs, nil},
		{"pane", spec.SidePaneIDs, map[string]any{"role": "sidePane"}},
	} {
		for _, id := range group.ids {
			_, _ = d.store.Relate(ctx, scopeRec.Ref(), EdgeScopeIncludes, domain.Ref{Kind: group.kind, ID: id}, group.meta)
		}
	}
}

func parseScopeBindTarget(args map[string]any) (kind, id string, sidePane bool, tag string, err error) {
	if rawTag := domain.NormalizeTagName(strArg(args, "tag")); rawTag != "" {
		return "", "", false, rawTag, nil
	}
	sidePane = boolArg(args, "sidePane", false) || strings.EqualFold(strArg(args, "role"), "sidePane")
	if rawRef := strings.TrimSpace(strArg(args, "ref")); rawRef != "" {
		k, v, ok := strings.Cut(rawRef, ":")
		if !ok || strings.TrimSpace(k) == "" || strings.TrimSpace(v) == "" {
			return "", "", false, "", fmt.Errorf("invalid ref %q (expected kind:id)", rawRef)
		}
		return normalizeScopeBindKind(k, v, sidePane)
	}
	for _, c := range []struct {
		arg, kind string
		side      bool
	}{
		{"projectId", "project", false}, {"taskId", "task", false},
		{"sidePaneId", "pane", true}, {"paneId", "pane", sidePane},
	} {
		if id := strings.TrimSpace(strArg(args, c.arg)); id != "" {
			return c.kind, id, c.side, "", nil
		}
	}
	rk := cmp.Or(strings.TrimSpace(strArg(args, "refKind")), strings.TrimSpace(strArg(args, "kind")))
	ri := cmp.Or(strings.TrimSpace(strArg(args, "refId")), strings.TrimSpace(strArg(args, "targetId")))
	if ri == "" && strArg(args, "scopeId") != "" {
		ri = strings.TrimSpace(strArg(args, "id"))
	}
	if rk != "" && ri != "" {
		return normalizeScopeBindKind(rk, ri, sidePane)
	}
	return "", "", false, "", errors.New("target ref is required (pass ref=\"kind:id\", refKind+refId, or projectId/taskId/paneId/sidePaneId)")
}

func normalizeScopeBindKind(rawKind, rawID string, sidePane bool) (string, string, bool, string, error) {
	switch k := strings.ToLower(strings.TrimSpace(rawKind)); k {
	case "project", "task":
		return k, strings.TrimSpace(rawID), false, "", nil
	case "pane":
		return "pane", strings.TrimSpace(rawID), sidePane, "", nil
	case "sidepane", "side_pane", "side-pane":
		return "pane", strings.TrimSpace(rawID), true, "", nil
	default:
		return "", "", false, "", fmt.Errorf("unsupported scope binding kind %q (expected project, task, pane, or sidePane)", rawKind)
	}
}

func normalizeScopeTags(in []string) []string {
	return normalizeUniqueStrings(in, domain.NormalizeTagName, true)
}

func addStringUnique(in []string, item string) []string {
	if item = strings.TrimSpace(item); item == "" || slices.Contains(in, item) {
		return slices.Clone(in)
	}
	return append(slices.Clone(in), item)
}

func removeString(in []string, item string) []string {
	return slices.DeleteFunc(slices.Clone(in), func(s string) bool { return s == item })
}

func nonNilStrings(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	return in
}
