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
	summary TEXT NOT NULL DEFAULT '', origin TEXT NOT NULL DEFAULT 'system',
	origin_detail TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_undo_nodes_seq ON undo_nodes(event_seq);
CREATE INDEX IF NOT EXISTS idx_undo_nodes_parent ON undo_nodes(parent_id, event_seq);
CREATE INDEX IF NOT EXISTS idx_undo_nodes_batch ON undo_nodes(batch_id) WHERE batch_id != '';
CREATE TABLE IF NOT EXISTS undo_state (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	current_node_id TEXT NOT NULL DEFAULT '', root_active_child_id TEXT NOT NULL DEFAULT ''
);
`

func addUndoOriginColumns(db *sql.DB) error {
	return errors.Join(
		addColumn(db, "undo_nodes", "origin", `TEXT NOT NULL DEFAULT 'system'`),
		addColumn(db, "undo_nodes", "origin_detail", `TEXT NOT NULL DEFAULT ''`),
	)
}

type skipUndoTreeKey struct{}

func withSkipUndoTree(ctx context.Context) context.Context {
	return context.WithValue(ctx, skipUndoTreeKey{}, true)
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
	q, args := `SELECT seq, ts, kind, ref_kind, ref_id, payload_json FROM events WHERE kind IN ('record.created','record.updated','record.deleted','record.undone','record.redone')`, []any(nil)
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
	// Do again in memory what the history says, so that what was undone is a branch of its own.
	links, nodeOf, byBatch, count := domain.NewUndoLinks(""), map[int64]string{}, map[string]int{}, map[string]int{}
	var nodes []domain.UndoNode
	for _, ev := range all {
		switch ev.Kind {
		case "record.undone":
			if seq, ok := parseUndoneSeq(ev.Payload["undoneSeq"]); ok {
				links.TakeBack(nodeOf[seq])
			}
			continue
		case "record.redone":
			if seq, ok := parseUndoneSeq(ev.Payload["redoneSeq"]); ok {
				links.Redone(nodeOf[seq])
			}
			continue
		}
		if IsAutomatic(ev) || isBackgroundNoiseEvent(ev) {
			continue
		}
		bid, _ := ev.Payload["batchId"].(string)
		if i, ok := byBatch[bid]; ok {
			count[bid]++
			nodes[i].Seq, nodes[i].Summary = ev.Seq, fmt.Sprintf("Batch %s (%d records)", ev.Ref.Kind, count[bid])
			nodeOf[ev.Seq] = nodes[i].ID
			continue
		}
		n := undoRowOf(ev)
		if bid != "" {
			byBatch[bid], count[bid] = len(nodes), 1
		}
		nodes, nodeOf[ev.Seq] = append(nodes, n), n.ID
		links.Add(n.ID)
	}
	for _, r := range nodes {
		r.ParentID, r.ActiveChildID = links.Parent(r.ID), links.Next(r.ID)
		if err := insertUndoRowTx(ctx, tx, r); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO undo_state(id, current_node_id, root_active_child_id) VALUES(1,?,?)`, links.At(), links.Next(""))
	return err
}

func undoNodeID(seq int64) string { return fmt.Sprintf("un-%d", seq) }

func undoRowOf(ev domain.Event) domain.UndoNode {
	origin, _ := ev.Payload["origin"].(string)
	if strings.TrimSpace(origin) == "" {
		origin = domain.MutationOriginSystem
	}
	originDetail, _ := ev.Payload["originDetail"].(string)
	r := domain.UndoNode{
		ID:           undoNodeID(ev.Seq),
		Seq:          ev.Seq,
		Kind:         ev.Kind,
		Ref:          ev.Ref,
		Summary:      summarizeUndoEvent(ev),
		Origin:       origin,
		OriginDetail: originDetail,
		CreatedAt:    ev.Timestamp,
	}
	if r.BatchID, _ = ev.Payload["batchId"].(string); r.BatchID != "" {
		r.Kind = "batch"
	}
	return r
}

