package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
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

func (s *Store) ensureBuiltinNouns(ctx context.Context) error {
	allNouns := slices.Concat(nounsInFiles(), []domain.NounSchema{checkInNoun(), dataVersionNoun()})
	items := make([]seedItem, 0, len(allNouns))
	for _, n := range allNouns {
		if n.Kind == "decision" {
			continue
		}
		props := map[string]any{
			"title": n.Plural, "labelProp": n.EffectiveLabelProp(), "plural": n.Plural, "icon": n.Icon, "color": n.Color,
			"description": n.Description, "minorMode": n.MinorMode, "parentProp": n.ParentProp, "columns": n.Columns, "properties": n.Properties,
		}
		if n.OpensOn != "" {
			props[domain.OpensOnProp] = n.OpensOn
		}
		if len(n.Also) > 0 {
			props["also"] = n.Also
		}
		items = append(items, seedItem{id: n.Kind, props: props})
	}
	return s.ensureBulk(ctx, "noun", items)
}

func (s *Store) nounMap(ctx context.Context) (map[string]domain.Record, error) {
	list, err := s.List(ctx, domain.Query{Kind: "noun"})
	if err != nil {
		return nil, err
	}
	out := make(map[string]domain.Record, len(list))
	for _, rec := range list {
		out[rec.ID] = rec
	}
	return out, nil
}

