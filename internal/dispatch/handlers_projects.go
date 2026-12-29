package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"ofam.dev/mabuchii/internal/dispatch/singleproj"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/review"
)

const (
	EdgeInProject   = "in_project"
	EdgeHasArtifact = "has_artifact"
)

var (
	taskContextEdges = []string{EdgeHasArtifact, "references", "tracks", "asks"}
	taskAssignEdges  = []string{EdgeHasArtifact, "works_on", "references", "tracks", "asks", "attached_to"}
)

func (d *Dispatcher) dispatchProjectAction(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	switch actionID {
	case "project.create":
		title := strings.TrimSpace(strArg(args, "title"))
		if title == "" {
			return Result{}, errors.New("project title is required")
		}
		props := map[string]any{
			"title":  title,
			"icon":   cmp.Or(strings.TrimSpace(strArg(args, "icon")), "◈"),
			"status": cmp.Or(strings.TrimSpace(strArg(args, "status")), "active"),
		}
		copyNonEmptyArgs(props, args, "color", "themeId", "description", "cwd")
		rec, err := d.store.Create(ctx, "project", "", props)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Created project %s %s", rec.StringProp("icon"), rec.Title()), Done: rec}, nil

	case "project.assign":
		ref := domain.Ref{Kind: strArg(args, "kind"), ID: strArg(args, "id")}
		if ref.IsZero() {
			return Result{}, errors.New("kind and id are required")
		}
		rec, err := d.store.Get(ctx, ref)
		if err != nil {
			return Result{}, err
		}
		if addID := strArg(args, "add"); addID != "" {
			proj, err := d.ensureProjectRecord(ctx, addID)
			if err != nil {
				return Result{}, err
			}
			if _, handled, serr := singleproj.SyncTargets(ctx, d.store, rec, []domain.Record{proj}); serr != nil {
				return Result{}, serr
			} else if handled {
				return Result{ActionID: actionID, Message: fmt.Sprintf("Assigned %s -> %s", rec.Title(), proj.Title()), Done: proj}, nil
			}
			rel, err := d.store.Relate(ctx, rec.Ref(), EdgeInProject, proj.Ref(), nil)
			if err != nil {
				return Result{}, err
			}
			d.onAttachedToProject(ctx, rec.Ref(), proj.Ref())
			return Result{ActionID: actionID, Message: fmt.Sprintf("Assigned %s -> %s", rec.Title(), proj.Title()), Done: rel}, nil
		}
		if remID := strArg(args, "remove"); remID != "" {
			d.unrelateBoth(ctx, rec.Ref(), domain.Ref{Kind: "project", ID: remID}, EdgeInProject, "projectId")
			singleproj.ClearIfMatches(ctx, d.store, rec.Ref(), remID)
			return Result{ActionID: actionID, Message: fmt.Sprintf("Removed %s from project %s", rec.Title(), remID)}, nil
		}
		projects, err := d.syncRecordProjects(ctx, rec, parseStringListArg(args["projects"]))
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Assigned %s to %d project(s)", rec.Title(), len(projects)), Done: projects}, nil

	case "project.items":
		projID := strArg(args, "id")
		if projID == "" {
			return Result{}, errors.New("project id is required")
		}
		projRef := domain.Ref{Kind: "project", ID: projID}
		proj, err := d.store.Get(ctx, projRef)
		if err != nil {
			return Result{}, err
		}
		kindFilter, needle := strings.TrimSpace(strArg(args, "kind")), strings.ToLower(strings.TrimSpace(strArg(args, "search")))
		rels, err := d.store.Related(ctx, projRef, "")
		if err != nil {
			return Result{}, err
		}
		seen := map[domain.Ref]bool{projRef: true}
		var out []domain.Record
		for _, rel := range rels {
			if rel.Edge != EdgeInProject && rel.Edge != "projectId" {
				continue
			}
			other := otherEnd(rel, projRef)
			if seen[other] || (kindFilter != "" && other.Kind != kindFilter) {
				continue
			}
			seen[other] = true
			rec, err := d.store.Get(ctx, other)
			if err != nil || rec.BoolProp("archived") {
				continue
			}
			if needle != "" {
				if _, ok := domain.MatchRecord(rec, d.store.LabelPropForKind(ctx, rec.Kind), needle); !ok {
					continue
				}
			}
			out = append(out, rec)
		}
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].Kind != out[j].Kind {
				return out[i].Kind < out[j].Kind
			}
			return strings.ToLower(out[i].Title()) < strings.ToLower(out[j].Title())
		})
		return Result{ActionID: actionID, Message: fmt.Sprintf("%d item(s) in %s", len(out), proj.Title()), Data: out}, nil

	case "project.add_dir":
		return d.dispatchProjectAddDir(ctx, actionID, args)
	case "project.context":
		return d.dispatchProjectContext(ctx, actionID, args)
	case "project.add_context":
		return d.dispatchProjectAddContext(ctx, actionID, args)
	case "project.capture":
		return d.dispatchProjectCapture(ctx, actionID, args)
	case "context.attach":
		return d.dispatchContextAttach(ctx, actionID, args)
	case "project.review_item", "ignore_rule.create", "ignore_rule.list":
		msg, done, data, err := review.DispatchAction(ctx, d.store, actionID, args)
		return Result{ActionID: actionID, Message: msg, Done: done, Data: data}, err
	}
	return Result{}, fmt.Errorf("unknown project action %q", actionID)
}