func insertUndoRowTx(ctx context.Context, tx *sql.Tx, r domain.UndoNode) error {
	origin := strings.TrimSpace(r.Origin)
	if origin == "" {
		origin = domain.MutationOriginSystem
	}
	_, err := tx.ExecContext(ctx,
		`INSERT OR IGNORE INTO undo_nodes(id, parent_id, active_child_id, event_seq, batch_id, kind, ref_kind, ref_id, summary, origin, origin_detail, created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.ID, r.ParentID, r.ActiveChildID, r.Seq, r.BatchID, r.Kind, r.Ref.Kind, r.Ref.ID, r.Summary, origin, r.OriginDetail, r.CreatedAt.UTC().Format(time.RFC3339Nano))
	return err
}

// takeOffUndoPathTx says in the undo tree that a change was taken back in another way than with
// u, so that u does not come to it again. A tree that is not there yet is made from the history,
// which says it too.
func takeOffUndoPathTx(ctx context.Context, tx *sql.Tx, seq int64) error {
	return takeOffUndoPathByIDTx(ctx, tx, undoNodeID(seq))
}

func takeOffUndoPathByIDTx(ctx context.Context, tx *sql.Tx, nodeID string) error {
	at, rootNext, nodes, err := readUndoTree(ctx, tx)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	links := domain.NewUndoLinks(at)
	links.Put("", "", rootNext)
	for _, r := range nodes {
		links.Put(r.ID, r.ParentID, r.ActiveChildID)
	}
	for _, id := range links.TakeBack(nodeID) {
		if _, err := tx.ExecContext(ctx, `UPDATE undo_nodes SET parent_id=?, active_child_id=? WHERE id=?`, links.Parent(id), links.Next(id), id); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE undo_state SET current_node_id=?, root_active_child_id=? WHERE id=1`, links.At(), links.Next(""))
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
	if err := readUndoState(ctx, tx, &curID, &rootActive); err != nil {
		return err
	}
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
	r := undoRowOf(ev)
	r.ParentID = curID
	if err := insertUndoRowTx(ctx, tx, r); err != nil {
		return err
	}
	if curID != "" {
		if _, err := tx.ExecContext(ctx, `UPDATE undo_nodes SET active_child_id=? WHERE id=?`, r.ID, curID); err != nil {
			return err
		}
	} else {
		rootActive = r.ID
	}
	_, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO undo_state(id, current_node_id, root_active_child_id) VALUES(1,?,?)`, r.ID, rootActive)
	if err != nil {
		return err
	}
	return enforceUndoCapTx(ctx, tx)
}

const defaultUndoMaxNodes = 500

var undoMaxNodesRef = domain.Ref{Kind: "setting", ID: "store.undo_max_nodes"}

func undoMaxNodes(rec domain.Record) int {
	if rec.BoolProp("archived") {
		return defaultUndoMaxNodes
	}
	return max(0, domain.SettingInt(rec, defaultUndoMaxNodes))
}

// UndoMaxNodes returns the configured retention limit. Zero means unlimited.
func (s *Store) UndoMaxNodes(ctx context.Context) int {
	rec, err := s.readTables(ctx, undoMaxNodesRef)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return 0 // A read failure must never authorize deletion.
	}
	return undoMaxNodes(rec)
}

func enforceUndoCapTx(ctx context.Context, tx *sql.Tx) error {
	rec, err := (tables{from: tx}).get(ctx, undoMaxNodesRef)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	_, err = trimUndoTreeTx(ctx, tx, undoMaxNodes(rec))
	return err
}

// Reserve one slot for the current step even when the user walked far back.
// The cutoff walks at most maxNodes other entries in the sequence index.
func trimUndoTreeTx(ctx context.Context, tx *sql.Tx, maxNodes int) (int64, error) {
	if maxNodes <= 0 {
		return 0, nil
	}
	var current string
	if err := tx.QueryRowContext(ctx, `SELECT current_node_id FROM undo_state WHERE id=1`).Scan(&current); err != nil {
		return 0, err
	}
	offset := maxNodes
	if current != "" {
		offset--
	}
	result, err := tx.ExecContext(ctx, `DELETE FROM undo_nodes
        WHERE event_seq <= (SELECT event_seq FROM undo_nodes WHERE id<>?
            ORDER BY event_seq DESC LIMIT 1 OFFSET ?) AND id<>?`, current, offset, current)
	if err != nil {
		return 0, err
	}
	n, err := result.RowsAffected()
	if err != nil || n == 0 {
		return n, err
	}
	for _, q := range []string{
		`UPDATE undo_nodes SET parent_id='' WHERE parent_id<>'' AND parent_id NOT IN (SELECT id FROM undo_nodes)`,
		`UPDATE undo_nodes SET active_child_id='' WHERE active_child_id<>'' AND active_child_id NOT IN (SELECT id FROM undo_nodes)`,
		`UPDATE undo_state SET root_active_child_id=COALESCE(
            (SELECT id FROM undo_nodes WHERE parent_id='' ORDER BY event_seq DESC LIMIT 1),'')
            WHERE id=1 AND root_active_child_id NOT IN (SELECT id FROM undo_nodes WHERE parent_id='')`,
	} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return 0, err
		}
	}
	return n, nil
}

// PruneUndoTree deletes only undo entries. Clearing leaves the state row in place
// so that opening the database again cannot replay the audit log into a new tree.
func (s *Store) PruneUndoTree(ctx context.Context, keep int) (int64, error) {
	s.mu.Lock()
	n, err := s.pruneUndoTreeLocked(ctx, keep)
	if err == nil {
		s.moveEpochLocked()
	}
	s.mu.Unlock()
	if err == nil {
		s.published(ctx)
	}
	return n, err
}

func (s *Store) pruneUndoTreeLocked(ctx context.Context, keep int) (int64, error) {
	db, err := s.openDBLocked()
	if err != nil {
		return 0, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var n int64
	if keep > 0 {
		if err := s.ensureUndoTreeTx(ctx, tx, 0); err != nil {
			return 0, err
		}
		n, err = trimUndoTreeTx(ctx, tx, keep)
	} else {
		result, e := tx.ExecContext(ctx, `DELETE FROM undo_nodes`)
		if e != nil {
			return 0, e
		}
		n, err = result.RowsAffected()
		if err == nil {
			_, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO undo_state(id,current_node_id,root_active_child_id) VALUES(1,'','')`)
		}
	}
	if err != nil {
		return 0, err
	}
	if err = s.commitLocked(tx); err != nil {
		return 0, err
	}
	return n, nil
}

