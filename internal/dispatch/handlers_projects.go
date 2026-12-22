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
)

const (
	EdgeInProject   = "in_project"
	EdgeHasArtifact = "has_artifact"
)

func (d *Dispatcher) dispatchProjectAction(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	switch actionID {
	case "project.list":
		filters := map[string]string{}
		if st := strArg(args, "status"); st != "" {
			filters["status"] = st
		}
		projects, err := d.store.List(ctx, domain.Query{
			Kind:            "project",
			Filters:         filters,
			SortBy:          "title",
			IncludeArchived: boolArg(args, "includeArchived", false),
		})
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%d project(s)", len(projects)), Data: projects}, nil

	case "project.create":
		title := strings.TrimSpace(strArg(args, "title"))
		if title == "" {
			return Result{}, errors.New("project title is required")
		}
		props := map[string]any{
			"title":  title,
			"icon":   cmp.Or(strings.TrimSpace(strArg(args, "icon")), "◈"),
			"color":  cmp.Or(strings.TrimSpace(strArg(args, "color")), "cyan"),
			"status": cmp.Or(strings.TrimSpace(strArg(args, "status")), "active"),
		}
		if themeID := strings.TrimSpace(strArg(args, "themeId")); themeID != "" {
			props["themeId"] = themeID
		}
		if desc := strings.TrimSpace(strArg(args, "description")); desc != "" {
			props["description"] = desc
		}
		if cwd := strings.TrimSpace(strArg(args, "cwd")); cwd != "" {
			props["cwd"] = cwd
		}
		rec, err := d.store.Create(ctx, "project", "", props)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Created project %s %s", rec.StringProp("icon"), rec.Title()), Data: rec}, nil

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
			rel, err := d.store.Relate(ctx, rec.Ref(), EdgeInProject, proj.Ref(), nil)
			if err != nil {
				return Result{}, err
			}
			return Result{ActionID: actionID, Message: fmt.Sprintf("Assigned %s -> %s", rec.Title(), proj.Title()), Data: rel}, nil
		}
		if remID := strArg(args, "remove"); remID != "" {
			projRef := domain.Ref{Kind: "project", ID: remID}
			_ = d.store.Unrelate(ctx, rec.Ref(), EdgeInProject, projRef)
			_ = d.store.Unrelate(ctx, projRef, EdgeInProject, rec.Ref())
			return Result{ActionID: actionID, Message: fmt.Sprintf("Removed %s from project %s", rec.Title(), remID)}, nil
		}
		rawProjects := parseStringListArg(args["projects"])
		projects, err := d.syncRecordProjects(ctx, rec, rawProjects)
		if err != nil {
			return Result{}, err
		}
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("Assigned %s to %d project(s)", rec.Title(), len(projects)),
			Data:     projects,
		}, nil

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
		kindFilter := strings.TrimSpace(strArg(args, "kind"))
		needle := strings.ToLower(strings.TrimSpace(strArg(args, "search")))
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
			other := rel.To
			if other == projRef {
				other = rel.From
			}
			if seen[other] {
				continue
			}
			seen[other] = true
			if kindFilter != "" && other.Kind != kindFilter {
				continue
			}
			rec, err := d.store.Get(ctx, other)
			if err != nil || rec.BoolProp("archived") {
				continue
			}
			if needle != "" {
				lbl := d.store.LabelPropForKind(ctx, rec.Kind)
				if _, ok := domain.MatchRecord(rec, lbl, needle); !ok {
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
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("%d item(s) in %s", len(out), proj.Title()),
			Data:     out,
		}, nil

	case "context.attach":
		return d.dispatchContextAttach(ctx, actionID, args)
	}
	return Result{}, fmt.Errorf("unknown project action %q", actionID)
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

	// Incremental add/remove support for CLI/MCP convenience.
	if addKind, addID := strArg(args, "addKind"), strArg(args, "addId"); addKind != "" && addID != "" {
		itemRef := domain.Ref{Kind: addKind, ID: addID}
		if _, err := d.store.Get(ctx, itemRef); err != nil {
			return Result{}, err
		}
		rel, err := d.attachPair(ctx, target, itemRef)
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Attached %s <-> %s", itemRef, targetRec.Title()), Data: rel}, nil
	}
	if remKind, remID := strArg(args, "removeKind"), strArg(args, "removeId"); remKind != "" && remID != "" {
		itemRef := domain.Ref{Kind: remKind, ID: remID}
		d.detachPair(ctx, target, itemRef)
		return Result{ActionID: actionID, Message: fmt.Sprintf("Detached %s from %s", itemRef, targetRec.Title())}, nil
	}

	rawRefs := parseRefListArg(args["items"])
	want := make([]domain.Ref, 0, len(rawRefs))
	seen := map[domain.Ref]bool{target: true}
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

	if err := d.syncContextAttachments(ctx, target, want); err != nil {
		return Result{}, err
	}
	return Result{
		ActionID: actionID,
		Message:  fmt.Sprintf("Synced %d linked item(s) on %s", len(want), targetRec.Title()),
		Data:     want,
	}, nil
}