func (d *Dispatcher) unrelateBoth(ctx context.Context, a, b domain.Ref, edges ...string) {
	for _, edge := range edges {
		_ = d.store.Unrelate(ctx, a, edge, b)
		_ = d.store.Unrelate(ctx, b, edge, a)
	}
}

func (d *Dispatcher) resolveExistingRefs(ctx context.Context, raw any, exclude domain.Ref) []domain.Ref {
	rawRefs := parseRefListArg(raw)
	want := make([]domain.Ref, 0, len(rawRefs))
	seen := map[domain.Ref]bool{exclude: true}
	for _, r := range rawRefs {
		if r.IsZero() || seen[r] {
			continue
		}
		if _, err := d.store.Get(ctx, r); err != nil {
			continue
		}
		seen[r] = true
		want = append(want, r)
	}
	return want
}

func (d *Dispatcher) dispatchContextAttach(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	target := domain.Ref{Kind: strArg(args, "targetKind"), ID: strArg(args, "targetId")}
	if target.IsZero() {
		return Result{}, errors.New("targetKind and targetId are required")
	}
	targetRec, err := d.store.Get(ctx, target)
	if err != nil {
		return Result{}, err
	}
	if addKind, addID := strArg(args, "addKind"), strArg(args, "addId"); addKind != "" && addID != "" {
		itemRef := domain.Ref{Kind: addKind, ID: addID}
		if _, err := d.store.Get(ctx, itemRef); err != nil {
			return Result{}, err
		}
		rel, err := d.attachPair(ctx, target, itemRef)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Attached %s <-> %s", itemRef, targetRec.Title()), Done: rel}, nil
	}
	if remKind, remID := strArg(args, "removeKind"), strArg(args, "removeId"); remKind != "" && remID != "" {
		itemRef := domain.Ref{Kind: remKind, ID: remID}
		d.detachPair(ctx, target, itemRef)
		return Result{ActionID: actionID, Message: fmt.Sprintf("Detached %s from %s", itemRef, targetRec.Title())}, nil
	}
	want := d.resolveExistingRefs(ctx, args["items"], target)
	if err := d.syncContextAttachments(ctx, target, want); err != nil {
		return Result{}, err
	}
	return Result{ActionID: actionID, Message: fmt.Sprintf("Synced %d linked item(s) on %s", len(want), targetRec.Title()), Done: want}, nil
}

func (d *Dispatcher) attachPair(ctx context.Context, target, item domain.Ref) (domain.Relation, error) {
	if rel, handled, err := singleproj.AttachPair(ctx, d.store, target, item); handled {
		return rel, err
	}
	switch {
	case target.Kind == "project":
		rel, err := d.store.Relate(ctx, item, EdgeInProject, target, nil)
		if err == nil {
			d.onAttachedToProject(ctx, item, target)
		}
		return rel, err
	case item.Kind == "project":
		rel, err := d.store.Relate(ctx, target, EdgeInProject, item, nil)
		if err == nil {
			d.onAttachedToProject(ctx, target, item)
		}
		return rel, err
	case target.Kind == "task":
		return d.store.Relate(ctx, target, EdgeHasArtifact, item, nil)
	case item.Kind == "task":
		return d.store.Relate(ctx, item, EdgeHasArtifact, target, nil)
	default:
		return d.store.Relate(ctx, target, "references", item, nil)
	}
}