func (s *Store) appendNounPropSpecs(ctx context.Context, nounsByID map[string]domain.Record, pending map[string][]map[string]any) error {
	for nounID, specs := range pending {
		nRec := nounsByID[nounID]
		rawProps, ok := nRec.Props["properties"].([]any)
		if !ok {
			continue
		}
		for _, spec := range specs {
			rawProps = append(rawProps, spec)
		}
		updated, err := s.Patch(ctx, nRec.Ref(), map[string]any{"properties": rawProps})
		if lockedOut(err) != nil {
			return lockedOut(err)
		}
		if err == nil {
			nounsByID[nounID] = updated
		}
	}
	return nil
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

// bulkInsertRows caps rows per multi-row SQLite INSERT so bind parameters stay
// well below SQLITE_MAX_VARIABLE_NUMBER while minimizing per-row VDBE overhead.
const bulkInsertRows = 100

// ensureBulk creates every missing item of kind inside a single SQLite transaction,
// preserving the exact same normalization, relation sync, event/undo logging, and
// notification semantics as repeated ensure() calls without per-record transaction overhead.
func (s *Store) ensureBulk(ctx context.Context, kind string, items []seedItem) error {
	_, err := s.ensureBulkCounted(ctx, kind, items)
	return err
}

func (s *Store) ensureBulkCounted(ctx context.Context, kind string, items []seedItem) (int, error) {
	if len(items) == 0 {
		return 0, nil
	}
	if err := refuseSideNouns(kind); err != nil {
		return 0, err
	}
	existing, err := s.existingIDs(ctx, kind)
	if err != nil {
		return 0, err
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
		return 0, nil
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
			return 0, err
		}
		id := head.ID
		if strings.TrimSpace(id) == "" {
			id = domain.NewID(kind)
		}
		if _, explicit := cleanProps[label]; !explicit {
			cleanProps[label] = domain.Record{Kind: kind, ID: id, Props: cleanProps}.DerivedLabel()
		}
		if err := s.guardNew(ctx, kind, id, cleanProps); err != nil {
			return 0, err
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
		return 0, err
	}
	var schema domain.NounSchema
	if nRec, err := s.getLocked(ctx, domain.Ref{Kind: "noun", ID: kind}); err == nil {
		schema = s.nounSchemaLocked(ctx, nRec)
	}
	needSyncRefs := schemaHasRefs(schema) && kind != "noun" && kind != "binding"
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		s.mu.Unlock()
		return 0, err
	}
	// Re-read existing IDs once inside the transaction so concurrent writers cannot collide.
	inTxExisting, err := existingIDsFrom(ctx, tx, kind)
	if err != nil {
		_ = tx.Rollback()
		s.mu.Unlock()
		return 0, err
	}

	var rules captureSpec
	var autoByID map[string]map[refEdge]string
	if needSyncRefs {
		if slices.Contains(captureDefaults.Kinds, kind) {
			var dedupe bool
			rules, dedupe, err = (tables{from: tx}).captureRules(ctx)
			if err != nil {
				_ = tx.Rollback()
				s.mu.Unlock()
				return 0, err
			}
			if !dedupe {
				rules = captureSpec{}
			}
		}
		autoByID, err = autoEdgesForKindTx(ctx, tx, kind)
		if err != nil {
			_ = tx.Rollback()
			s.mu.Unlock()
			return 0, err
		}
	}

	pending := make([]bulkPendingInsert, 0, len(prepped))
	for _, p := range prepped {
		if inTxExisting[p.id] {
			continue
		}
		inTxExisting[p.id] = true
		callerpane.Stamp(ctx, schema, kind, p.cleanProps)
		s.redactPropsLocked(ctx, kind, p.cleanProps)
		raw, err := s.prepareCreateLocked(ctx, db, kind, p.cleanProps)
		if err != nil {
			_ = tx.Rollback()
			s.mu.Unlock()
			return 0, err
		}
		ep := s.moveEpochLocked(wrote(domain.Ref{Kind: kind, ID: p.id}))
		rec := domain.Record{ID: p.id, Kind: kind, Props: p.cleanProps, CreatedAt: p.head.CreatedAt, UpdatedAt: p.head.UpdatedAt, Epoch: ep}
		pending = append(pending, bulkPendingInsert{rec: rec, raw: string(raw), now: p.now, tagged: p.tagged})
	}

	if err := insertRecordsBatchTx(ctx, tx, kind, pending); err != nil {
		_ = tx.Rollback()
		s.mu.Unlock()
		return 0, err
	}

	created := make([]bulkCreatedItem, len(pending))
	for i, item := range pending {
		if needSyncRefs {
			if err := syncRefsWithSavedTx(ctx, tx, item.rec, schema, item.now, rules, autoByID[item.rec.ID]); err != nil {
				_ = tx.Rollback()
				s.mu.Unlock()
				return 0, err
			}
		}
		var links []domain.Event
		if kind == "step" {
			links, err = s.linkStepTx(ctx, tx, domain.Record{}, item.rec)
			if err != nil {
				_ = tx.Rollback()
				s.mu.Unlock()
				return 0, err
			}
		}
		created[i] = bulkCreatedItem{rec: item.rec, links: links, tagged: item.tagged}
	}

	if err := s.insertEventsBatchTx(ctx, tx, created); err != nil {
		_ = tx.Rollback()
		s.mu.Unlock()
		return 0, err
	}

	if err := s.commitLocked(tx); err != nil {
		s.mu.Unlock()
		return 0, err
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
		var createdNouns []domain.Record
		if kind == "noun" {
			createdNouns = make([]domain.Record, 0, len(created))
		}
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
				createdNouns = append(createdNouns, c.rec)
			}
			s.makeByTags(ctx, c.tagged, c.rec)
			callerpane.Note(ctx, schema, c.rec)
		}
		if len(createdNouns) > 0 {
			s.ensureNounTailors(ctx, createdNouns)
		}
	}
	return len(created), nil
}

type bulkPendingInsert struct {
	rec    domain.Record
	raw    string
	now    time.Time
	tagged *taggedWrite
}

type bulkCreatedItem struct {
	rec    domain.Record
	ev     domain.Event
	links  []domain.Event
	tagged *taggedWrite
}

func insertRecordsBatchTx(ctx context.Context, tx *sql.Tx, kind string, pending []bulkPendingInsert) error {
	const prefix = `INSERT INTO records(kind, id, props_json, created_at, updated_at, epoch) VALUES `
	var stmt *sql.Stmt
	if len(pending) >= bulkInsertRows {
		var err error
		if stmt, err = tx.PrepareContext(ctx, multiRowInsertSQL(prefix, `(?,?,?,?,?,?)`, bulkInsertRows, "")); err != nil {
			return err
		}
		defer stmt.Close()
	}
	for start := 0; start < len(pending); start += bulkInsertRows {
		chunk := pending[start:min(start+bulkInsertRows, len(pending))]
		args := make([]any, 0, len(chunk)*6)
		for _, item := range chunk {
			args = append(args, kind, item.rec.ID, item.raw, item.rec.CreatedAt.Format(time.RFC3339Nano), item.rec.UpdatedAt.Format(time.RFC3339Nano), item.rec.Epoch)
		}
		var err error
		if len(chunk) == bulkInsertRows && stmt != nil {
			_, err = stmt.ExecContext(ctx, args...)
		} else {
			_, err = tx.ExecContext(ctx, multiRowInsertSQL(prefix, `(?,?,?,?,?,?)`, len(chunk), ""), args...)
		}
		if err != nil {
			return fmt.Errorf("bulk insert %s: %w", kind, err)
		}
	}
	return nil
}

