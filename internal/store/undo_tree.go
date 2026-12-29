package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

const undoTreeSchema = `
CREATE TABLE IF NOT EXISTS undo_nodes (
	id TEXT PRIMARY KEY, parent_id TEXT NOT NULL DEFAULT '', active_child_id TEXT NOT NULL DEFAULT '',
	event_seq INTEGER NOT NULL DEFAULT 0, batch_id TEXT NOT NULL DEFAULT '', kind TEXT NOT NULL,
	ref_kind TEXT NOT NULL DEFAULT '', ref_id TEXT NOT NULL DEFAULT '',
	summary TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_undo_nodes_parent ON undo_nodes(parent_id, event_seq);
CREATE INDEX IF NOT EXISTS idx_undo_nodes_batch ON undo_nodes(batch_id) WHERE batch_id != '';
CREATE TABLE IF NOT EXISTS undo_state (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	current_node_id TEXT NOT NULL DEFAULT '', root_active_child_id TEXT NOT NULL DEFAULT ''
);
`

type skipUndoTreeKey struct{}

func withSkipUndoTree(ctx context.Context) context.Context {
	return context.WithValue(ctx, skipUndoTreeKey{}, true)
}

type undoRow struct {
	id, parentID, activeChildID, batchID, kind, refKind, refID, summary string
	seq                                                                 int64
	createdAt                                                           time.Time
}

func summarizeUndoEvent(ev domain.Event) string {
	switch ev.Kind {
	case "record.created":
		if after, ok := decodeEventRecord(ev.Payload["after"]); ok && after.Title() != "" {
			return fmt.Sprintf("Created %s: %s", after.Kind, after.Title())
		}
		return "Created " + ev.Ref.Kind
	case "record.deleted":
		if before, ok := decodeEventRecord(ev.Payload["before"]); ok && before.Title() != "" {
			return fmt.Sprintf("Deleted %s: %s", before.Kind, before.Title())
		}
		return "Deleted " + ev.Ref.Kind
	case "record.updated":
		before, okB := decodeEventRecord(ev.Payload["before"])
		after, okA := decodeEventRecord(ev.Payload["after"])
		if okB && okA {
			if changes := diffRecords(before, after); len(changes) > 0 {
				return changeSetSummary(ev.Kind, after.Ref(), changes)
			}
			if after.Title() != "" {
				return fmt.Sprintf("Updated %s: %s", after.Kind, after.Title())
			}
		}
		return "Updated " + ev.Ref.Kind
	}
	return ev.Kind
}

func scanEventRows(rows *sql.Rows) ([]domain.Event, error) {
	defer rows.Close()
	var out []domain.Event
	for rows.Next() {
		var seq int64
		var tsStr, kind, rk, ri, raw string
		if err := rows.Scan(&seq, &tsStr, &kind, &rk, &ri, &raw); err != nil {
			return nil, err
		}
		ts, _ := time.Parse(time.RFC3339Nano, tsStr)
		payload := map[string]any{}
		_ = json.Unmarshal([]byte(raw), &payload)
		out = append(out, domain.Event{Seq: seq, Timestamp: ts, Kind: kind, Ref: domain.Ref{Kind: rk, ID: ri}, Payload: payload})
	}
	return out, rows.Err()
}

