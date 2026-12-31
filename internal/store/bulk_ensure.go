package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/callerpane"
	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/optimistic"
)

type seedItem struct {
	id    string
	props map[string]any
}

func (s *Store) ensureMap(ctx context.Context, kind string, m map[string]map[string]any) error {
	items := make([]seedItem, 0, len(m))
	for id, props := range m {
		items = append(items, seedItem{id: id, props: props})
	}
	return s.ensureBulk(ctx, kind, items)
}

func (s *Store) ensureBuiltinBindings(ctx context.Context) error {
	builtinBindings := catalog.BuiltinBindings()
	items := make([]seedItem, 0, len(builtinBindings)+len(catalog.BuiltinActions()))
	add := func(b catalog.DefaultBinding) {
		items = append(items, seedItem{
			id: b.ID,
			props: map[string]any{
				"key": b.Key, "mode": b.Mode, "action": b.Action, "when": b.When,
				"label": b.Label, "args": b.Args, "priority": b.Priority, "enabled": true, "builtin": true,
			},
		})
	}
	for _, b := range builtinBindings {
		add(b)
	}
	for _, spec := range catalog.BuiltinActions() {
		if b, ok := spec.Binding(); ok {
			add(b)
		}
	}
	return s.ensureBulk(ctx, "binding", items)
}

func (s *Store) ensureFilterModes(ctx context.Context) error {
	fmRecs := domain.DefaultFilterModeRecords()
	items := make([]seedItem, 0, len(fmRecs))
	for _, fm := range fmRecs {
		items = append(items, seedItem{id: fm.ID, props: fm.Props})
	}
	return s.ensureBulk(ctx, "filter_mode", items)
}

func changePropsWithSettings(entry buildinfo.ChangelogEntry, i int, c buildinfo.Change, settings map[string]bool) map[string]any {
	setting := c.Setting
	if setting == "" {
		for _, id := range buildinfo.CodeSpans(c.Text) {
			if settings[id] {
				setting = id
				break
			}
		}
	}
	return changePropsResolved(entry, i, c, setting)
}

// existingIDs returns the set of IDs currently stored for kind in a single query.
func (s *Store) existingIDs(ctx context.Context, kind string) (map[string]bool, error) {
	now, done, err := s.beginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	return existingIDsFrom(ctx, now, kind)
}