func (d *Dispatcher) attachPair(ctx context.Context, target, item domain.Ref) (domain.Relation, error) {
	switch {
	case target.Kind == "project":
		return d.store.Relate(ctx, item, EdgeInProject, target, nil)
	case item.Kind == "project":
		return d.store.Relate(ctx, target, EdgeInProject, item, nil)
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
	case target.Kind == "project":
		_ = d.store.Unrelate(ctx, item, EdgeInProject, target)
		_ = d.store.Unrelate(ctx, target, EdgeInProject, item)
	case item.Kind == "project":
		_ = d.store.Unrelate(ctx, target, EdgeInProject, item)
		_ = d.store.Unrelate(ctx, item, EdgeInProject, target)
	case target.Kind == "task":
		for _, edge := range []string{EdgeHasArtifact, "references", "tracks", "asks"} {
			_ = d.store.Unrelate(ctx, target, edge, item)
			_ = d.store.Unrelate(ctx, item, edge, target)
		}
	case item.Kind == "task":
		for _, edge := range []string{EdgeHasArtifact, "references", "tracks", "asks"} {
			_ = d.store.Unrelate(ctx, item, edge, target)
			_ = d.store.Unrelate(ctx, target, edge, item)
		}
	default:
		_ = d.store.Unrelate(ctx, target, "references", item)
		_ = d.store.Unrelate(ctx, item, "references", target)
	}
}

func isContextAttachableKind(kind string) bool {
	switch kind {
	case "link", "document", "pr", "snippet", "video", "question", "slack_message":
		return true
	default:
		return false
	}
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
		// Sync all `in_project` items for this project.
		for _, rel := range existing {
			if rel.Edge != EdgeInProject {
				continue
			}
			other := rel.To
			if other == target {
				other = rel.From
			}
			if !wantSet[other] {
				_ = d.store.Unrelate(ctx, rel.From, EdgeInProject, rel.To)
			}
		}
		for _, r := range want {
			if _, err := d.store.Relate(ctx, r, EdgeInProject, target, nil); err != nil {
				return err
			}
		}
		return nil

	case "task":
		// Sync M:N context/artifact relations (`has_artifact`, `references`, `tracks`, `asks`)
		// for context-attachable kinds on this task without touching non-context edges (like panes/lanes/projects).
		artifactEdges := []string{EdgeHasArtifact, "references", "tracks", "asks"}
		for _, rel := range existing {
			if !slices.Contains(artifactEdges, rel.Edge) {
				continue
			}
			other := rel.To
			if other == target {
				other = rel.From
			}
			if !isContextAttachableKind(other.Kind) {
				continue
			}
			if !wantSet[other] {
				_ = d.store.Unrelate(ctx, rel.From, rel.Edge, rel.To)
			}
		}
		for _, r := range want {
			if _, err := d.store.Relate(ctx, target, EdgeHasArtifact, r, nil); err != nil {
				return err
			}
		}
		return nil

	default:
		// Reverse direction: a context/dot item synced onto many Projects AND many Tasks at once!
		artifactEdges := []string{EdgeHasArtifact, "references", "tracks", "asks"}
		for _, rel := range existing {
			other := rel.To
			if other == target {
				other = rel.From
			}
			if other.Kind == "project" && rel.Edge == EdgeInProject && !wantSet[other] {
				_ = d.store.Unrelate(ctx, rel.From, EdgeInProject, rel.To)
			}
			if other.Kind == "task" && slices.Contains(artifactEdges, rel.Edge) && !wantSet[other] {
				_ = d.store.Unrelate(ctx, rel.From, rel.Edge, rel.To)
			}
		}
		for _, r := range want {
			if _, err := d.attachPair(ctx, target, r); err != nil {
				return err
			}
		}
		return nil
	}
}