func (s *Store) ensureUndoTreeTx(ctx context.Context, tx *sql.Tx, beforeSeq int64) error {
	var has int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM undo_state WHERE id=1`).Scan(&has); err != nil || has > 0 {
		return err
	}
	q, args := `SELECT seq, ts, kind, ref_kind, ref_id, payload_json FROM events WHERE kind IN ('record.created','record.updated','record.deleted','record.undone')`, []any(nil)
	if beforeSeq > 0 {
		q, args = q+` AND seq < ?`, []any{beforeSeq}
	}
	rows, err := tx.QueryContext(ctx, q+` ORDER BY seq ASC`, args...)
	if err != nil {
		return err
	}
	all, err := scanEventRows(rows)
	if err != nil {
		return err
	}
	undone, byBatch := map[int64]bool{}, map[string]int{}
	type bootNode struct {
		row    undoRow
		undone bool
		count  int
	}
	var chain []bootNode
	for _, ev := range all {
		if ev.Kind == "record.undone" {
			if u, ok := parseUndoneSeq(ev.Payload["undoneSeq"]); ok {
				undone[u] = true
			}
			continue
		}
		if IsAutomatic(ev) || isBackgroundNoiseEvent(ev) {
			continue
		}
		bid, _ := ev.Payload["batchId"].(string)
		if bid != "" {
			if idx, ok := byBatch[bid]; ok {
				chain[idx].row.seq, chain[idx].count = ev.Seq, chain[idx].count+1
				chain[idx].row.summary = fmt.Sprintf("Batch %s (%d records)", ev.Ref.Kind, chain[idx].count)
				chain[idx].undone = chain[idx].undone || undone[ev.Seq]
				continue
			}
		}
		n := bootNode{
			row: undoRow{
				id: fmt.Sprintf("un-%d", ev.Seq), seq: ev.Seq, batchID: bid, kind: ev.Kind,
				refKind: ev.Ref.Kind, refID: ev.Ref.ID, summary: summarizeUndoEvent(ev), createdAt: ev.Timestamp,
			},
			undone: undone[ev.Seq], count: 1,
		}
		if bid != "" {
			n.row.kind, byBatch[bid] = "batch", len(chain)
		}
		chain = append(chain, n)
	}
	parentID, currentID, rootActive := "", "", ""
	for i := range chain {
		chain[i].row.parentID = parentID
		if i+1 < len(chain) {
			chain[i].row.activeChildID = chain[i+1].row.id
		}
		if i == 0 {
			rootActive = chain[i].row.id
		}
		if !chain[i].undone {
			currentID = chain[i].row.id
		}
		r := chain[i].row
		if _, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO undo_nodes(id, parent_id, active_child_id, event_seq, batch_id, kind, ref_kind, ref_id, summary, created_at) VALUES(?,?,?,?,?,?,?,?,?,?)`,
			r.id, r.parentID, r.activeChildID, r.seq, r.batchID, r.kind, r.refKind, r.refID, r.summary, r.createdAt.UTC().Format(time.RFC3339Nano),
		); err != nil {
			return err
		}
		parentID = r.id
	}
	_, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO undo_state(id, current_node_id, root_active_child_id) VALUES(1,?,?)`, currentID, rootActive)
	return err
}

func (s *Store) recordUndoEventTx(ctx context.Context, tx *sql.Tx, ev domain.Event) error {
	if ctx.Value(skipUndoTreeKey{}) != nil || (ev.Kind != "record.created" && ev.Kind != "record.updated" && ev.Kind != "record.deleted") || IsAutomatic(ev) || isBackgroundNoiseEvent(ev) {
		return nil
	}
	if err := s.ensureUndoTreeTx(ctx, tx, ev.Seq); err != nil {
		return err
	}
	var curID, rootActive string
	_ = tx.QueryRowContext(ctx, `SELECT current_node_id, root_active_child_id FROM undo_state WHERE id=1`).Scan(&curID, &rootActive)
	batchID, _ := ev.Payload["batchId"].(string)
	if batchID != "" {
		var existingID string
		if err := tx.QueryRowContext(ctx, `SELECT id FROM undo_nodes WHERE batch_id=? LIMIT 1`, batchID).Scan(&existingID); err == nil && existingID != "" {
			var cnt int
			_ = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM events WHERE json_extract(payload_json, '$.batchId')=?`, batchID).Scan(&cnt)
			_, err = tx.ExecContext(ctx, `UPDATE undo_nodes SET event_seq=?, summary=? WHERE id=?`, ev.Seq, fmt.Sprintf("Batch %s (%d records)", ev.Ref.Kind, max(cnt, 1)), existingID)
			return err
		}
	}
	nodeID, kind := fmt.Sprintf("un-%d", ev.Seq), ev.Kind
	if batchID != "" {
		kind = "batch"
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO undo_nodes(id, parent_id, active_child_id, event_seq, batch_id, kind, ref_kind, ref_id, summary, created_at) VALUES(?,?,'',?,?,?,?,?,?,?)`,
		nodeID, curID, ev.Seq, batchID, kind, ev.Ref.Kind, ev.Ref.ID, summarizeUndoEvent(ev), ev.Timestamp.UTC().Format(time.RFC3339Nano),
	); err != nil {
		return err
	}
	if curID != "" {
		if _, err := tx.ExecContext(ctx, `UPDATE undo_nodes SET active_child_id=? WHERE id=?`, nodeID, curID); err != nil {
			return err
		}
	} else {
		rootActive = nodeID
	}
	_, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO undo_state(id, current_node_id, root_active_child_id) VALUES(1,?,?)`, nodeID, rootActive)
	return err
}