func (s *Store) loadEventsForUndoNode(ctx context.Context, r domain.UndoNode, desc bool) ([]domain.Event, error) {
	db, done, err := s.beginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	where, arg := `seq = ?`, any(r.Seq)
	if r.BatchID != "" {
		where, arg = `kind IN ('record.created','record.updated','record.deleted') AND json_extract(payload_json, '$.batchId') = ? ORDER BY seq`, r.BatchID
		if desc {
			where += ` DESC`
		}
	}
	rows, err := db.QueryContext(ctx, `SELECT seq, ts, kind, ref_kind, ref_id, payload_json FROM events WHERE `+where, arg)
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

type undoOp struct {
	ev           domain.Event
	del          bool
	ref, dropRef domain.Ref
	rec          domain.Record
	rels         []domain.Relation
}

func (s *Store) buildUndoOps(ctx context.Context, r domain.UndoNode, undo bool) ([]undoOp, error) {
	events, err := s.loadEventsForUndoNode(ctx, r, undo)
	if err != nil {
		return nil, err
	}
	var ops []undoOp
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
				ops = append(ops, undoOp{ev: ev, ref: rec.Ref(), dropRef: drop, rec: rec})
			}
		case "record.deleted":
			if !undo {
				ops = append(ops, undoOp{ev: ev, del: true, ref: ev.Ref})
			} else if before, ok := decodeEventRecord(ev.Payload["before"]); ok {
				ops = append(ops, undoOp{ev: ev, ref: before.Ref(), rec: before, rels: decodeEventRelations(ev.Payload["relations"])})
			}
		case "record.created":
			if undo {
				ops = append(ops, undoOp{ev: ev, del: true, ref: ev.Ref})
			} else if after, ok := decodeEventRecord(ev.Payload["after"]); ok {
				ops = append(ops, undoOp{ev: ev, ref: after.Ref(), rec: after})
			}
		}
	}
	return ops, nil
}