func (d *Dispatcher) ensureProjectRecord(ctx context.Context, raw string) (domain.Record, error) {
	name := strings.TrimSpace(strings.TrimLeft(raw, "@"))
	if name == "" {
		return domain.Record{}, errors.New("empty project identifier")
	}
	if rec, err := d.store.Get(ctx, domain.Ref{Kind: "project", ID: name}); err == nil {
		return rec, nil
	}
	if all, err := d.store.List(ctx, domain.Query{Kind: "project"}); err == nil {
		for _, p := range all {
			if strings.EqualFold(p.Title(), name) || strings.EqualFold(p.ID, name) {
				return p, nil
			}
		}
	}
	return d.store.Create(ctx, "project", projectSlugID(name), map[string]any{
		"title":  name,
		"icon":   "◈",
		"color":  "cyan",
		"status": "active",
	})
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
		if proj.Ref() == rec.Ref() || seen[proj.Ref()] {
			continue
		}
		seen[proj.Ref()] = true
		targets = append(targets, proj)
	}

	if existing, err := d.store.Related(ctx, rec.Ref(), EdgeInProject); err == nil {
		for _, rel := range existing {
			other := rel.To
			if other == rec.Ref() {
				other = rel.From
			}
			if other.Kind == "project" && !seen[other] {
				_ = d.store.Unrelate(ctx, rel.From, EdgeInProject, rel.To)
			}
		}
	}
	for _, proj := range targets {
		if _, err := d.store.Relate(ctx, rec.Ref(), EdgeInProject, proj.Ref(), nil); err != nil {
			return nil, err
		}
	}
	return targets, nil
}

func parseStringListArg(raw any) []string {
	switch t := raw.(type) {
	case []string:
		out := make([]string, 0, len(t))
		for _, s := range t {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
		return out
	case []any:
		out := make([]string, 0, len(t))
		for _, v := range t {
			if s := strings.TrimSpace(domain.FormatValue(v)); s != "" {
				out = append(out, s)
			}
		}
		return out
	case string:
		if strings.TrimSpace(t) == "" {
			return nil
		}
		parts := strings.Split(t, ",")
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			if s := strings.TrimSpace(p); s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func parseRefListArg(raw any) []domain.Ref {
	items := parseStringListArg(raw)
	out := make([]domain.Ref, 0, len(items))
	for _, s := range items {
		k, id, ok := strings.Cut(s, ":")
		if !ok {
			continue
		}
		k, id = strings.TrimSpace(k), strings.TrimSpace(id)
		if k != "" && id != "" {
			out = append(out, domain.Ref{Kind: k, ID: id})
		}
	}
	return out
}

func projectSlugID(name string) string {
	var b strings.Builder
	b.WriteString("proj-")
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteRune('-')
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "proj" {
		return ""
	}
	return slug
}