func (s *Store) loadUndoStateAndNodes(ctx context.Context) (string, string, map[string]undoRow, []undoRow, error) {
	s.mu.Lock()
	db, err := s.openDBLocked()
	if err == nil {
		var has int
		if err = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM undo_state WHERE id=1`).Scan(&has); err == nil && has == 0 {
			if tx, txErr := db.BeginTx(ctx, nil); txErr != nil {
				err = txErr
			} else if err = s.ensureUndoTreeTx(ctx, tx, 0); err != nil {
				_ = tx.Rollback()
			} else {
				err = s.commitLocked(tx)
			}
		}
	}
	s.mu.Unlock()
	if err != nil {
		return "", "", nil, nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	db, err = s.openDBLocked()
	if err != nil {
		return "", "", nil, nil, err
	}
	var curID, rootActive string
	if err := db.QueryRowContext(ctx, `SELECT current_node_id, root_active_child_id FROM undo_state WHERE id=1`).Scan(&curID, &rootActive); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", "", nil, nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT id, parent_id, active_child_id, event_seq, batch_id, kind, ref_kind, ref_id, summary, created_at FROM undo_nodes ORDER BY event_seq ASC`)
	if err != nil {
		return "", "", nil, nil, err
	}
	defer rows.Close()
	byID := map[string]undoRow{}
	var ordered []undoRow
	for rows.Next() {
		var r undoRow
		var ts string
		if err := rows.Scan(&r.id, &r.parentID, &r.activeChildID, &r.seq, &r.batchID, &r.kind, &r.refKind, &r.refID, &r.summary, &ts); err != nil {
			return "", "", nil, nil, err
		}
		r.createdAt, _ = time.Parse(time.RFC3339Nano, ts)
		byID[r.id], ordered = r, append(ordered, r)
	}
	return curID, rootActive, byID, ordered, rows.Err()
}

func (s *Store) loadEventsForUndoNode(ctx context.Context, r undoRow, desc bool) ([]domain.Event, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	db, err := s.openDBLocked()
	if err != nil {
		return nil, err
	}
	var rows *sql.Rows
	if r.batchID != "" {
		order := "ASC"
		if desc {
			order = "DESC"
		}
		rows, err = db.QueryContext(ctx, `SELECT seq, ts, kind, ref_kind, ref_id, payload_json FROM events WHERE kind IN ('record.created','record.updated','record.deleted') AND json_extract(payload_json, '$.batchId') = ? ORDER BY seq `+order, r.batchID)
	} else {
		rows, err = db.QueryContext(ctx, `SELECT seq, ts, kind, ref_kind, ref_id, payload_json FROM events WHERE seq = ?`, r.seq)
	}
	if err != nil {
		return nil, err
	}
	return scanEventRows(rows)
}

func decodeEventRelations(raw any) []domain.Relation {
	var rels []domain.Relation
	if b, err := json.Marshal(raw); err == nil {
		_ = json.Unmarshal(b, &rels)
	}
	return rels
}