func (s *Store) resolveUndoOpSchemasLocked(ctx context.Context, ops []undoOp) map[string]domain.NounSchema {
	schemas := map[string]domain.NounSchema{}
	for i := range ops {
		if ops[i].del {
			ops[i].ref = s.movedLocked(ctx, ops[i].ref)
			continue
		}
		if moved := s.movedLocked(ctx, ops[i].rec.Ref()); ops[i].dropRef.IsZero() || moved == ops[i].dropRef {
			ops[i].rec.Kind, ops[i].dropRef = moved.Kind, domain.Ref{} // a question that became a decision stays one
		}
		if _, has := schemas[ops[i].rec.Kind]; !has {
			var sc domain.NounSchema
			if nRec, gerr := s.getLocked(ctx, domain.Ref{Kind: "noun", ID: ops[i].rec.Kind}); gerr == nil {
				sc = s.nounSchemaLocked(ctx, nRec)
			}
			schemas[ops[i].rec.Kind] = sc
		}
	}
	return schemas
}

func (s *Store) applyUndoOpsTx(ctx context.Context, tx *sql.Tx, r domain.UndoNode, ops []undoOp, schemas map[string]domain.NounSchema, undo bool, now time.Time) ([]domain.Event, error) {
	skipCtx := withSkipUndoTree(ctx)
	evKind, seqKey := "record.undone", "undoneSeq"
	if !undo {
		evKind, seqKey = "record.redone", "redoneSeq"
	}
	var emitted []domain.Event
	for _, o := range ops {
		payload := map[string]any{seqKey: o.ev.Seq}
		if r.BatchID != "" {
			payload["batchId"] = r.BatchID
		}
		var (
			touches []touch
			err     error
		)
		if o.del {
			touches, err = s.deleteRecordTx(ctx, tx, o.ref)
			payload["removed"] = o.ref.String()
		} else {
			touches, err = s.writeRestoredRecordTx(ctx, tx, o.rec, o.dropRef, o.rels, schemas[o.rec.Kind], now)
			payload["restored"] = o.rec.Ref().String()
		}
		if err != nil {
			return nil, err
		}
		logTouches(payload, touches)
		ev, err := s.appendEventTx(skipCtx, tx, evKind, o.ref, payload)
		if err != nil {
			return nil, err
		}
		emitted = append(emitted, ev)
	}
	return emitted, nil
}

func formatUndoStepMessage(r domain.UndoNode, ops []undoOp, undo bool) string {
	verb := "reverted"
	if !undo {
		verb = "redid"
	}
	if r.BatchID != "" && len(ops) > 1 {
		return fmt.Sprintf("%s %d %s records (%s + %d sub-items)", verb, len(ops), ops[0].rec.Kind, ops[0].rec.Title(), len(ops)-1)
	}
	return verb + " " + r.Summary
}

