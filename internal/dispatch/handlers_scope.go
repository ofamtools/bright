package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"bright/internal/domain"
	"bright/internal/store"
)

// EdgeScopeIncludes is the canonical directed relation from a `scope` record
// to each bound entity (`project`, `task`, `pane`, or side-pane).
const EdgeScopeIncludes = "includes"

// dispatchScopeAction handles all first-class `scope.*` workspace actions.
// Returns (result, true, err) for scope actions and (Result{}, false, nil) otherwise.
func (d *Dispatcher) dispatchScopeAction(ctx context.Context, actionID string, args map[string]any) (Result, bool, error) {
	switch actionID {
	case "scope.list":
		res, err := d.dispatchScopeList(ctx, actionID, args)
		return res, true, err
	case "scope.create":
		res, err := d.dispatchScopeCreate(ctx, actionID, args)
		return res, true, err
	case "scope.use":
		res, err := d.dispatchScopeUse(ctx, actionID, args)
		return res, true, err
	case "scope.clear":
		res, err := d.dispatchScopeClear(ctx, actionID, args)
		return res, true, err
	case "scope.bind":
		res, err := d.dispatchScopeBind(ctx, actionID, args, true)
		return res, true, err
	case "scope.unbind":
		res, err := d.dispatchScopeBind(ctx, actionID, args, false)
		return res, true, err
	case "scope.active":
		res, err := d.dispatchScopeActive(ctx, actionID)
		return res, true, err
	case "scope.pick":
		res, err := d.dispatchScopePick(ctx, actionID, args)
		return res, true, err
	default:
		return Result{}, false, nil
	}
}

