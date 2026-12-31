package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// withUndoTree fixes the cursor and all node reads to one SQLite snapshot.
// A missing state row is a legacy database. Release the read before rebuilding it.
func (s *Store) withUndoTree(ctx context.Context, read func(querier, string, string) error) error {
	db, done, err := s.beginRead(ctx)
	if err != nil {
		return err
	}
	var cur, root string
	err = readUndoState(ctx, db, &cur, &root)
	if err == nil {
		defer done()
		return read(db, cur, root)
	}
	done()
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err := s.bootstrapUndoTree(ctx); err != nil {
		return err
	}
	db, done, err = s.beginRead(ctx)
	if err != nil {
		return err
	}
	defer done()
	if err := readUndoState(ctx, db, &cur, &root); err != nil {
		return err
	}
	return read(db, cur, root)
}

func (s *Store) bootstrapUndoTree(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	db, err := s.openDBLocked()
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := s.ensureUndoTreeTx(ctx, tx, 0); err != nil {
		return err
	}
	if err := enforceUndoCapTx(ctx, tx); err != nil {
		return err
	}
	return s.commitLocked(tx)
}

func readUndoState(ctx context.Context, db querier, cur, root *string) error {
	return db.QueryRowContext(ctx, `SELECT current_node_id, root_active_child_id FROM undo_state WHERE id=1`).Scan(cur, root)
}

const undoSelect = `SELECT id, parent_id, active_child_id, event_seq, batch_id, kind, ref_kind, ref_id, summary, origin, origin_detail, created_at FROM undo_nodes `

func scanUndoNode(row interface{ Scan(...any) error }) (domain.UndoNode, error) {
	var r domain.UndoNode
	var ts string
	err := row.Scan(&r.ID, &r.ParentID, &r.ActiveChildID, &r.Seq, &r.BatchID, &r.Kind, &r.Ref.Kind, &r.Ref.ID, &r.Summary, &r.Origin, &r.OriginDetail, &ts)
	r.CreatedAt, _ = time.Parse(time.RFC3339Nano, ts)
	return r, err
}

func readUndoNode(ctx context.Context, db querier, id string) (domain.UndoNode, error) {
	return scanUndoNode(db.QueryRowContext(ctx, undoSelect+`WHERE id=?`, id))
}

func readUndoNodes(ctx context.Context, db querier, limit int) ([]domain.UndoNode, error) {
	rows, err := db.QueryContext(ctx, undoSelect+`ORDER BY event_seq DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var nodes []domain.UndoNode
	for rows.Next() {
		n, err := scanUndoNode(rows)
		if err != nil {
			return nil, err
		}
		nodes = append(nodes, n)
	}
	slices.Reverse(nodes)
	return nodes, rows.Err()
}

// readUndoTree is for edits that need all parent links.
func readUndoTree(ctx context.Context, db querier) (at, root string, nodes []domain.UndoNode, err error) {
	if err = readUndoState(ctx, db, &at, &root); err == nil {
		nodes, err = readUndoNodes(ctx, db, -1)
	}
	return
}

func (s *Store) loadUndoStateAndNodes(ctx context.Context) (string, map[string]domain.UndoNode, error) {
	var current string
	var byID map[string]domain.UndoNode
	err := s.withUndoTree(ctx, func(db querier, cur, root string) error {
		nodes, err := readUndoNodes(ctx, db, -1)
		current = cur
		byID = make(map[string]domain.UndoNode, len(nodes))
		for _, n := range nodes {
			byID[n.ID] = n
		}
		return err
	})
	return current, byID, err
}

// Only the total describes the entire tree. Links and distances are relative
// to the visible forest, including an older current node when necessary.
func readUndoTreeRecent(ctx context.Context, db querier, limit int, cur, root string) (domain.UndoTreeSnapshot, error) {
	nodes, err := readUndoNodes(ctx, db, limit)
	if err != nil {
		return domain.UndoTreeSnapshot{}, err
	}
	total := len(nodes)
	if total == limit {
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM undo_nodes`).Scan(&total); err != nil {
			return domain.UndoTreeSnapshot{}, err
		}
	}
	present := make(map[string]bool, len(nodes))
	for _, n := range nodes {
		present[n.ID] = true
	}
	if cur != "" && !present[cur] {
		n, err := readUndoNode(ctx, db, cur)
		if err != nil {
			return domain.UndoTreeSnapshot{}, err
		}
		nodes = slices.Insert(nodes, 0, n)
		present[cur] = true
	}
	if !present[root] {
		root = ""
	}
	for i, n := range nodes {
		if !present[n.ParentID] {
			nodes[i].ParentID = ""
		}
		if !present[n.ActiveChildID] {
			nodes[i].ActiveChildID = ""
		}
	}
	tree := domain.FinalizeUndoTree(cur, root, nodes)
	tree.Total = total
	return tree, nil
}

// Follow the active link by primary key. When none is selected, the parent
// index gives the newest child without listing the other branches.
func (s *Store) nextUndoStep(ctx context.Context, undo bool) (domain.UndoNode, error) {
	var next domain.UndoNode
	err := s.withUndoTree(ctx, func(db querier, cur, root string) error {
		want := root
		if cur != "" {
			n, err := readUndoNode(ctx, db, cur)
			if err != nil {
				return err
			}
			if undo {
				next = n
				return nil
			}
			want = n.ActiveChildID
		} else if undo {
			return nil
		}
		if want != "" {
			n, err := readUndoNode(ctx, db, want)
			if err == nil && n.ParentID == cur {
				next = n
				return nil
			}
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		n, err := scanUndoNode(db.QueryRowContext(ctx, undoSelect+`WHERE parent_id=? ORDER BY event_seq DESC LIMIT 1`, cur))
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		next = n
		return err
	})
	return next, err
}

// nextMatchingUndoStep walks the active ancestor chain from current_node_id toward root
// and returns the nearest ancestor satisfying match. isTip reports whether that node is
// current_node_id itself; hasOther reports whether any non-matching nodes sit on the chain.
func (s *Store) nextMatchingUndoStep(ctx context.Context, match func(domain.UndoNode) bool) (target domain.UndoNode, isTip bool, hasOther bool, err error) {
	err = s.withUndoTree(ctx, func(db querier, cur, _ string) error {
		seen := map[string]bool{}
		for id := cur; id != "" && !seen[id]; {
			seen[id] = true
			n, rerr := readUndoNode(ctx, db, id)
			if errors.Is(rerr, sql.ErrNoRows) {
				return nil
			}
			if rerr != nil {
				return rerr
			}
			if match(n) {
				target = n
				isTip = (n.ID == cur)
				return nil
			}
			hasOther = true
			id = n.ParentID
		}
		return nil
	})
	return target, isTip, hasOther, err
}
