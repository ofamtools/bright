package store

import (
	"context"
	"encoding/json"
	"maps"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
)

// Change is one saved change of a record that was not taken back.
type Change struct {
	Seq           int64
	Before, After domain.Record
}

// ChangesOf are the last changes of a record that still stand, the newest first.
// Compact diff events are reconstructed backward from the current record state so
// callers always observe full Before/After property maps regardless of storage format.
func (s *Store) ChangesOf(ctx context.Context, ref domain.Ref, limit int) ([]Change, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	db, err := s.openDBLocked()
	if err != nil {
		return nil, err
	}
	undone, err := loadUndoneSeqsForRefLocked(ctx, db, ref)
	if err != nil {
		return nil, err
	}
	var state map[string]any
	if cur, gerr := s.getLocked(ctx, ref); gerr == nil {
		state = maps.Clone(cur.Props)
	}
	rows, err := db.QueryContext(ctx, `SELECT seq, payload_json FROM events WHERE ref_kind = ? AND ref_id = ? AND kind = 'record.updated' ORDER BY seq DESC LIMIT ?`, ref.Kind, ref.ID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Change
	for rows.Next() {
		var c Change
		var raw string
		if err := rows.Scan(&c.Seq, &raw); err != nil {
			return nil, err
		}
		var payload map[string]any
		if undone[c.Seq] || json.Unmarshal([]byte(raw), &payload) != nil {
			continue
		}
		var okB, okA bool
		c.Before, okB = decodeEventRecord(payload["before"])
		c.After, okA = decodeEventRecord(payload["after"])
		if !okB || !okA {
			continue
		}
		if domain.Truthy(payload["compact"]) && state != nil {
			afterProps := maps.Clone(state)
			for k, v := range c.After.Props {
				afterProps[k] = v
			}
			for k := range c.Before.Props {
				if _, kept := c.After.Props[k]; !kept {
					delete(afterProps, k)
				}
			}
			beforeProps := maps.Clone(afterProps)
			for k := range c.After.Props {
				if oldVal, had := c.Before.Props[k]; had {
					beforeProps[k] = oldVal
				} else {
					delete(beforeProps, k)
				}
			}
			for k, oldVal := range c.Before.Props {
				beforeProps[k] = oldVal
			}
			c.After.Props = afterProps
			c.Before.Props = beforeProps
			state = beforeProps
		} else {
			state = maps.Clone(c.Before.Props)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// TakeBack writes what a record becomes when one of its changes is taken back. The history then
// has that change as taken back, so u does not come to it again.
func (s *Store) TakeBack(ctx context.Context, ref domain.Ref, seq int64, props map[string]any) error {
	rec, err := s.Get(ctx, ref)
	if err != nil {
		return err
	}
	for name, value := range props {
		if value == nil {
			delete(rec.Props, name)
		} else {
			rec.Props[name] = value
		}
	}
	return s.applyUndoRestoreRecord(ctx, seq, rec, nil)
}

// numbersNameThePlace updates the saved keys g 1 to g 9 and alt+1 to alt+9 of an older database:
// they named a page by its old number, and now mean the page that shows the number. A key that
// the user changed stays.
func numbersNameThePlace(ctx context.Context, s *Store) error {
	for _, b := range catalog.BuiltinBindings() {
		place, ok := b.Args["place"].(string)
		if !ok || b.Action != "ui.page.place" {
			continue
		}
		rec, err := s.Get(ctx, domain.Ref{Kind: "binding", ID: b.ID})
		if err != nil || !rec.BoolProp("builtin") || rec.StringProp("action") != "ui.page.goto" {
			continue
		}
		args, ok := rec.Props["args"].(map[string]any)
		if ok && len(args) == 1 && domain.FormatValue(args["page"]) == place {
			if err := lockedOut(s.NoteOn(ctx, rec.Ref(), map[string]any{"action": b.Action, "args": b.Args})); err != nil {
				return err
			}
		}
	}
	return nil
}

func pageOrderSettings() map[string]map[string]any {
	return map[string]map[string]any{
		domain.PageOwnOrderSetting: {
			"title": "Your Own Order of the Pages", "value": true, "valueType": "bool", "category": "navigation",
			"description": "In the list of pages (g \\) J and K move a page, N makes a group, - hides and + shows what is hidden. Off: the fixed order and the fixed numbers of Bright. What you had moved is kept for when it is on again.",
		},
		domain.PageOrderSetting: {
			"title": "Order of the Pages", "value": "", "valueType": "text", "category": "navigation",
			"description": "One line for each row of the list: tasks, page:roadmap, = Daily for a group, = for a line, - focus for a hidden page. = new and = pinned are the groups of Bright; a name after it is what they are called. Empty: Bright's own order. A line with a name that Bright does not know stays and is not shown.",
		},
		domain.PageNumbersSetting: {
			"title": "Numbers of the Pages", "value": domain.NumberOfPlace, "valueType": "enum", "category": "navigation",
			"options":     []string{domain.NumberOfPlace, domain.NumberOfPage},
			"description": "place: g 1 is the top page that you see, g 2 the next one. page: Focus is always 1 and Tasks always 4, wherever they stand.",
		},
		domain.PageGroupsClosedSetting: {
			"title": "Closed Groups of Pages", "value": "", "valueType": "text", "category": "navigation",
			"description": "The groups of the list of pages that are closed, one on each line: new, pinned, or = and the name of yours. space on a group changes it.",
		},
		domain.PagesOpenedSetting: {
			"title": "New Pages of Bright That You Opened", "value": "", "valueType": "text", "category": "navigation",
			"description": "A page that a release adds to the list has the sign ● until it stands here. Bright adds it when you open the page.",
		},
	}
}
