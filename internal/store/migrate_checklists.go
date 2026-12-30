package store

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

const (
	propMigratedToTaskID          = "migratedToTaskId"
	propMigratedFromChecklistItem = "migratedFromChecklistItem"
)

// migrateChecklistItems losslessly converts legacy checklist_item records into first-class
// task records while preserving parent trees, order, custom states, tags, flags, timestamps,
// and relations. Idempotent across repeated startups and crash-safe via dual stamps
// (`migratedToTaskId` on source checklist_item, `migratedFromChecklistItem` on target task).
func migrateChecklistItems(ctx context.Context, s *Store) error {
	items, err := s.List(ctx, domain.Query{Kind: "checklist_item", IncludeArchived: true})
	if err != nil || len(items) == 0 {
		return err
	}

	var pending []domain.Record
	itemToTask := make(map[string]string, len(items))
	for _, it := range items {
		if tid := strings.TrimSpace(it.StringProp(propMigratedToTaskID)); tid != "" {
			itemToTask[it.ID] = tid
		} else {
			pending = append(pending, it)
		}
	}
	if len(pending) == 0 {
		return nil
	}

	// Scan existing tasks once so an interrupted prior migration never creates duplicates.
	existingTasks, err := s.List(ctx, domain.Query{Kind: "task", IncludeArchived: true})
	if err != nil {
		return err
	}
	existingBySource := make(map[string]string)
	for _, tk := range existingTasks {
		if src := strings.TrimSpace(tk.StringProp(propMigratedFromChecklistItem)); src != "" {
			existingBySource[src] = tk.ID
			if _, ok := itemToTask[src]; !ok {
				itemToTask[src] = tk.ID
			}
		}
	}

	slices.SortStableFunc(pending, func(a, b domain.Record) int {
		return cmp.Or(
			cmp.Compare(a.IntProp("order"), b.IntProp("order")),
			a.CreatedAt.Compare(b.CreatedAt),
			cmp.Compare(a.ID, b.ID),
		)
	})

	autoCtx := Automatic(ctx)
	var newlyMigrated []domain.Record
	var failed error

	// Pass 1: create (or recover) one task per unmigrated checklist_item and stamp source.
	for _, it := range pending {
		taskID := existingBySource[it.ID]
		if taskID == "" {
			created, cerr := s.Create(autoCtx, "task", "", migratedTaskProps(it))
			if cerr != nil {
				if lockedOut(cerr) != nil {
					return cerr
				}
				failed = errors.Join(failed, fmt.Errorf("migrate %s: %w", it.Ref(), cerr))
				continue
			}
			taskID = created.ID
			s.preserveMigratedTimestamps(autoCtx, created.Ref(), sourceTime(it, "createdAt", it.CreatedAt), sourceTime(it, "updatedAt", it.UpdatedAt))
		}
		itemToTask[it.ID] = taskID
		stamp := map[string]any{propMigratedToTaskID: taskID}
		if !it.UpdatedAt.IsZero() {
			stamp["updatedAt"] = it.UpdatedAt.UTC().Format(time.RFC3339Nano)
		}
		if _, perr := s.Patch(autoCtx, it.Ref(), stamp); perr != nil {
			if lockedOut(perr) != nil {
				return perr
			}
			failed = errors.Join(failed, fmt.Errorf("stamp %s: %w", it.Ref(), perr))
		}
		newlyMigrated = append(newlyMigrated, it)
	}

	// Pass 2: remap parentId from old checklist_item IDs to the new task IDs.
	for _, it := range newlyMigrated {
		taskID := itemToTask[it.ID]
		oldParent := strings.TrimSpace(it.StringProp("parentId"))
		if taskID == "" || oldParent == "" {
			continue
		}
		newParent := itemToTask[oldParent]
		if newParent == "" || newParent == taskID {
			continue
		}
		patch := map[string]any{"parentId": newParent}
		if !it.UpdatedAt.IsZero() {
			patch["updatedAt"] = it.UpdatedAt.UTC().Format(time.RFC3339Nano)
		}
		if _, perr := s.Patch(autoCtx, domain.Ref{Kind: "task", ID: taskID}, patch); perr != nil {
			if lockedOut(perr) != nil {
				return perr
			}
			failed = errors.Join(failed, fmt.Errorf("remap parent for task:%s: %w", taskID, perr))
		} else {
			s.preserveMigratedTimestamps(autoCtx, domain.Ref{Kind: "task", ID: taskID}, sourceTime(it, "createdAt", it.CreatedAt), sourceTime(it, "updatedAt", it.UpdatedAt))
		}
	}

	// Pass 3: re-point all incoming and outgoing relations onto the new task refs.
	byList := map[string][]string{}
	for _, it := range newlyMigrated {
		taskID := itemToTask[it.ID]
		if taskID == "" {
			continue
		}
		if cid := strings.TrimSpace(it.StringProp("checklistId")); cid != "" {
			byList[cid] = append(byList[cid], taskID)
		}
		if rerr := migrateChecklistItemRelations(autoCtx, s, it, domain.Ref{Kind: "task", ID: taskID}, itemToTask); rerr != nil {
			if lockedOut(rerr) != nil {
				return rerr
			}
			failed = errors.Join(failed, rerr)
		}
	}
	// Pass 4: preserve legacy item ordering on each checklist's `itemOrder` list (no `order` prop on tasks).
	for cid, ids := range byList {
		if len(ids) == 0 {
			continue
		}
		existing := s.ChecklistItemOrder(autoCtx, cid)
		combined := slices.Clone(existing)
		for _, id := range ids {
			if !slices.Contains(combined, id) {
				combined = append(combined, id)
			}
		}
		if err := s.SaveChecklistItemOrder(autoCtx, cid, combined); err != nil && lockedOut(err) != nil {
			return err
		}
	}

	return failed
}