func (s *Store) applyTreeStep(ctx context.Context, r undoRow, undo bool) (string, bool, error) {
	events, err := s.loadEventsForUndoNode(ctx, r, undo)
	if err != nil {
		return "", false, err
	}
	type op struct {
		ev           domain.Event
		del          bool
		ref, dropRef domain.Ref
		rec          domain.Record
		rels         []domain.Relation
	}
	var ops []op
	for _, ev := range events {
		switch ev.Kind {
		case "record.updated":
			before, okB := decodeEventRecord(ev.Payload["before"])
			after, okA := decodeEventRecord(ev.Payload["after"])
			if rec, ok := s.applyEventDiff(ctx, ev, !undo); ok {
				var drop domain.Ref
				if okB && okA && before.Ref() != after.Ref() {
					drop = before.Ref()
					if undo {
						drop = after.Ref()
					}
				}
				ops = append(ops, op{ev: ev, ref: rec.Ref(), dropRef: drop, rec: rec})
			}
		case "record.deleted":
			if !undo {
				ops = append(ops, op{ev: ev, del: true, ref: ev.Ref})
			} else if before, ok := decodeEventRecord(ev.Payload["before"]); ok {
				ops = append(ops, op{ev: ev, ref: before.Ref(), rec: before, rels: decodeEventRelations(ev.Payload["relations"])})
			}
		case "record.created":
			if undo {
				ops = append(ops, op{ev: ev, del: true, ref: ev.Ref})
			} else if after, ok := decodeEventRecord(ev.Payload["after"]); ok {
				ops = append(ops, op{ev: ev, ref: after.Ref(), rec: after})
			}
		}
	}
	now, skipCtx := time.Now().UTC(), withSkipUndoTree(ctx)
	s.mu.Lock()
	db, err := s.openDBLocked()
	if err != nil {
		s.mu.Unlock()
		return "", false, err
	}
	schemas := map[string]domain.NounSchema{}
	for i := range ops {
		if ops[i].del {
			ops[i].ref = s.movedLocked(ctx, ops[i].ref)
			continue
		}
		if ops[i].dropRef.IsZero() {
			ops[i].rec.Kind = s.movedLocked(ctx, ops[i].rec.Ref()).Kind
		}
		if _, has := schemas[ops[i].rec.Kind]; !has {
			var sc domain.NounSchema
			if nRec, gerr := s.getLocked(ctx, domain.Ref{Kind: "noun", ID: ops[i].rec.Kind}); gerr == nil {
				sc = s.nounSchemaLocked(ctx, nRec)
			}
			schemas[ops[i].rec.Kind] = sc
		}
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		s.mu.Unlock()
		return "", false, err
	}
	evKind, seqKey := "record.undone", "undoneSeq"
	if !undo {
		evKind, seqKey = "record.redone", "redoneSeq"
	}
	var emitted []domain.Event
	for _, o := range ops {
		payload := map[string]any{seqKey: o.ev.Seq}
		if r.batchID != "" {
			payload["batchId"] = r.batchID
		}
		if o.del {
			err = s.deleteRecordTx(ctx, tx, o.ref)
			payload["removed"] = o.ref.String()
		} else {
			err = s.writeRestoredRecordTx(ctx, tx, o.rec, o.dropRef, o.rels, schemas[o.rec.Kind], now)
			payload["restored"] = o.rec.Ref().String()
		}
		if err != nil {
			break
		}
		var ev domain.Event
		if ev, err = s.appendEventTx(skipCtx, tx, evKind, o.ref, payload); err != nil {
			break
		}
		emitted = append(emitted, ev)
	}
	if err == nil {
		nextCur := r.id
		if undo {
			nextCur = r.parentID
		}
		if r.parentID != "" {
			_, err = tx.ExecContext(ctx, `UPDATE undo_nodes SET active_child_id=? WHERE id=?`, r.id, r.parentID)
		} else {
			_, err = tx.ExecContext(ctx, `UPDATE undo_state SET root_active_child_id=? WHERE id=1`, r.id)
		}
		if err == nil {
			_, err = tx.ExecContext(ctx, `UPDATE undo_state SET current_node_id=? WHERE id=1`, nextCur)
		}
	}
	if err != nil {
		_ = tx.Rollback()
		s.mu.Unlock()
		return "", false, err
	}
	if err := s.commitLocked(tx); err != nil {
		s.mu.Unlock()
		return "", false, err
	}
	s.mu.Unlock()
	for _, ev := range emitted {
		s.notify(ev)
	}
	if len(ops) == 0 {
		return "", false, nil
	}
	verb := "reverted"
	if !undo {
		verb = "redid"
	}
	if r.batchID != "" && len(ops) > 1 {
		return fmt.Sprintf("%s %d %s records (%s + %d sub-items)", verb, len(ops), ops[0].rec.Kind, ops[0].rec.Title(), len(ops)-1), true, nil
	}
	return verb + " " + r.summary, true, nil
}