func (s *Store) applyTreeStep(ctx context.Context, r domain.UndoNode, undo bool) (string, bool, error) {
	ops, err := s.buildUndoOps(ctx, r, undo)
	if err != nil {
		return "", false, err
	}
	now := time.Now().UTC()
	s.mu.Lock()
	db, err := s.openDBLocked()
	if err != nil {
		s.mu.Unlock()
		return "", false, err
	}
	schemas := s.resolveUndoOpSchemasLocked(ctx, ops)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		s.mu.Unlock()
		return "", false, err
	}
	// A concurrent prune, clear, or edit may have changed the step while
	// its record changes were being prepared. Recheck before touching records.
	source := r.ParentID
	if undo {
		source = r.ID
	}
	var valid bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(
        SELECT 1 FROM undo_nodes n, undo_state s
        WHERE s.id=1 AND s.current_node_id=? AND n.id=? AND n.parent_id=? AND n.event_seq=?)`,
		source, r.ID, r.ParentID, r.Seq).Scan(&valid)
	if err != nil || !valid {
		_ = tx.Rollback()
		s.mu.Unlock()
		if err == nil {
			err = errors.New("undo history changed, retry the step")
		}
		return "", false, err
	}
	emitted, err := s.applyUndoOpsTx(ctx, tx, r, ops, schemas, undo, now)
	if err == nil {
		nextCur := r.ID
		if undo {
			nextCur = r.ParentID
		}
		if r.ParentID != "" {
			_, err = tx.ExecContext(ctx, `UPDATE undo_nodes SET active_child_id=? WHERE id=?`, r.ID, r.ParentID)
		} else {
			_, err = tx.ExecContext(ctx, `UPDATE undo_state SET root_active_child_id=? WHERE id=1`, r.ID)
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
	return formatUndoStepMessage(r, ops, undo), true, nil
}

// Redo re-applies the active undone branch step along the branching undo/redo tree.
func (s *Store) Redo(ctx context.Context) (string, error) { return s.walkUndoStep(ctx, false) }

func (s *Store) walkUndoStep(ctx context.Context, undo bool) (string, error) {
	for {
		r, err := s.nextUndoStep(ctx, undo)
		if err != nil {
			return "", err
		}
		if r.ID == "" {
			if undo {
				return "", errors.New("nothing to undo")
			}
			return "", errors.New("nothing to redo")
		}
		if msg, applied, err := s.applyTreeStep(ctx, r, undo); err != nil || applied {
			return msg, err
		}
	}
}

// UndoGoto walks the undo tree pointer from current_node_id to targetNodeID via their LCA.
// Passing "" or "root" walks all the way back to the initial root state.
func (s *Store) UndoGoto(ctx context.Context, targetNodeID string) (string, error) {
	if targetNodeID = strings.TrimSpace(targetNodeID); targetNodeID == "root" {
		targetNodeID = ""
	}
	curID, byID, err := s.loadUndoStateAndNodes(ctx)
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
		parentOf[id] = r.ParentID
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
	return domain.UndoWalked(len(up), len(down)), nil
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
	_, byID, err := s.loadUndoStateAndNodes(ctx)
	if err != nil {
		return "", err
	}
	r, ok := byID[nodeID]
	if !ok {
		return "", fmt.Errorf("undo node %q: %w", nodeID, ErrNotFound)
	}
	events, err := s.loadEventsForUndoNode(ctx, r, revert)
	if err == nil && len(events) == 0 {
		err = fmt.Errorf("undo node %q has no events", nodeID)
	}
	if err != nil {
		return "", err
	}
	if r.BatchID != "" && len(events) > 1 {
		return s.cherryApplyBatch(ctx, r, events, revert)
	}
	ev, verb := events[0], "reverted single node"
	if !revert {
		verb = "re-applied single node"
	}
	restore := func(rec domain.Record) error {
		_, err := s.Get(ctx, rec.Ref())
		if errors.Is(err, ErrNotFound) {
			_, err = s.Create(ctx, rec.Kind, rec.ID, rec.Props)
		} else if err == nil {
			_, err = s.Patch(ctx, rec.Ref(), rec.Props)
		}
		return err
	}
	switch ev.Kind {
	case "record.updated":
		from, okFrom := decodeEventRecord(ev.Payload["before"])
		to, okTo := decodeEventRecord(ev.Payload["after"])
		if revert {
			from, to = to, from
		}
		if okFrom && okTo && from.Ref() != to.Ref() {
			return fmt.Sprintf("%s (%s)", verb, r.Summary), s.cherryRename(ctx, from, to, ev.Payload["relink"] == true)
		}
		target, ok := s.applyEventDiff(ctx, ev, !revert)
		if !ok {
			return fmt.Sprintf("%s (%s)", verb, r.Summary), nil
		}
		cur, gerr := s.Get(ctx, target.Ref())
		if errors.Is(gerr, ErrNotFound) {
			_, err = s.Create(ctx, target.Kind, target.ID, target.Props)
			return fmt.Sprintf("%s (%s)", verb, r.Summary), err
		}
		if gerr != nil {
			return "", gerr
		}
		patch := map[string]any{}
		for _, fc := range diffRecords(cur, target) {
			patch[fc.Field] = fc.After
		}
		_, err = s.Patch(ctx, target.Ref(), patch)
		return fmt.Sprintf("%s (%s)", verb, r.Summary), err
	case "record.created":
		if revert {
			if err := s.Delete(ctx, ev.Ref); err != nil && !errors.Is(err, ErrNotFound) {
				return "", err
			}
			return fmt.Sprintf("%s (%s)", verb, r.Summary), nil
		}
		if after, ok := decodeEventRecord(ev.Payload["after"]); ok {
			return fmt.Sprintf("%s (%s)", verb, r.Summary), restore(after)
		}
	case "record.deleted":
		if !revert {
			if err := s.Delete(ctx, ev.Ref); err != nil && !errors.Is(err, ErrNotFound) {
				return "", err
			}
			return fmt.Sprintf("%s (%s)", verb, r.Summary), nil
		}
		if before, ok := decodeEventRecord(ev.Payload["before"]); ok {
			if err := restore(before); err != nil {
				return "", err
			}
			for _, rel := range decodeEventRelations(ev.Payload["relations"]) {
				_, _ = s.Relate(ctx, rel.From, rel.Edge, rel.To, rel.Meta)
			}
			return fmt.Sprintf("%s (%s)", verb, r.Summary), nil
		}
	}
	return "", fmt.Errorf("cannot apply undo node %q (%s)", nodeID, ev.Kind)
}

// cherryRename gives the record that is called as from the name of to, and changes only what else
// differs between the two. What pointed to it by its name follows when relink did that before too.
func (s *Store) cherryRename(ctx context.Context, from, to domain.Record, relink bool) error {
	patch, at := map[string]any{}, from.Ref()
	for _, fc := range diffRecords(from, to) {
		patch[fc.Field] = fc.After
	}
	if relink {
		if _, err := s.Relink(ctx, at, to.Ref()); err != nil {
			return fmt.Errorf("%s: %w", at, err)
		}
		at = to.Ref()
	}
	if _, err := s.Patch(ctx, at, patch); err != nil {
		return fmt.Errorf("%s: %w", at, err)
	}
	return nil
}

func (s *Store) cherryApplyBatch(ctx context.Context, r domain.UndoNode, events []domain.Event, revert bool) (string, error) {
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
		return fmt.Sprintf("node %s already matches target state", r.ID), nil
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
	var tree domain.UndoTreeSnapshot
	err := s.withUndoTree(ctx, func(db querier, cur, root string) error {
		var err error
		tree, err = readUndoTreeRecent(ctx, db, limit, cur, root)
		return err
	})
	if err != nil || len(tree.Nodes) == 0 {
		return domain.UndoTreeSnapshot{}, err
	}
	evBySeq := s.loadEventsBySeqs(ctx, tree.Nodes)
	for i := range tree.Nodes {
		n := &tree.Nodes[i]
		if ev, ok := evBySeq[n.Seq]; ok {
			if before, okB := decodeEventRecord(ev.Payload["before"]); okB {
				n.RecordTitle = before.Title()
			}
			if after, okA := decodeEventRecord(ev.Payload["after"]); okA && after.Title() != "" {
				n.RecordTitle = after.Title()
			}
			if raw, err := json.Marshal(ev.Payload); err == nil {
				if cs, ok := buildChangeSet(ev.Seq, ev.Timestamp.Format(time.RFC3339Nano), ev.Kind, ev.Ref, string(raw), false); ok {
					n.Changes = cs.Changes
				}
			}
		}
		if n.RecordTitle == "" && !n.Ref.IsZero() {
			if rec, err := s.Get(ctx, n.Ref); err == nil {
				n.RecordTitle = rec.Title()
			}
		}
	}
	return tree, nil
}

func (s *Store) loadEventsBySeqs(ctx context.Context, nodes []domain.UndoNode) map[int64]domain.Event {
	out := map[int64]domain.Event{}
	var args []any
	for _, n := range nodes {
		args = append(args, n.Seq)
	}
	if len(args) == 0 {
		return out
	}
	db, done, err := s.beginRead(ctx)
	if err != nil {
		return out
	}
	defer done()
	if qRows, err := db.QueryContext(ctx, `SELECT seq, ts, kind, ref_kind, ref_id, payload_json FROM events WHERE seq IN (`+strings.TrimSuffix(strings.Repeat("?,", len(args)), ",")+`)`, args...); err == nil {
		if list, err := scanEventRows(qRows); err == nil {
			for _, ev := range list {
				out[ev.Seq] = ev
			}
		}
	}
	return out
}