func (d *Dispatcher) detachPair(ctx context.Context, target, item domain.Ref) {
	switch {
	case target.Kind == "project" || item.Kind == "project":
		d.unrelateBoth(ctx, target, item, EdgeInProject, "projectId")
		if target.Kind == "project" {
			target, item = item, target
		}
		singleproj.ClearIfMatches(ctx, d.store, target, item.ID)
	case target.Kind == "task" || item.Kind == "task":
		d.unrelateBoth(ctx, target, item, taskContextEdges...)
	default:
		d.unrelateBoth(ctx, target, item, "references")
	}
}

func isContextAttachableKind(kind string) bool {
	switch kind {
	case "context", "page", "link", "document", domain.CodeFileKind, "pr", "snippet", "video", "question", "decision", "slack_message", "command", "service", "repo", "worktree":
		return true
	default:
		return false
	}
}

func (d *Dispatcher) dispatchTaskAssign(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	ref := domain.Ref{Kind: strArg(args, "kind"), ID: strArg(args, "id")}
	if ref.IsZero() {
		return Result{}, errors.New("kind and id are required")
	}
	rec, err := d.store.Get(ctx, ref)
	if err != nil {
		return Result{}, err
	}
	if rec.Kind == "task" && args["items"] != nil {
		want := d.resolveExistingRefs(ctx, args["items"], ref)
		if err := d.syncTaskAssignedItems(ctx, rec, want); err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Assigned %d item(s) to %s", len(want), rec.Title()), Done: want}, nil
	}
	if addID := strArg(args, "add"); addID != "" {
		taskRec, err := d.ensureTaskRecord(ctx, addID)
		if err != nil {
			return Result{}, err
		}
		if taskRec.Ref() == rec.Ref() {
			return Result{}, errors.New("cannot assign a task to itself")
		}
		rel, err := d.attachRecordToTask(ctx, rec, taskRec)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Assigned %s -> %s", rec.Title(), taskRec.Title()), Done: rel}, nil
	}
	if remID := strArg(args, "remove"); remID != "" {
		d.detachRecordFromTask(ctx, rec, domain.Ref{Kind: "task", ID: remID})
		return Result{ActionID: actionID, Message: fmt.Sprintf("Removed %s from task %s", rec.Title(), remID)}, nil
	}
	tasks, err := d.syncRecordTasks(ctx, rec, parseStringListArg(args["tasks"]))
	if err != nil {
		return Result{}, err
	}
	return Result{ActionID: actionID, Message: fmt.Sprintf("Assigned %s to %d task(s)", rec.Title(), len(tasks)), Done: tasks}, nil
}

func (d *Dispatcher) findRecordByIDOrTitle(ctx context.Context, kind, name string) (domain.Record, bool) {
	if rec, err := d.store.Get(ctx, domain.Ref{Kind: kind, ID: name}); err == nil {
		return rec, true
	}
	if all, err := d.store.List(ctx, domain.Query{Kind: kind}); err == nil {
		for _, r := range all {
			if strings.EqualFold(r.Title(), name) || strings.EqualFold(r.ID, name) {
				return r, true
			}
		}
	}
	return domain.Record{}, false
}

func (d *Dispatcher) ensureTaskRecord(ctx context.Context, raw string) (domain.Record, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return domain.Record{}, errors.New("empty task identifier")
	}
	if rec, ok := d.findRecordByIDOrTitle(ctx, "task", name); ok {
		return rec, nil
	}
	res, err := d.Execute(ctx, "task.create", map[string]any{"title": name, "priority": "p2"})
	if err != nil {
		return domain.Record{}, err
	}
	return res.Data.(domain.Record), nil
}

func (d *Dispatcher) recordSupportsProp(ctx context.Context, rec domain.Record, prop string) bool {
	if _, has := rec.Props[prop]; has {
		return true
	}
	if nounRec, err := d.store.Get(ctx, domain.Ref{Kind: "noun", ID: rec.Kind}); err == nil {
		_, ok := nounRec.NounSchema().PropertySpec(prop)
		return ok
	}
	return false
}