func (s *Store) undoStep(ctx context.Context) (string, error) {
	curID, _, byID, _, err := s.loadUndoStateAndNodes(ctx)
	if err != nil {
		return "", err
	}
	for curID != "" {
		r, ok := byID[curID]
		if !ok {
			break
		}
		if msg, applied, err := s.applyTreeStep(ctx, r, true); err != nil || applied {
			return msg, err
		}
		curID = r.parentID
	}
	return "", errors.New("nothing to undo")
}

// Redo re-applies the active undone branch step along the branching undo/redo tree.
func (s *Store) Redo(ctx context.Context) (string, error) {
	curID, rootActive, byID, ordered, err := s.loadUndoStateAndNodes(ctx)
	if err != nil {
		return "", err
	}
	for {
		var kids []undoRow
		for _, r := range ordered {
			if r.parentID == curID {
				kids = append(kids, r)
			}
		}
		if len(kids) == 0 {
			return "", errors.New("nothing to redo")
		}
		want := rootActive
		if curID != "" {
			want = byID[curID].activeChildID
		}
		chosen := kids[len(kids)-1]
		for _, k := range kids {
			if k.id == want {
				chosen = k
				break
			}
		}
		if msg, applied, err := s.applyTreeStep(ctx, chosen, false); err != nil || applied {
			return msg, err
		}
		curID = chosen.id
	}
}

// UndoGoto walks the undo tree pointer from current_node_id to targetNodeID via their LCA.
// Passing "" or "root" walks all the way back to the initial root state.
func (s *Store) UndoGoto(ctx context.Context, targetNodeID string) (string, error) {
	if targetNodeID = strings.TrimSpace(targetNodeID); targetNodeID == "root" {
		targetNodeID = ""
	}
	curID, _, byID, _, err := s.loadUndoStateAndNodes(ctx)
	if err != nil {
		return "", err
	}
	if targetNodeID != "" {
		if _, ok := byID[targetNodeID]; !ok {
			return "", fmt.Errorf("undo node %q: %w", targetNodeID, ErrNotFound)
		}
	}
	if curID == targetNodeID {
		return "already at target undo state", nil
	}
	parentOf := make(map[string]string, len(byID))
	for id, r := range byID {
		parentOf[id] = r.parentID
	}
	up, down := domain.UndoPath(parentOf, curID, targetNodeID)
	for _, id := range up {
		if _, _, err := s.applyTreeStep(ctx, byID[id], true); err != nil {
			return "", err
		}
	}
	for _, id := range down {
		if _, _, err := s.applyTreeStep(ctx, byID[id], false); err != nil {
			return "", err
		}
	}
	switch {
	case len(up) > 0 && len(down) == 0:
		return fmt.Sprintf("walked back %d undo step(s)", len(up)), nil
	case len(up) == 0 && len(down) > 0:
		return fmt.Sprintf("walked forward %d redo step(s)", len(down)), nil
	default:
		return fmt.Sprintf("switched branch (%d undo, %d redo)", len(up), len(down)), nil
	}
}

// UndoRevertNode applies ONLY nodeID's reverse delta on top of current_node_id as a new undoable child node.
func (s *Store) UndoRevertNode(ctx context.Context, nodeID string) (string, error) {
	return s.cherryApplyUndoNode(ctx, nodeID, true)
}

// UndoApplyNode applies ONLY nodeID's forward delta on top of current_node_id as a new undoable child node.
func (s *Store) UndoApplyNode(ctx context.Context, nodeID string) (string, error) {
	return s.cherryApplyUndoNode(ctx, nodeID, false)
}

