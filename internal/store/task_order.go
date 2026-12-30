package store

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// TaskOrderRanks loads all non-archived checklists and builds the in-memory
// sibling rank map from their `itemOrder` lists.
func (s *Store) TaskOrderRanks(ctx context.Context) map[string]int {
	if s == nil {
		return nil
	}
	checklists, err := s.List(ctx, domain.Query{Kind: "checklist", Limit: 500})
	if err != nil || len(checklists) == 0 {
		return nil
	}
	return domain.TaskOrderRanks(checklists)
}

// ChecklistItemOrder returns the persisted itemOrder slice for listID.
func (s *Store) ChecklistItemOrder(ctx context.Context, listID string) []string {
	if s == nil {
		return nil
	}
	listID = cmp.Or(strings.TrimSpace(listID), domain.DefaultTasksChecklistID)
	cl, err := s.Get(ctx, domain.Ref{Kind: "checklist", ID: listID})
	if err != nil {
		return nil
	}
	return domain.ChecklistItemOrder(cl)
}

// SaveChecklistItemOrder persists the flat DFS pre-order task ID list onto the
// owning checklist record so task records carry no persisted `order` property.
func (s *Store) SaveChecklistItemOrder(ctx context.Context, listID string, orderIDs []string) error {
	if s == nil {
		return nil
	}
	listID = cmp.Or(strings.TrimSpace(listID), domain.DefaultTasksChecklistID)
	ref := domain.Ref{Kind: "checklist", ID: listID}
	cl, err := s.Get(ctx, ref)
	if err != nil {
		if listID != domain.DefaultTasksChecklistID {
			return err
		}
		_, cerr := s.Create(ctx, "checklist", listID, map[string]any{
			"title":     "Tasks",
			"isDefault": true,
			"pinned":    true,
			"itemOrder": orderIDs,
		})
		return cerr
	}
	if slices.Equal(domain.ChecklistItemOrder(cl), orderIDs) {
		return nil
	}
	_, err = s.SetProperty(ctx, ref, "itemOrder", orderIDs)
	return err
}

// stripTaskOrderPropFromDB removes the legacy `"order"` key from every task's
// props_json in SQLite so old tasks no longer expose `order` as a property.
func (s *Store) stripTaskOrderPropFromDB(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	db, err := s.openDBLocked()
	if err != nil {
		return err
	}
	res, err := db.ExecContext(ctx, `UPDATE records SET props_json = json_remove(props_json, '$.order') WHERE kind = 'task' AND json_extract(props_json, '$.order') IS NOT NULL`)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		s.moveEpochBlindLocked()
	}
	return nil
}

// migrateTaskOrderOutOfProps runs once per database to:
//  1. Remove the legacy `order` property spec from `noun:task`.
//  2. Preserve any existing explicit legacy task order into each checklist's `itemOrder`
//     (computed via a proper tree walk so parents always precede children).
//  3. Strip `"order"` from all existing `task` records' props_json.
func migrateTaskOrderOutOfProps(ctx context.Context, s *Store) error {
	_, err := ApplySeedBatchOnce(Automatic(ctx), s, "task-order-to-list-v1", "Move Task Order Out of Task Props", "1", func() (int, error) {
		autoCtx := Automatic(ctx)
		changed := 0

		// 1. Remove `order` property spec from `noun:task`.
		if taskNoun, err := s.Get(autoCtx, domain.Ref{Kind: "noun", ID: "task"}); err == nil {
			if rawProps, ok := taskNoun.Props["properties"].([]any); ok {
				filtered := make([]any, 0, len(rawProps))
				removed := false
				for _, item := range rawProps {
					if m, ok := item.(map[string]any); ok && strings.TrimSpace(domain.FormatValue(m["name"])) == "order" {
						removed = true
						continue
					}
					filtered = append(filtered, item)
				}
				if removed {
					if _, perr := s.Patch(autoCtx, taskNoun.Ref(), map[string]any{"properties": filtered}); perr != nil {
						return changed, perr
					}
					changed++
				}
			}
		}

		// 2. Preserve legacy non-zero order per checklist into `checklist.itemOrder`.
		tasks, err := s.List(autoCtx, domain.Query{Kind: "task", Limit: 10000})
		if err != nil {
			return changed, err
		}
		byList := map[string][]domain.Record{}
		hasLegacyOrder := map[string]bool{}
		for _, t := range tasks {
			if t.BoolProp("archived") {
				continue
			}
			cid := domain.TaskChecklistID(t)
			byList[cid] = append(byList[cid], t)
			if t.IntProp("order") != 0 {
				hasLegacyOrder[cid] = true
			}
		}
		for cid, listTasks := range byList {
			if !hasLegacyOrder[cid] || len(listTasks) <= 1 {
				continue
			}
			if len(s.ChecklistItemOrder(autoCtx, cid)) > 0 {
				continue
			}
			// Build legacy rank map per parent using legacy IntProp("order") then CreatedAt ASC.
			legacyIDs := legacyOrderedTaskIDs(listTasks)
			if err := s.SaveChecklistItemOrder(autoCtx, cid, legacyIDs); err == nil {
				changed++
			}
		}

		// 3. Strip `"order"` from all existing task records' props_json.
		if err := s.stripTaskOrderPropFromDB(autoCtx); err != nil {
			return changed, err
		}
		return changed, nil
	})
	return err
}

func legacyOrderedTaskIDs(tasks []domain.Record) []string {
	byID := make(map[string]domain.Record, len(tasks))
	for _, t := range tasks {
		byID[t.ID] = t
	}
	lessLegacy := func(a, b domain.Record) int {
		oa, ob := a.IntProp("order"), b.IntProp("order")
		if oa != ob {
			if oa == 0 {
				return 1
			}
			if ob == 0 {
				return -1
			}
			return cmp.Compare(oa, ob)
		}
		if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	}
	var roots []domain.Record
	kids := map[string][]domain.Record{}
	for _, t := range tasks {
		pid := strings.TrimSpace(t.StringProp("parentId"))
		if pid != "" && pid != t.ID {
			if _, ok := byID[pid]; ok {
				kids[pid] = append(kids[pid], t)
				continue
			}
		}
		roots = append(roots, t)
	}
	slices.SortStableFunc(roots, lessLegacy)
	out := make([]string, 0, len(tasks))
	visited := make(map[string]bool, len(tasks))
	var walk func(r domain.Record)
	walk = func(r domain.Record) {
		if visited[r.ID] {
			return
		}
		visited[r.ID] = true
		out = append(out, r.ID)
		ch := kids[r.ID]
		slices.SortStableFunc(ch, lessLegacy)
		for _, k := range ch {
			walk(k)
		}
	}
	for _, r := range roots {
		walk(r)
	}
	return out
}