func (d *Dispatcher) dispatchScopeList(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	scopes, err := d.store.List(ctx, domain.Query{
		Kind:            "scope",
		Search:          strArg(args, "search"),
		IncludeArchived: boolArg(args, "includeArchived", false),
	})
	if err != nil {
		return Result{}, err
	}
	activeID := d.activeScopeID(ctx)
	sort.SliceStable(scopes, func(i, j int) bool {
		ai := scopes[i].ID == activeID || scopes[i].BoolProp("active")
		aj := scopes[j].ID == activeID || scopes[j].BoolProp("active")
		if ai != aj {
			return ai
		}
		pi, pj := scopes[i].BoolProp("pinned"), scopes[j].BoolProp("pinned")
		if pi != pj {
			return pi
		}
		ti, tj := strings.ToLower(scopes[i].Title()), strings.ToLower(scopes[j].Title())
		if ti != tj {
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
	return Result{
		ActionID: actionID,
		Message:  msg,
		Data:     scopes,
		Meta:     map[string]any{"activeId": activeID},
	}, nil
}

func (d *Dispatcher) dispatchScopeCreate(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	title := strings.TrimSpace(strArg(args, "title"))
	if title == "" {
		return Result{}, errors.New("scope title is required")
	}
	projectIDs := dedupeStrings(append(parseStringListArg(args["projectIds"]), parseStringListArg(args["projects"])...))
	taskIDs := dedupeStrings(append(parseStringListArg(args["taskIds"]), parseStringListArg(args["tasks"])...))
	paneIDs := dedupeStrings(append(parseStringListArg(args["paneIds"]), parseStringListArg(args["panes"])...))
	sidePaneIDs := dedupeStrings(append(parseStringListArg(args["sidePaneIds"]), parseStringListArg(args["sidePanes"])...))
	tags := normalizeScopeTags(parseStringListArg(args["tags"]))

	props := map[string]any{
		"title":       title,
		"description": strings.TrimSpace(strArg(args, "description")),
		"icon":        cmp.Or(strings.TrimSpace(strArg(args, "icon")), domain.DefaultScopeIcon),
		"color":       cmp.Or(strings.TrimSpace(strArg(args, "color")), domain.DefaultScopeColor),
		"projectIds":  nonNilStrings(projectIDs),
		"taskIds":     nonNilStrings(taskIDs),
		"paneIds":     nonNilStrings(paneIDs),
		"sidePaneIds": nonNilStrings(sidePaneIDs),
		"tags":        nonNilStrings(tags),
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
			ActionID: actionID,
			Message:  fmt.Sprintf("Created & activated scope %s %s", spec.Icon, spec.Title),
			Data:     used,
			Meta:     map[string]any{"activeId": used.ID},
		}, nil
	}

	spec := domain.ParseScope(rec)
	return Result{
		ActionID: actionID,
		Message:  fmt.Sprintf("Created scope %s %s", spec.Icon, spec.Title),
		Data:     rec,
	}, nil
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
		ActionID: actionID,
		Message:  fmt.Sprintf("Active scope -> %s %s", spec.Icon, spec.Title),
		Data:     updated,
		Meta:     map[string]any{"activeId": updated.ID, "previousId": prevID},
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
	return Result{
		ActionID: actionID,
		Message:  "Cleared active scope (global view)",
		Data:     map[string]any{"activeId": "", "previousId": prevID},
		Meta:     map[string]any{"activeId": "", "previousId": prevID},
	}, nil
}

func (d *Dispatcher) dispatchScopeBind(ctx context.Context, actionID string, args map[string]any, bind bool) (Result, error) {
	targetKind, targetID, isSidePane, tagName, err := parseScopeBindTarget(args)
	if err != nil {
		return Result{}, err
	}

	scopeQuery := cmp.Or(strings.TrimSpace(strArg(args, "scopeId")), strings.TrimSpace(strArg(args, "scope")))
	if scopeQuery == "" {
		// Allow `id` as scope ID when the target was supplied via ref/refId/projectId/taskId/paneId/sidePaneId/tag.
		if strArg(args, "ref") != "" || strArg(args, "refId") != "" || strArg(args, "projectId") != "" ||
			strArg(args, "taskId") != "" || strArg(args, "paneId") != "" || strArg(args, "sidePaneId") != "" || tagName != "" {
			scopeQuery = strings.TrimSpace(strArg(args, "id"))
		}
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

	// Optional tag binding convenience.
	if tagName != "" {
		tags := spec.Tags
		if bind {
			tags = normalizeScopeTags(append(tags, tagName))
		} else {
			filtered := make([]string, 0, len(tags))
			for _, t := range tags {
				if !strings.EqualFold(t, tagName) {
					filtered = append(filtered, t)
				}
			}
			tags = filtered
		}
		updated, err := d.store.Patch(ctx, scopeRec.Ref(), map[string]any{"tags": nonNilStrings(tags)})
		if err != nil {
			return Result{}, err
		}
		verb := "Bound"
		prep := "to"
		if !bind {
			verb = "Unbound"
			prep = "from"
		}
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("%s #%s %s scope %s", verb, tagName, prep, updated.Title()),
			Data:     updated,
		}, nil
	}

	var propKey string
	var cur []string
	var relRef domain.Ref
	var edgeMeta map[string]any
	switch targetKind {
	case "project":
		propKey = "projectIds"
		cur = spec.ProjectIDs
		relRef = domain.Ref{Kind: "project", ID: targetID}
	case "task":
		propKey = "taskIds"
		cur = spec.TaskIDs
		relRef = domain.Ref{Kind: "task", ID: targetID}
	case "pane":
		relRef = domain.Ref{Kind: "pane", ID: targetID}
		if isSidePane {
			propKey = "sidePaneIds"
			cur = spec.SidePaneIDs
			edgeMeta = map[string]any{"role": "sidePane"}
		} else {
			propKey = "paneIds"
			cur = spec.PaneIDs
		}
	default:
		return Result{}, fmt.Errorf("unsupported scope binding kind %q (expected project, task, pane, or sidePane)", targetKind)
	}

	patch := map[string]any{}
	if bind {
		next := addStringUnique(cur, targetID)
		patch[propKey] = nonNilStrings(next)
	} else {
		next := removeString(cur, targetID)
		patch[propKey] = nonNilStrings(next)
		// If unbinding a pane without explicit sidePane flag and it wasn't in paneIds, also check sidePaneIds.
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
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("Bound %s to scope %s", relRef, updated.Title()),
			Data:     updated,
		}, nil
	}

	// Only remove the `includes` edge if the ref is no longer bound in the updated scope.
	updatedSpec := domain.ParseScope(updated)
	if !updatedSpec.ContainsRef(relRef) {
		_ = d.store.Unrelate(ctx, updated.Ref(), EdgeScopeIncludes, relRef)
	}
	return Result{
		ActionID: actionID,
		Message:  fmt.Sprintf("Unbound %s from scope %s", relRef, updated.Title()),
		Data:     updated,
	}, nil
}

func (d *Dispatcher) dispatchScopeActive(ctx context.Context, actionID string) (Result, error) {
	rec, ok := d.resolveActiveScope(ctx)
	if !ok {
		counts := map[string]int{
			"projects":  0,
			"tasks":     0,
			"panes":     0,
			"sidePanes": 0,
			"tags":      0,
			"total":     0,
		}
		return Result{
			ActionID: actionID,
			Message:  "No active scope (global view)",
			Data: map[string]any{
				"active": false,
				"scope":  nil,
				"counts": counts,
			},
		}, nil
	}
	spec := domain.ParseScope(rec)
	spec.Active = true
	counts := map[string]int{
		"projects":  len(spec.ProjectIDs),
		"tasks":     len(spec.TaskIDs),
		"panes":     len(spec.PaneIDs),
		"sidePanes": len(spec.SidePaneIDs),
		"tags":      len(spec.Tags),
		"total":     spec.BoundCount(),
	}
	return Result{
		ActionID: actionID,
		Message:  fmt.Sprintf("Active scope: %s %s (%s)", spec.Icon, spec.Title, spec.Summary()),
		Data: map[string]any{
			"active": true,
			"scope":  rec,
			"spec":   spec,
			"counts": counts,
		},
		Meta: map[string]any{"activeId": rec.ID},
	}, nil
}

func (d *Dispatcher) dispatchScopePick(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	if target := cmp.Or(strings.TrimSpace(strArg(args, "id")), strings.TrimSpace(strArg(args, "scope"))); target != "" {
		return d.dispatchScopeUse(ctx, actionID, map[string]any{"id": target})
	}
	d.mu.RLock()
	hook := d.uiHook
	d.mu.RUnlock()
	if hook != nil {
		if res, handled, err := hook(actionID, args); handled || err != nil {
			res.ActionID = actionID
			return res, err
		}
	}
	return Result{ActionID: actionID, Message: "Open scope picker", UIEffect: actionID, Meta: args}, nil
}

func (d *Dispatcher) activateScope(ctx context.Context, target domain.Record, args map[string]any) (domain.Record, error) {
	prevID := d.activeScopeID(ctx)
	if err := d.deactivateAllScopes(ctx, target.ID, prevID, args); err != nil {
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
	if _, has := args["prevFilterQuery"]; has {
		snap["filterQuery"] = strings.TrimSpace(strArg(args, "prevFilterQuery"))
	} else if _, has := args["saveFilterQuery"]; has {
		snap["filterQuery"] = strings.TrimSpace(strArg(args, "saveFilterQuery"))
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
		"title":       "Active Workspace Scope",
		"value":       scopeID,
		"valueType":   "ref",
		"targetKind":  "scope",
		"category":    "workspace",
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
	if rec, err := d.store.Get(ctx, domain.Ref{Kind: "scope", ID: query}); err == nil {
		return rec, nil
	}
	scopes, err := d.store.List(ctx, domain.Query{Kind: "scope"})
	if err != nil {
		return domain.Record{}, err
	}
	for _, sc := range scopes {
		if strings.EqualFold(sc.Title(), query) || strings.EqualFold(sc.ID, query) {
			return sc, nil
		}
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
	for _, id := range spec.ProjectIDs {
		_, _ = d.store.Relate(ctx, scopeRec.Ref(), EdgeScopeIncludes, domain.Ref{Kind: "project", ID: id}, nil)
	}
	for _, id := range spec.TaskIDs {
		_, _ = d.store.Relate(ctx, scopeRec.Ref(), EdgeScopeIncludes, domain.Ref{Kind: "task", ID: id}, nil)
	}
	for _, id := range spec.PaneIDs {
		_, _ = d.store.Relate(ctx, scopeRec.Ref(), EdgeScopeIncludes, domain.Ref{Kind: "pane", ID: id}, nil)
	}
	for _, id := range spec.SidePaneIDs {
		_, _ = d.store.Relate(ctx, scopeRec.Ref(), EdgeScopeIncludes, domain.Ref{Kind: "pane", ID: id}, map[string]any{"role": "sidePane"})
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
	if pid := strings.TrimSpace(strArg(args, "projectId")); pid != "" {
		return "project", pid, false, "", nil
	}
	if tid := strings.TrimSpace(strArg(args, "taskId")); tid != "" {
		return "task", tid, false, "", nil
	}
	if spid := strings.TrimSpace(strArg(args, "sidePaneId")); spid != "" {
		return "pane", spid, true, "", nil
	}
	if paneID := strings.TrimSpace(strArg(args, "paneId")); paneID != "" {
		return "pane", paneID, sidePane, "", nil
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
	k := strings.ToLower(strings.TrimSpace(rawKind))
	id := strings.TrimSpace(rawID)
	switch k {
	case "project", "task":
		return k, id, false, "", nil
	case "pane":
		return "pane", id, sidePane, "", nil
	case "sidepane", "side_pane", "side-pane":
		return "pane", id, true, "", nil
	default:
		return "", "", false, "", fmt.Errorf("unsupported scope binding kind %q (expected project, task, pane, or sidePane)", rawKind)
	}
}

func dedupeStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func normalizeScopeTags(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		norm := domain.NormalizeTagName(s)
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

func addStringUnique(in []string, item string) []string {
	item = strings.TrimSpace(item)
	if item == "" {
		return in
	}
	if slices.Contains(in, item) {
		return slices.Clone(in)
	}
	out := make([]string, 0, len(in)+1)
	out = append(out, in...)
	out = append(out, item)
	return out
}

func removeString(in []string, item string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s != item {
			out = append(out, s)
		}
	}
	return out
}

func nonNilStrings(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	return in
}