func (s *Store) cherryApplyUndoNode(ctx context.Context, nodeID string, revert bool) (string, error) {
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" || nodeID == "root" {
		return "", errors.New("nodeId is required")
	}
	_, _, byID, _, err := s.loadUndoStateAndNodes(ctx)
	if err != nil {
		return "", err
	}
	r, ok := byID[nodeID]
	if !ok {
		return "", fmt.Errorf("undo node %q: %w", nodeID, ErrNotFound)
	}
	events, err := s.loadEventsForUndoNode(ctx, r, revert)
	if err != nil || len(events) == 0 {
		if err != nil {
			return "", err
		}
		return "", fmt.Errorf("undo node %q has no events", nodeID)
	}
	if r.batchID != "" && len(events) > 1 {
		return s.cherryApplyBatch(ctx, r, events, revert)
	}
	ev, verb := events[0], "reverted single node"
	if !revert {
		verb = "re-applied single node"
	}
	restore := func(rec domain.Record) error {
		if _, gerr := s.Get(ctx, rec.Ref()); errors.Is(gerr, ErrNotFound) {
			_, err := s.Create(ctx, rec.Kind, rec.ID, rec.Props)
			return err
		}
		_, err := s.Patch(ctx, rec.Ref(), rec.Props)
		return err
	}
	switch ev.Kind {
	case "record.updated":
		target, ok := s.applyEventDiff(ctx, ev, !revert)
		if !ok {
			return fmt.Sprintf("%s (%s)", verb, r.summary), nil
		}
		cur, gerr := s.Get(ctx, target.Ref())
		if errors.Is(gerr, ErrNotFound) {
			_, err = s.Create(ctx, target.Kind, target.ID, target.Props)
			return fmt.Sprintf("%s (%s)", verb, r.summary), err
		}
		patch := map[string]any{}
		for _, fc := range diffRecords(cur, target) {
			patch[fc.Field] = fc.After
		}
		if len(patch) > 0 {
			_, err = s.Patch(ctx, target.Ref(), patch)
		}
		return fmt.Sprintf("%s (%s)", verb, r.summary), err
	case "record.created":
		if revert {
			if err := s.Delete(ctx, ev.Ref); err != nil && !errors.Is(err, ErrNotFound) {
				return "", err
			}
			return fmt.Sprintf("%s (%s)", verb, r.summary), nil
		}
		if after, ok := decodeEventRecord(ev.Payload["after"]); ok {
			return fmt.Sprintf("%s (%s)", verb, r.summary), restore(after)
		}
	case "record.deleted":
		if !revert {
			if err := s.Delete(ctx, ev.Ref); err != nil && !errors.Is(err, ErrNotFound) {
				return "", err
			}
			return fmt.Sprintf("%s (%s)", verb, r.summary), nil
		}
		if before, ok := decodeEventRecord(ev.Payload["before"]); ok {
			if err := restore(before); err != nil {
				return "", err
			}
			for _, rel := range decodeEventRelations(ev.Payload["relations"]) {
				_, _ = s.Relate(ctx, rel.From, rel.Edge, rel.To, rel.Meta)
			}
			return fmt.Sprintf("%s (%s)", verb, r.summary), nil
		}
	}
	return "", fmt.Errorf("cannot apply undo node %q (%s)", nodeID, ev.Kind)
}

func (s *Store) cherryApplyBatch(ctx context.Context, r undoRow, events []domain.Event, revert bool) (string, error) {
	now, batchID := time.Now().UTC(), fmt.Sprintf("batch-cherry-%d", time.Now().UnixNano())
	type item struct {
		before, after domain.Record
		changed       []string
	}
	var items []item
	for _, ev := range events {
		if target, ok := s.applyEventDiff(ctx, ev, !revert); ev.Kind == "record.updated" && ok {
			if cur, err := s.Get(ctx, target.Ref()); err == nil {
				if changes := diffRecords(cur, target); len(changes) > 0 {
					fields := make([]string, len(changes))
					for i, c := range changes {
						fields[i] = c.Field
					}
					items = append(items, item{before: cur, after: target, changed: fields})
				}
			}
		}
	}
	if len(items) == 0 {
		return fmt.Sprintf("node %s already matches target state", r.id), nil
	}
	s.mu.Lock()
	db, err := s.openDBLocked()
	if err != nil {
		s.mu.Unlock()
		return "", err
	}
	rules := map[string]historyRule{}
	for _, it := range items {
		if _, ok := rules[it.after.Kind]; !ok {
			rules[it.after.Kind] = s.historyRuleLocked(ctx, it.after.Kind)
		}
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		s.mu.Unlock()
		return "", err
	}
	var emitted []domain.Event
	for _, it := range items {
		after := it.after
		after.UpdatedAt, after.Epoch = now, s.moveEpochLocked(wrote(after.Ref()))
		raw, merr := json.Marshal(after.Props)
		if merr != nil {
			err = merr
			break
		}
		if _, err = tx.ExecContext(ctx, `UPDATE records SET props_json=?, updated_at=?, epoch=? WHERE kind=? AND id=?`, string(raw), now.Format(time.RFC3339Nano), after.Epoch, after.Kind, after.ID); err != nil {
			break
		}
		entry := rules[after.Kind].entry(it.before, after, it.changed)
		if entry != nil {
			entry["batchId"] = batchID
		}
		var ev domain.Event
		if ev, err = s.logUpdateTx(ctx, tx, it.before, after, entry); err != nil {
			break
		}
		emitted = append(emitted, ev)
	}
	if err != nil {
		_ = tx.Rollback()
		s.mu.Unlock()
		return "", err
	}
	if err := s.commitLocked(tx); err != nil {
		s.mu.Unlock()
		return "", err
	}
	s.mu.Unlock()
	for _, ev := range emitted {
		s.notify(ev)
	}
	verb := "reverted"
	if !revert {
		verb = "re-applied"
	}
	return fmt.Sprintf("%s batch node (%d records)", verb, len(items)), nil
}