func (d *Dispatcher) attachRecordToTask(ctx context.Context, rec, taskRec domain.Record) (domain.Relation, error) {
	if rec.Kind == "pane" {
		if rec.StringProp("taskId") == "" {
			_, _ = d.store.SetProperty(ctx, rec.Ref(), "taskId", taskRec.ID)
		}
		rel, err := d.store.Relate(ctx, rec.Ref(), "works_on", taskRec.Ref(), nil)
		if err == nil {
			for _, pid := range d.projectsOfRecord(ctx, taskRec.Ref()) {
				d.inheritPaneCwdToProject(ctx, rec, domain.Ref{Kind: "project", ID: pid})
			}
		}
		return rel, err
	}
	if rec.Kind == "task" {
		return d.store.Relate(ctx, rec.Ref(), "relates_to", taskRec.Ref(), nil)
	}
	if rec.StringProp("taskId") == "" && d.recordSupportsProp(ctx, rec, "taskId") {
		_, _ = d.store.SetProperty(ctx, rec.Ref(), "taskId", taskRec.ID)
	}
	return d.store.Relate(ctx, taskRec.Ref(), EdgeHasArtifact, rec.Ref(), nil)
}

func taskEdgesForKind(kind string) []string {
	if kind == "task" {
		return append(slices.Clone(taskAssignEdges), "relates_to")
	}
	return taskAssignEdges
}

func (d *Dispatcher) detachRecordFromTask(ctx context.Context, rec domain.Record, taskRef domain.Ref) {
	edges := taskEdgesForKind(rec.Kind)
	d.unrelateBoth(ctx, taskRef, rec.Ref(), edges...)
	if rec.StringProp("taskId") == taskRef.ID {
		nextTaskID := ""
		if rels, err := d.store.Related(ctx, rec.Ref(), ""); err == nil {
			for _, rel := range rels {
				if !slices.Contains(edges, rel.Edge) {
					continue
				}
				if other := otherEnd(rel, rec.Ref()); other.Kind == "task" && other != taskRef && other != rec.Ref() {
					nextTaskID = other.ID
					break
				}
			}
		}
		_, _ = d.store.SetProperty(ctx, rec.Ref(), "taskId", nextTaskID)
	}
}

func (d *Dispatcher) syncRecordTasks(ctx context.Context, rec domain.Record, rawTasks []string) ([]domain.Record, error) {
	seen := map[domain.Ref]bool{}
	var targets []domain.Record
	for _, raw := range rawTasks {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		tk, err := d.ensureTaskRecord(ctx, raw)
		if err != nil {
			return nil, err
		}
		if tk.Ref() != rec.Ref() && !seen[tk.Ref()] {
			seen[tk.Ref()] = true
			targets = append(targets, tk)
		}
	}
	edges := taskEdgesForKind(rec.Kind)
	if existing, err := d.store.Related(ctx, rec.Ref(), ""); err == nil {
		for _, rel := range existing {
			if slices.Contains(edges, rel.Edge) {
				if other := otherEnd(rel, rec.Ref()); other.Kind == "task" && !seen[other] {
					_ = d.store.Unrelate(ctx, rel.From, rel.Edge, rel.To)
				}
			}
		}
	}
	if d.recordSupportsProp(ctx, rec, "taskId") {
		primary := ""
		if len(targets) > 0 {
			primary = targets[0].ID
		}
		if rec.StringProp("taskId") != primary {
			if updated, err := d.store.SetProperty(ctx, rec.Ref(), "taskId", primary); err == nil {
				rec = updated
			}
		}
	}
	for _, tk := range targets {
		if _, err := d.attachRecordToTask(ctx, rec, tk); err != nil {
			return nil, err
		}
	}
	return targets, nil
}

func (d *Dispatcher) syncTaskAssignedItems(ctx context.Context, taskRec domain.Record, want []domain.Ref) error {
	wantSet := make(map[domain.Ref]bool, len(want))
	for _, r := range want {
		wantSet[r] = true
	}
	existing, err := d.store.Related(ctx, taskRec.Ref(), "")
	if err != nil {
		return err
	}
	for _, rel := range existing {
		if !slices.Contains(taskAssignEdges, rel.Edge) && rel.Edge != "taskId" {
			continue
		}
		other := otherEnd(rel, taskRec.Ref())
		if other.Kind == "task" || other.Kind == "project" || wantSet[other] {
			continue
		}
		if otherRec, gerr := d.store.Get(ctx, other); gerr == nil {
			d.detachRecordFromTask(ctx, otherRec, taskRec.Ref())
		} else {
			_ = d.store.Unrelate(ctx, rel.From, rel.Edge, rel.To)
		}
	}
	for _, r := range want {
		if itemRec, gerr := d.store.Get(ctx, r); gerr == nil {
			if _, err := d.attachRecordToTask(ctx, itemRec, taskRec); err != nil {
				return err
			}
		}
	}
	return nil
}