func migratedTaskProps(it domain.Record) map[string]any {
	title := it.StringProp("title")
	body := it.StringProp("body")
	state := cmp.Or(strings.TrimSpace(it.StringProp("state")), "open")
	props := map[string]any{
		"title":                       title,
		"body":                        body,
		"status":                      state,
		"level":                       max(1, it.IntProp("level")),
		"starred":                     it.BoolProp("starred"),
		propMigratedFromChecklistItem: it.ID,
	}
	if so, exists := it.Props["sortOrder"]; exists {
		props["sortOrder"] = so
	}
	if cid := strings.TrimSpace(it.StringProp("checklistId")); cid != "" {
		props["checklistId"] = cid
	}
	if pid := strings.TrimSpace(it.StringProp("projectId")); pid != "" {
		props["projectId"] = pid
	}
	if tags := it.Tags(); len(tags) > 0 {
		props["tags"] = tags
	}
	if it.BoolProp("pinned") {
		props["pinned"] = true
	}
	if it.BoolProp("archived") {
		props["archived"] = true
		if at := strings.TrimSpace(it.StringProp("archivedAt")); at != "" {
			props["archivedAt"] = at
		}
	}
	if strings.TrimSpace(title) == "" && strings.TrimSpace(body) == "" {
		props["spacer"] = true
	}
	if !it.CreatedAt.IsZero() {
		props["createdAt"] = it.CreatedAt.UTC().Format(time.RFC3339Nano)
	}
	if !it.UpdatedAt.IsZero() {
		props["updatedAt"] = it.UpdatedAt.UTC().Format(time.RFC3339Nano)
	}
	return props
}

func sourceTime(rec domain.Record, prop string, fallback time.Time) time.Time {
	if raw := strings.TrimSpace(rec.StringProp(prop)); raw != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, raw); err == nil {
			return parsed
		}
	}
	return fallback
}

func (s *Store) preserveMigratedTimestamps(ctx context.Context, ref domain.Ref, createdAt, updatedAt time.Time) {
	if createdAt.IsZero() && updatedAt.IsZero() {
		return
	}
	cStr := createdAt.UTC().Format(time.RFC3339Nano)
	uStr := updatedAt.UTC().Format(time.RFC3339Nano)
	if createdAt.IsZero() {
		cStr = uStr
	}
	if updatedAt.IsZero() {
		uStr = cStr
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.moveEpochLocked(wrote(ref)) // or the memory keeps the old times
	_, _ = s.db.ExecContext(ctx, `UPDATE records SET created_at = ?, updated_at = ? WHERE kind = ? AND id = ?`, cStr, uStr, ref.Kind, ref.ID)
}

func migrateChecklistItemRelations(ctx context.Context, s *Store, it domain.Record, target domain.Ref, itemToTask map[string]string) error {
	srcRels, err := s.Related(ctx, it.Ref(), "")
	if err != nil {
		return fmt.Errorf("read relations of %s: %w", it.Ref(), err)
	}
	dstRels, err := s.Related(ctx, target, "")
	if err != nil {
		return fmt.Errorf("read relations of %s: %w", target, err)
	}
	type relKey struct {
		from domain.Ref
		edge string
		to   domain.Ref
	}
	have := make(map[relKey]bool, len(dstRels))
	for _, r := range dstRels {
		have[relKey{from: r.From, edge: r.Edge, to: r.To}] = true
	}
	addRel := func(from domain.Ref, edge string, to domain.Ref, meta map[string]any) error {
		if from == to || from.IsZero() || to.IsZero() || strings.TrimSpace(edge) == "" {
			return nil
		}
		k := relKey{from: from, edge: edge, to: to}
		if have[k] {
			return nil
		}
		if _, rerr := s.Relate(ctx, from, edge, to, meta); rerr != nil {
			return fmt.Errorf("migrate relation %s -[%s]-> %s: %w", from, edge, to, rerr)
		}
		have[k] = true
		return nil
	}
	remapRef := func(ref domain.Ref) domain.Ref {
		if ref.Kind == "checklist_item" {
			if tid := itemToTask[ref.ID]; tid != "" {
				return domain.Ref{Kind: "task", ID: tid}
			}
		}
		return ref
	}

	var failed error
	for _, r := range srcRels {
		from, to := remapRef(r.From), remapRef(r.To)
		if rerr := addRel(from, r.Edge, to, r.Meta); rerr != nil {
			if lockedOut(rerr) != nil {
				return rerr
			}
			failed = errors.Join(failed, rerr)
		}
	}
	if cid := strings.TrimSpace(it.StringProp("checklistId")); cid != "" {
		if rerr := addRel(target, "in_checklist", domain.Ref{Kind: "checklist", ID: cid}, nil); rerr != nil {
			if lockedOut(rerr) != nil {
				return rerr
			}
			failed = errors.Join(failed, rerr)
		}
	}
	if pid := strings.TrimSpace(it.StringProp("projectId")); pid != "" {
		if rerr := addRel(target, "in_project", domain.Ref{Kind: "project", ID: pid}, nil); rerr != nil {
			if lockedOut(rerr) != nil {
				return rerr
			}
			failed = errors.Join(failed, rerr)
		}
	}
	if oldParent := strings.TrimSpace(it.StringProp("parentId")); oldParent != "" {
		if newParent := itemToTask[oldParent]; newParent != "" && newParent != target.ID {
			if rerr := addRel(target, "child_of", domain.Ref{Kind: "task", ID: newParent}, nil); rerr != nil {
				if lockedOut(rerr) != nil {
					return rerr
				}
				failed = errors.Join(failed, rerr)
			}
		}
	}
	return failed
}