// UndoTree returns a snapshot of the persistent branching undo/redo tree with typed field diffs.
func (s *Store) UndoTree(ctx context.Context, limit int) (domain.UndoTreeSnapshot, error) {
	if limit <= 0 {
		limit = 200
	}
	curID, rootActive, _, ordered, err := s.loadUndoStateAndNodes(ctx)
	if err != nil || len(ordered) == 0 {
		return domain.UndoTreeSnapshot{}, err
	}
	window := ordered
	if len(window) > limit {
		window = ordered[len(ordered)-limit:]
	}
	evBySeq := s.loadEventsBySeqs(ctx, window)
	nodes := make([]domain.UndoNode, 0, len(window))
	for _, r := range window {
		var changes []domain.FieldChange
		var recTitle string
		if ev, ok := evBySeq[r.seq]; ok {
			if before, okB := decodeEventRecord(ev.Payload["before"]); okB {
				recTitle = before.Title()
			}
			if after, okA := decodeEventRecord(ev.Payload["after"]); okA && after.Title() != "" {
				recTitle = after.Title()
			}
			if raw, err := json.Marshal(ev.Payload); err == nil {
				if cs, ok := buildChangeSet(ev.Seq, ev.Timestamp.Format(time.RFC3339Nano), ev.Kind, ev.Ref, string(raw), false); ok {
					changes = cs.Changes
				}
			}
		}
		if recTitle == "" && r.refKind != "" && r.refID != "" {
			if rec, err := s.Get(ctx, domain.Ref{Kind: r.refKind, ID: r.refID}); err == nil {
				recTitle = rec.Title()
			}
		}
		nodes = append(nodes, domain.UndoNode{
			ID: r.id, ParentID: r.parentID, ActiveChildID: r.activeChildID,
			Seq: r.seq, BatchID: r.batchID, Kind: r.kind, Ref: domain.Ref{Kind: r.refKind, ID: r.refID},
			RecordTitle: recTitle, Summary: r.summary, Changes: changes, CreatedAt: r.createdAt,
		})
	}
	return domain.FinalizeUndoTree(curID, rootActive, nodes), nil
}

func (s *Store) loadEventsBySeqs(ctx context.Context, rows []undoRow) map[int64]domain.Event {
	out := map[int64]domain.Event{}
	var args []any
	for _, r := range rows {
		if r.seq > 0 {
			args = append(args, r.seq)
		}
	}
	if len(args) == 0 {
		return out
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	db, err := s.openDBLocked()
	if err != nil {
		return out
	}
	if qRows, err := db.QueryContext(ctx, `SELECT seq, ts, kind, ref_kind, ref_id, payload_json FROM events WHERE seq IN (`+strings.TrimSuffix(strings.Repeat("?,", len(args)), ",")+`)`, args...); err == nil {
		if list, err := scanEventRows(qRows); err == nil {
			for _, ev := range list {
				out[ev.Seq] = ev
			}
		}
	}
	return out
}