func (d *Dispatcher) syncContextAttachments(ctx context.Context, target domain.Ref, want []domain.Ref) error {
	wantSet := make(map[domain.Ref]bool, len(want))
	for _, r := range want {
		wantSet[r] = true
	}
	existing, err := d.store.Related(ctx, target, "")
	if err != nil {
		return err
	}
	switch target.Kind {
	case "project":
		for _, rel := range existing {
			if other := otherEnd(rel, target); rel.Edge == EdgeInProject && !wantSet[other] {
				_ = d.store.Unrelate(ctx, rel.From, EdgeInProject, rel.To)
				singleproj.ClearIfMatches(ctx, d.store, other, target.ID)
			}
		}
		for _, r := range want {
			if _, err := d.attachPair(ctx, target, r); err != nil {
				return err
			}
		}
	case "task":
		for _, rel := range existing {
			other := otherEnd(rel, target)
			if slices.Contains(taskContextEdges, rel.Edge) && isContextAttachableKind(other.Kind) && !wantSet[other] {
				_ = d.store.Unrelate(ctx, rel.From, rel.Edge, rel.To)
			}
		}
		for _, r := range want {
			if _, err := d.store.Relate(ctx, target, EdgeHasArtifact, r, nil); err != nil {
				return err
			}
		}
	default:
		for _, rel := range existing {
			other := otherEnd(rel, target)
			if ((other.Kind == "project" && rel.Edge == EdgeInProject) || (other.Kind == "task" && slices.Contains(taskContextEdges, rel.Edge))) && !wantSet[other] {
				_ = d.store.Unrelate(ctx, rel.From, rel.Edge, rel.To)
				if other.Kind == "project" {
					singleproj.ClearIfMatches(ctx, d.store, target, other.ID)
				}
			}
		}
		for _, r := range want {
			if _, err := d.attachPair(ctx, target, r); err != nil {
				return err
			}
		}
	}
	return nil
}

func (d *Dispatcher) ensureProjectRecord(ctx context.Context, raw string) (domain.Record, error) {
	name := strings.TrimSpace(strings.TrimLeft(raw, "@"))
	if name == "" {
		return domain.Record{}, errors.New("empty project identifier")
	}
	if rec, ok := d.findRecordByIDOrTitle(ctx, "project", name); ok {
		return rec, nil
	}
	return d.store.Create(ctx, "project", domain.ProjectSlugID(name), map[string]any{"title": name, "icon": "◈", "status": "active"})
}

func (d *Dispatcher) syncRecordProjects(ctx context.Context, rec domain.Record, rawProjects []string) ([]domain.Record, error) {
	seen := map[domain.Ref]bool{}
	var targets []domain.Record
	for _, raw := range rawProjects {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		proj, err := d.ensureProjectRecord(ctx, raw)
		if err != nil {
			return nil, err
		}
		if proj.Ref() != rec.Ref() && !seen[proj.Ref()] {
			seen[proj.Ref()] = true
			targets = append(targets, proj)
		}
	}
	if out, handled, err := singleproj.SyncTargets(ctx, d.store, rec, targets); handled {
		return out, err
	}
	if existing, err := d.store.Related(ctx, rec.Ref(), EdgeInProject); err == nil {
		for _, rel := range existing {
			if other := otherEnd(rel, rec.Ref()); other.Kind == "project" && !seen[other] {
				_ = d.store.Unrelate(ctx, rel.From, EdgeInProject, rel.To)
			}
		}
	}
	for _, proj := range targets {
		if _, err := d.store.Relate(ctx, rec.Ref(), EdgeInProject, proj.Ref(), nil); err != nil {
			return nil, err
		}
		d.onAttachedToProject(ctx, rec.Ref(), proj.Ref())
	}
	return targets, nil
}

func parseStringListArg(raw any) []string  { return singleproj.ParseStringList(raw) }
func parseRefListArg(raw any) []domain.Ref { return singleproj.ParseRefList(raw) }