func (s *Store) insertEventsBatchTx(ctx context.Context, tx *sql.Tx, created []bulkCreatedItem) error {
	const prefix = `INSERT INTO events(ts, kind, ref_kind, ref_id, payload_json) VALUES `
	auto := ctx.Value(automaticKey{}) != nil
	needSeq := !auto || s.outside.isNoting() || s.hasSubscribers()
	suffix := ""
	if needSeq {
		suffix = ` RETURNING seq`
	}
	var stmt *sql.Stmt
	if len(created) >= bulkInsertRows {
		var err error
		if stmt, err = tx.PrepareContext(ctx, multiRowInsertSQL(prefix, `(?,?,?,?,?)`, bulkInsertRows, suffix)); err != nil {
			return err
		}
		defer stmt.Close()
	}
	for start := 0; start < len(created); start += bulkInsertRows {
		chunk := created[start:min(start+bulkInsertRows, len(created))]
		now := time.Now().UTC()
		ts := now.Format(time.RFC3339Nano)
		args := make([]any, 0, len(chunk)*5)
		payloads := make([]map[string]any, len(chunk))
		for i := range chunk {
			payload := map[string]any{"after": chunk[i].rec}
			if auto {
				payload["automatic"] = true
			} else {
				markAutomatic(ctx, payload)
			}
			markOrigin(ctx, payload)
			raw, err := json.Marshal(payload)
			if err != nil {
				return err
			}
			payloads[i] = payload
			args = append(args, ts, "record.created", chunk[i].rec.Kind, chunk[i].rec.ID, string(raw))
		}
		if !needSeq {
			var err error
			if len(chunk) == bulkInsertRows && stmt != nil {
				_, err = stmt.ExecContext(ctx, args...)
			} else {
				_, err = tx.ExecContext(ctx, multiRowInsertSQL(prefix, `(?,?,?,?,?)`, len(chunk), ""), args...)
			}
			if err != nil {
				return err
			}
			for i := range chunk {
				chunk[i].ev = domain.Event{Timestamp: now, Kind: "record.created", Ref: chunk[i].rec.Ref(), Payload: payloads[i]}
			}
			continue
		}
		var (
			rows *sql.Rows
			err  error
		)
		if len(chunk) == bulkInsertRows && stmt != nil {
			rows, err = stmt.QueryContext(ctx, args...)
		} else {
			rows, err = tx.QueryContext(ctx, multiRowInsertSQL(prefix, `(?,?,?,?,?)`, len(chunk), suffix), args...)
		}
		if err != nil {
			return err
		}
		idx := 0
		for rows.Next() {
			var seq int64
			if err := rows.Scan(&seq); err != nil {
				_ = rows.Close()
				return err
			}
			s.outside.stageEvent(tx, seq)
			chunk[idx].ev = domain.Event{Seq: seq, Timestamp: now, Kind: "record.created", Ref: chunk[idx].rec.Ref(), Payload: payloads[idx]}
			idx++
		}
		rerr := rows.Err()
		_ = rows.Close()
		if rerr != nil {
			return rerr
		}
		if !auto {
			for i := range chunk {
				if err := s.recordUndoEventTx(ctx, tx, chunk[i].ev); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func multiRowInsertSQL(prefix, row string, count int, suffix string) string {
	var qb strings.Builder
	qb.Grow(len(prefix) + count*(len(row)+1) + len(suffix))
	qb.WriteString(prefix)
	for i := 0; i < count; i++ {
		if i > 0 {
			qb.WriteByte(',')
		}
		qb.WriteString(row)
	}
	qb.WriteString(suffix)
	return qb.String()
}