func existingIDsFrom(ctx context.Context, q querier, kind string) (map[string]bool, error) {
	rows, err := q.QueryContext(ctx, `SELECT id FROM records WHERE kind = ?`, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

func schemaHasRefs(schema domain.NounSchema) bool {
	for _, prop := range schema.Properties {
		if prop.Type == domain.PropRef && prop.TargetKind != "" {
			return true
		}
	}
	return false
}

// ensureBulk creates every missing item of kind inside a single SQLite transaction,
// preserving the exact same normalization, relation sync, event/undo logging, and
// notification semantics as repeated ensure() calls without per-record transaction overhead.
func (s *Store) ensureBulk(ctx context.Context, kind string, items []seedItem) error {
	if len(items) == 0 {
		return nil
	}
	if err := refuseSideNouns(kind); err != nil {
		return err
	}
	existing, err := s.existingIDs(ctx, kind)
	if err != nil {
		return err
	}
	missing := make([]seedItem, 0, len(items))
	for _, it := range items {
		if existing[it.id] {
			continue
		}
		existing[it.id] = true
		missing = append(missing, it)
	}
	if len(missing) == 0 {
		return nil
	}

	label := s.LabelPropForKind(ctx, kind)
	autoTags := domain.AutoTagsForKind(kind)

	type preparedItem struct {
		id         string
		cleanProps map[string]any
		head       domain.Record
		tagged     *taggedWrite
		now        time.Time
	}
	prepped := make([]preparedItem, 0, len(missing))
	for _, it := range missing {
		cleanProps := make(map[string]any, len(it.props))
		maps.Copy(cleanProps, it.props)
		tagged := s.readTags(ctx, kind, cleanProps)
		cleanProps = tagged.write()
		if kind == "task" {
			NewTaskText(cleanProps)
		}
		if _, explicitTags := cleanProps["tags"]; !explicitTags && len(autoTags) > 0 {
			cleanProps["tags"] = autoTags
		}
		tagged.fillNew(cleanProps)
		now := madeAt(ctx, domain.Ref{Kind: kind, ID: it.id}, time.Now().UTC())
		head := domain.Record{Kind: kind, ID: it.id, CreatedAt: now, UpdatedAt: now}
		if err := tagged.fillCore(&head); err != nil {
			return err
		}
		id := head.ID
		if strings.TrimSpace(id) == "" {
			id = domain.NewID(kind)
		}
		if _, explicit := cleanProps[label]; !explicit {
			cleanProps[label] = domain.Record{Kind: kind, ID: id, Props: cleanProps}.DerivedLabel()
		}
		if err := s.guardNew(ctx, kind, id, cleanProps); err != nil {
			return err
		}
		if kind == "task" {
			optimistic.StampCompleted(false, cleanProps, cleanProps, now)
		}
		if kind == "pane" {
			optimistic.StampRunStatusSince(domain.Record{}, cleanProps, now)
		}
		stampSetBy(kind, nil, cleanProps, cleanProps)
		stampPageNews(ctx, kind, nil, cleanProps, cleanProps, now)
		prepped = append(prepped, preparedItem{
			id:         id,
			cleanProps: cleanProps,
			head:       head,
			tagged:     tagged,
			now:        now,
		})
	}

	s.mu.Lock()
	db, err := s.openDBLocked()
	if err != nil {
		s.mu.Unlock()
		return err
	}
	var schema domain.NounSchema
	if nRec, err := s.getLocked(ctx, domain.Ref{Kind: "noun", ID: kind}); err == nil {
		schema = s.nounSchemaLocked(ctx, nRec)
	}
	hasRefs := schemaHasRefs(schema)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	// Re-read existing IDs once inside the transaction so concurrent writers cannot collide.
	inTxExisting, err := existingIDsFrom(ctx, tx, kind)
	if err != nil {
		_ = tx.Rollback()
		s.mu.Unlock()
		return err
	}
	recStmt, err := tx.PrepareContext(ctx, `INSERT INTO records(kind, id, props_json, created_at, updated_at, epoch) VALUES(?, ?, ?, ?, ?, ?)`)
	if err != nil {
		_ = tx.Rollback()
		s.mu.Unlock()
		return err
	}
	evStmt, err := tx.PrepareContext(ctx, `INSERT INTO events(ts, kind, ref_kind, ref_id, payload_json) VALUES(?, ?, ?, ?, ?)`)
	if err != nil {
		_ = recStmt.Close()
		_ = tx.Rollback()
		s.mu.Unlock()
		return err
	}

	type createdItem struct {
		rec    domain.Record
		ev     domain.Event
		links  []domain.Event
		tagged *taggedWrite
	}
	created := make([]createdItem, 0, len(prepped))
	auto := ctx.Value(automaticKey{}) != nil
	for _, p := range prepped {
		if inTxExisting[p.id] {
			continue
		}
		inTxExisting[p.id] = true
		callerpane.Stamp(ctx, schema, kind, p.cleanProps)
		s.redactPropsLocked(ctx, kind, p.cleanProps)
		raw, err := s.prepareCreateLocked(ctx, db, kind, p.cleanProps)
		if err != nil {
			_ = evStmt.Close()
			_ = recStmt.Close()
			_ = tx.Rollback()
			s.mu.Unlock()
			return err
		}
		ep := s.moveEpochLocked(wrote(domain.Ref{Kind: kind, ID: p.id}))
		if _, err := recStmt.ExecContext(ctx,
			kind, p.id, string(raw), p.head.CreatedAt.Format(time.RFC3339Nano), p.head.UpdatedAt.Format(time.RFC3339Nano), ep,
		); err != nil {
			_ = evStmt.Close()
			_ = recStmt.Close()
			_ = tx.Rollback()
			s.mu.Unlock()
			return fmt.Errorf("insert %s:%s: %w", kind, p.id, err)
		}
		rec := domain.Record{ID: p.id, Kind: kind, Props: p.cleanProps, CreatedAt: p.head.CreatedAt, UpdatedAt: p.head.UpdatedAt, Epoch: ep}
		if hasRefs {
			if err := syncRefRelationsTx(ctx, tx, rec, schema, p.now); err != nil {
				_ = evStmt.Close()
				_ = recStmt.Close()
				_ = tx.Rollback()
				s.mu.Unlock()
				return err
			}
		}
		links, err := s.linkStepTx(ctx, tx, domain.Record{}, rec)
		if err != nil {
			_ = evStmt.Close()
			_ = recStmt.Close()
			_ = tx.Rollback()
			s.mu.Unlock()
			return err
		}
		ev, err := s.appendPreparedEventTx(ctx, tx, evStmt, "record.created", rec.Ref(), map[string]any{"after": rec}, auto)
		if err != nil {
			_ = evStmt.Close()
			_ = recStmt.Close()
			_ = tx.Rollback()
			s.mu.Unlock()
			return err
		}
		created = append(created, createdItem{rec: rec, ev: ev, links: links, tagged: p.tagged})
	}
	_ = evStmt.Close()
	_ = recStmt.Close()
	if err := s.commitLocked(tx); err != nil {
		s.mu.Unlock()
		return err
	}
	s.mu.Unlock()

	if len(created) > 0 {
		s.published(context.Background())
		s.subMu.RLock()
		subs := make([]func(domain.Event), 0, len(s.subscribers))
		for _, fn := range s.subscribers {
			subs = append(subs, fn)
		}
		s.subMu.RUnlock()
		for _, c := range created {
			if c.ev.Ref == readConnections {
				s.sizeReadPool(context.Background())
			}
			for _, fn := range subs {
				fn(c.ev)
				for _, link := range c.links {
					fn(link)
				}
			}
			if kind == "noun" {
				_, _, _ = s.EnsureNounTailor(ctx, c.rec)
			}
			s.makeByTags(ctx, c.tagged, c.rec)
			callerpane.Note(ctx, schema, c.rec)
		}
	}
	return nil
}

func (s *Store) appendPreparedEventTx(ctx context.Context, tx *sql.Tx, stmt *sql.Stmt, kind string, ref domain.Ref, payload map[string]any, auto bool) (domain.Event, error) {
	now := time.Now().UTC()
	if auto {
		payload["automatic"] = true
	} else {
		markAutomatic(ctx, payload)
	}
	markOrigin(ctx, payload)
	raw, err := json.Marshal(payload)
	if err != nil {
		return domain.Event{}, err
	}
	res, err := stmt.ExecContext(ctx, now.Format(time.RFC3339Nano), kind, ref.Kind, ref.ID, string(raw))
	if err != nil {
		return domain.Event{}, err
	}
	seq, _ := res.LastInsertId()
	s.outside.stageEvent(tx, seq)
	ev := domain.Event{Seq: seq, Timestamp: now, Kind: kind, Ref: ref, Payload: payload}
	if !auto {
		if err := s.recordUndoEventTx(ctx, tx, ev); err != nil {
			return domain.Event{}, err
		}
	}
	return ev, nil
}
