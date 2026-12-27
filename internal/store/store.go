package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"bright/internal/domain"

	_ "modernc.org/sqlite"
)

// ErrNotFound is returned when a requested record does not exist.
var ErrNotFound = errors.New("record not found")

// ErrClosed is returned when a Store method is called after Close.
var ErrClosed = errors.New("store closed")

// Store is a strictly encapsulated, zero-migration universal entity-property-relation
// store backed by SQLite in WAL mode. All fields are private; interaction happens
// solely through methods.
type Store struct {
	mu          sync.RWMutex
	db          *sql.DB
	path        string
	epoch       atomic.Int64
	subMu       sync.RWMutex
	subscribers map[int]func(domain.Event)
	nextSubID   int
	outside     outsideWatch
	changes     changeLog
	guards      writeGuards
}

// Open initializes (or creates) a zero-migration SQLite store at path.
// Pass ":memory:" for an ephemeral in-memory database.
func Open(path string) (*Store, error) {
	if path != ":memory:" && !strings.HasPrefix(path, "file:") {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, fmt.Errorf("create store dir: %w", err)
		}
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// Single writer pool prevents SQLITE_BUSY under concurrent UI + pipeline + MCP access.
	db.SetMaxOpenConns(1)

	s := &Store{
		db:          db,
		path:        path,
		subscribers: make(map[int]func(domain.Event)),
	}
	if err := s.initSchema(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the underlying database connection.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil
	}
	err := s.db.Close()
	s.db = nil
	return err
}

func (s *Store) openDBLocked() (*sql.DB, error) {
	if s.db == nil {
		return nil, ErrClosed
	}
	return s.db, nil
}

// Path returns the configured database path.
func (s *Store) Path() string {
	return s.path
}

// Epoch returns the monotonically increasing write epoch for cache invalidation.
func (s *Store) Epoch() int64 {
	return s.epoch.Load()
}

// BumpEpoch advances the local store epoch when an out-of-process writer (e.g. bright daemon)
// notifies this client that SQLite WAL state has changed. Nobody knows then what is another, so
// who shows the data reads all of them again.
func (s *Store) BumpEpoch() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.moveEpochBlindLocked()
}

// Subscribe registers a callback invoked after every committed mutation event.
// It returns an unsubscribe function.
func (s *Store) Subscribe(fn func(domain.Event)) func() {
	s.subMu.Lock()
	id := s.nextSubID
	s.nextSubID++
	s.subscribers[id] = fn
	s.subMu.Unlock()
	return func() {
		s.subMu.Lock()
		delete(s.subscribers, id)
		s.subMu.Unlock()
	}
}

func (s *Store) initSchema() error {
	pragmas := []string{
		`PRAGMA journal_mode=WAL;`,
		`PRAGMA synchronous=NORMAL;`,
		`PRAGMA busy_timeout=5000;`,
		`PRAGMA foreign_keys=ON;`,
		fmt.Sprintf(`PRAGMA journal_size_limit=%d;`, journalLimit),
	}
	for _, p := range pragmas {
		if _, err := s.db.Exec(p); err != nil {
			return fmt.Errorf("pragma %s: %w", p, err)
		}
	}
	ddl := `
CREATE TABLE IF NOT EXISTS records (
	kind       TEXT NOT NULL,
	id         TEXT NOT NULL,
	props_json TEXT NOT NULL DEFAULT '{}',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	epoch      INTEGER NOT NULL DEFAULT 1,
	PRIMARY KEY (kind, id)
);
CREATE INDEX IF NOT EXISTS idx_records_kind_updated ON records(kind, updated_at DESC);

CREATE TABLE IF NOT EXISTS relations (
	from_kind  TEXT NOT NULL,
	from_id    TEXT NOT NULL,
	edge       TEXT NOT NULL,
	to_kind    TEXT NOT NULL,
	to_id      TEXT NOT NULL,
	meta_json  TEXT NOT NULL DEFAULT '{}',
	created_at TEXT NOT NULL,
	PRIMARY KEY (from_kind, from_id, edge, to_kind, to_id)
);
CREATE INDEX IF NOT EXISTS idx_relations_to ON relations(to_kind, to_id, edge);

CREATE TABLE IF NOT EXISTS events (
	seq          INTEGER PRIMARY KEY AUTOINCREMENT,
	ts           TEXT NOT NULL,
	kind         TEXT NOT NULL,
	ref_kind     TEXT NOT NULL,
	ref_id       TEXT NOT NULL,
	payload_json TEXT NOT NULL DEFAULT '{}'
);
CREATE INDEX IF NOT EXISTS idx_events_ref ON events(ref_kind, ref_id, seq);
CREATE INDEX IF NOT EXISTS idx_events_undone ON events(seq) WHERE kind = 'record.undone';
`
	if _, err := s.db.Exec(ddl + signalSchema + messageSchema + checkSchema + topicSortSchema + summaryCallSchema + summaryAskSchema + aiCallSchema + historyRunSchema + sourceReadSchema + sourceDetailSchema + checkInSchema); err != nil {
		return fmt.Errorf("init schema: %w", err)
	}
	if err := addOkayPane(s.db); err != nil {
		return err
	}
	if err := addAIUse(s.db); err != nil {
		return err
	}
	if err := addSummaryTexts(s.db); err != nil {
		return err
	}
	var maxEpoch sql.NullInt64
	if err := s.db.QueryRow(`SELECT MAX(epoch) FROM records`).Scan(&maxEpoch); err == nil && maxEpoch.Valid {
		s.epoch.Store(maxEpoch.Int64)
	}
	s.changes.begin(s.epoch.Load())
	return nil
}

// Create inserts a new record of any kind (even a kind never seen before — zero migrations).
// If id is empty, a short readable unique ID is generated.
func (s *Store) Create(ctx context.Context, kind, id string, props map[string]any) (domain.Record, error) {
	kind = strings.TrimSpace(kind)
	if kind == "" {
		return domain.Record{}, errors.New("kind is required")
	}
	cleanProps := make(map[string]any, len(props))
	maps.Copy(cleanProps, props)
	tagged := s.readTags(ctx, kind, cleanProps)
	cleanProps = tagged.write()
	if kind == "task" {
		normalizeNewTaskProps(cleanProps)
	}
	if _, explicitTags := cleanProps["tags"]; !explicitTags {
		if autoTags := domain.AutoTagsForKind(kind); len(autoTags) > 0 {
			cleanProps["tags"] = autoTags
		}
	}
	tagged.fillNew(cleanProps)
	now := time.Now().UTC()
	head := domain.Record{Kind: kind, ID: id, CreatedAt: now, UpdatedAt: now}
	if err := tagged.fillCore(&head); err != nil {
		return domain.Record{}, err
	}
	if id = head.ID; head.Kind != kind {
		if kind = head.Kind; kind == "task" {
			normalizeNewTaskProps(cleanProps)
		}
	}
	if strings.TrimSpace(id) == "" {
		if kind == "pane" {
			var err error
			if id, err = s.NewPaneID(ctx); err != nil {
				return domain.Record{}, err
			}
		} else {
			id = domain.NewID(kind)
		}
	}
	label := s.LabelPropForKind(ctx, kind)
	if _, explicit := cleanProps[label]; !explicit {
		cleanProps[label] = domain.Record{Kind: kind, ID: id, Props: cleanProps}.DerivedLabel()
	}
	if err := s.guardNew(ctx, kind, id, cleanProps); err != nil {
		return domain.Record{}, err
	}
	if kind == "task" {
		stampTaskCompletedAt(false, cleanProps, cleanProps, now)
	}
	stampSetBy(kind, nil, cleanProps, cleanProps)
	stampPageNews(ctx, kind, nil, cleanProps, cleanProps, now)
	s.mu.Lock()
	db, err := s.openDBLocked()
	if err != nil {
		s.mu.Unlock()
		return domain.Record{}, err
	}
	raw, err := s.prepareCreateLocked(ctx, db, kind, cleanProps)
	if err != nil {
		s.mu.Unlock()
		return domain.Record{}, err
	}
	var schema domain.NounSchema
	if nRec, err := s.getLocked(ctx, domain.Ref{Kind: "noun", ID: kind}); err == nil {
		schema = s.nounSchemaLocked(ctx, nRec)
	}
	ep := s.moveEpochLocked(wrote(domain.Ref{Kind: kind, ID: id}))
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		s.mu.Unlock()
		return domain.Record{}, err
	}
	_, err = tx.ExecContext(ctx,
		`INSERT INTO records(kind, id, props_json, created_at, updated_at, epoch) VALUES(?, ?, ?, ?, ?, ?)`,
		kind, id, string(raw), head.CreatedAt.Format(time.RFC3339Nano), head.UpdatedAt.Format(time.RFC3339Nano), ep,
	)
	if err != nil {
		_ = tx.Rollback()
		s.mu.Unlock()
		return domain.Record{}, fmt.Errorf("insert %s:%s: %w", kind, id, err)
	}
	rec := domain.Record{
		ID:        id,
		Kind:      kind,
		Props:     cleanProps,
		CreatedAt: head.CreatedAt,
		UpdatedAt: head.UpdatedAt,
		Epoch:     ep,
	}
	if err := syncRefRelationsTx(ctx, tx, rec, schema, now); err != nil {
		_ = tx.Rollback()
		s.mu.Unlock()
		return domain.Record{}, err
	}
	links, err := s.linkStepTx(ctx, tx, domain.Record{}, rec)
	if err != nil {
		_ = tx.Rollback()
		s.mu.Unlock()
		return domain.Record{}, err
	}
	ev, err := s.appendEventTx(ctx, tx, "record.created", rec.Ref(), map[string]any{
		"after": rec,
	})
	if err != nil {
		_ = tx.Rollback()
		s.mu.Unlock()
		return domain.Record{}, err
	}
	if err := s.commitLocked(tx); err != nil {
		s.mu.Unlock()
		return domain.Record{}, err
	}
	s.mu.Unlock()

	s.notify(ev)
	for _, link := range links {
		s.notify(link)
	}
	if paneID := rec.StringProp("paneId"); kind == "turn" && paneID != "" {
		// The turn is saved; a failure here is corrected by the next pane update.
		_, _ = s.SettleTurns(ctx, paneID)
	}
	if kind == "noun" {
		_, _, _ = s.EnsureNounTailor(ctx, rec)
	}
	s.makeByTags(ctx, tagged, rec)
	return rec.Clone(), nil
}

// Upsert creates the record if missing or merges props into it if present.
func (s *Store) Upsert(ctx context.Context, kind, id string, props map[string]any) (domain.Record, error) {
	if _, err := s.Get(ctx, domain.Ref{Kind: kind, ID: id}); err != nil {
		if errors.Is(err, ErrNotFound) {
			rec, cerr := s.Create(ctx, kind, id, props)
			if cerr != nil && strings.Contains(cerr.Error(), "UNIQUE constraint failed") {
				return s.Patch(ctx, domain.Ref{Kind: kind, ID: id}, props)
			}
			return rec, cerr
		}
		return domain.Record{}, err
	}
	return s.Patch(ctx, domain.Ref{Kind: kind, ID: id}, props)
}

// Get retrieves a single record by Ref.
func (s *Store) Get(ctx context.Context, ref domain.Ref) (domain.Record, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.getLocked(ctx, ref)
}

func (s *Store) getLocked(ctx context.Context, ref domain.Ref) (domain.Record, error) {
	rec, _, err := s.readLocked(ctx, ref)
	return rec, err
}

// Archive soft-archives a record by setting ordinary inspectable properties (`archived`
// and `archivedAt`) while preserving all record data and relations. Undoable via Undo.
func (s *Store) Archive(ctx context.Context, ref domain.Ref) (domain.Record, error) {
	return s.Patch(ctx, ref, map[string]any{
		"archived":   true,
		"archivedAt": time.Now().UTC().Format(time.RFC3339),
	})
}

// Unarchive restores a previously archived record back to active views.
func (s *Store) Unarchive(ctx context.Context, ref domain.Ref) (domain.Record, error) {
	return s.Patch(ctx, ref, map[string]any{
		"archived":   false,
		"archivedAt": "",
	})
}

// Delete removes a record and all incident relations atomically.
func (s *Store) Delete(ctx context.Context, ref domain.Ref) error {
	s.mu.Lock()
	before, err := s.getLocked(ctx, ref)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	ref = before.Ref()
	incidentRels, _ := s.relatedLocked(ctx, ref)
	db, err := s.openDBLocked()
	if err != nil {
		s.mu.Unlock()
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM records WHERE kind=? AND id=?`, ref.Kind, ref.ID); err != nil {
		_ = tx.Rollback()
		s.mu.Unlock()
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM relations WHERE (from_kind=? AND from_id=?) OR (to_kind=? AND to_id=?)`,
		ref.Kind, ref.ID, ref.Kind, ref.ID,
	); err != nil {
		_ = tx.Rollback()
		s.mu.Unlock()
		return err
	}
	s.moveEpochLocked(replaced(ref))
	ev, err := s.appendEventTx(ctx, tx, "record.deleted", ref, map[string]any{
		"before":    before,
		"relations": incidentRels,
	})
	if err != nil {
		_ = tx.Rollback()
		s.mu.Unlock()
		return err
	}
	if err := s.commitLocked(tx); err != nil {
		s.mu.Unlock()
		return err
	}
	s.mu.Unlock()

	s.notify(ev)
	return nil
}

// List queries records matching optional kind, search text, property filters, and sort order.
func (s *Store) List(ctx context.Context, q domain.Query) ([]domain.Record, error) {
	if len(q.Conditions) > 0 || len(q.Sorts) > 0 {
		return s.QueryRecords(ctx, q)
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	db, err := s.openDBLocked()
	if err != nil {
		return nil, err
	}
	var rows *sql.Rows
	if q.Kind != "" {
		rows, err = db.QueryContext(ctx,
			`SELECT kind, id, props_json, created_at, updated_at, epoch FROM records WHERE kind=? ORDER BY updated_at DESC`,
			q.Kind,
		)
	} else {
		rows, err = db.QueryContext(ctx,
			`SELECT kind, id, props_json, created_at, updated_at, epoch FROM records ORDER BY kind ASC, updated_at DESC`,
		)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.Record
	for rows.Next() {
		var kind, id, raw, createdStr, updatedStr string
		var ep int64
		if err := rows.Scan(&kind, &id, &raw, &createdStr, &updatedStr, &ep); err != nil {
			return nil, err
		}
		rec, err := decodeRecord(kind, id, raw, createdStr, updatedStr, ep)
		if err != nil {
			return nil, err
		}
		if !q.MatchesFilters(rec) {
			continue
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return arrange(q, out, func(kind string) string {
		noun, _ := s.getLocked(ctx, domain.Ref{Kind: "noun", ID: kind})
		return noun.NounSchema().EffectiveLabelProp()
	}), nil
}

// arrange searches, sorts and cuts records that passed the filters of q and are in the order of
// the table. It uses recs itself. labelOf is the property that names a record of a kind.
func arrange(q domain.Query, recs []domain.Record, labelOf func(kind string) string) []domain.Record {
	if search := domain.CompileFilterMode(q.Mode, q.Search); !search.IsEmpty() {
		labels := map[string]string{}
		scores := map[domain.Ref]int{}
		found := recs[:0]
		for _, rec := range recs {
			if labels[rec.Kind] == "" {
				labels[rec.Kind] = labelOf(rec.Kind)
			}
			if score, ok := search.MatchRecord(rec, labels[rec.Kind]); ok {
				found = append(found, rec)
				scores[rec.Ref()] = score
			}
		}
		recs = found
		if q.SortBy == "" {
			sort.SliceStable(recs, func(i, j int) bool { return scores[recs[i].Ref()] > scores[recs[j].Ref()] })
		}
	}
	if q.SortBy != "" {
		sort.SliceStable(recs, func(i, j int) bool {
			a := strings.ToLower(recs[i].StringProp(q.SortBy))
			b := strings.ToLower(recs[j].StringProp(q.SortBy))
			if q.Desc {
				return a > b
			}
			return a < b
		})
	}
	if q.Limit > 0 && len(recs) > q.Limit {
		recs = recs[:q.Limit]
	}
	return recs
}

// Kinds returns every distinct noun kind currently present across schemas and records.
func (s *Store) Kinds(ctx context.Context) ([]string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	db, err := s.openDBLocked()
	if err != nil {
		return nil, err
	}
	seen := map[string]struct{}{}
	rows, err := db.QueryContext(ctx, `SELECT DISTINCT kind FROM records`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err == nil && k != "" {
			seen[k] = struct{}{}
		}
	}
	rows.Close()

	// Include declared noun schemas even if they have 0 instances yet.
	nRows, err := db.QueryContext(ctx, `SELECT id FROM records WHERE kind='noun'`)
	if err == nil {
		for nRows.Next() {
			var id string
			if err := nRows.Scan(&id); err == nil && id != "" {
				seen[id] = struct{}{}
			}
		}
		nRows.Close()
	}

	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out, nil
}

// CountByKind returns a map of active (non-archived) record counts per kind.
func (s *Store) CountByKind(ctx context.Context) (map[string]int, error) {
	return s.CountByKindOptions(ctx, false)
}

// CountByKindOptions returns a map of record counts per kind, optionally including archived records.
func (s *Store) CountByKindOptions(ctx context.Context, includeArchived bool) (map[string]int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	db, err := s.openDBLocked()
	if err != nil {
		return nil, err
	}
	if includeArchived {
		rows, err := db.QueryContext(ctx, `SELECT kind, COUNT(*) FROM records GROUP BY kind`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		counts := map[string]int{}
		for rows.Next() {
			var k string
			var n int
			if err := rows.Scan(&k, &n); err != nil {
				return nil, err
			}
			counts[k] = n
		}
		return counts, rows.Err()
	}
	rows, err := db.QueryContext(ctx, `SELECT kind, id, props_json, created_at, updated_at, epoch FROM records`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := map[string]int{}
	for rows.Next() {
		var kind, id, raw, createdStr, updatedStr string
		var ep int64
		if err := rows.Scan(&kind, &id, &raw, &createdStr, &updatedStr, &ep); err != nil {
			return nil, err
		}
		rec, err := decodeRecord(kind, id, raw, createdStr, updatedStr, ep)
		if err != nil {
			return nil, err
		}
		if rec.BoolProp("archived") {
			continue
		}
		counts[kind]++
	}
	return counts, rows.Err()
}

// Relate creates a directed typed edge between two records. Relating what is already related
// with the same data writes nothing.
func (s *Store) Relate(ctx context.Context, from domain.Ref, edge string, to domain.Ref, meta map[string]any) (domain.Relation, error) {
	edge = strings.TrimSpace(edge)
	if from.IsZero() || to.IsZero() || edge == "" {
		return domain.Relation{}, errors.New("from, edge, and to are required")
	}
	if meta == nil {
		meta = map[string]any{}
	}
	raw, err := json.Marshal(meta)
	if err != nil {
		return domain.Relation{}, err
	}
	now := time.Now().UTC()

	s.mu.Lock()
	db, err := s.openDBLocked()
	if err != nil {
		s.mu.Unlock()
		return domain.Relation{}, err
	}
	from, to = s.movedLocked(ctx, from), s.movedLocked(ctx, to)
	if made, ok := sameRelation(ctx, db, from, edge, to, string(raw)); ok {
		s.mu.Unlock()
		return domain.Relation{From: from, Edge: edge, To: to, Meta: meta, CreatedAt: made}, nil
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		s.mu.Unlock()
		return domain.Relation{}, err
	}
	_, err = tx.ExecContext(ctx,
		`INSERT OR REPLACE INTO relations(from_kind, from_id, edge, to_kind, to_id, meta_json, created_at) VALUES(?, ?, ?, ?, ?, ?, ?)`,
		from.Kind, from.ID, edge, to.Kind, to.ID, string(raw), now.Format(time.RFC3339Nano),
	)
	if err != nil {
		_ = tx.Rollback()
		s.mu.Unlock()
		return domain.Relation{}, err
	}
	s.moveEpochLocked(linked(from))
	rel := domain.Relation{From: from, Edge: edge, To: to, Meta: meta, CreatedAt: now}
	ev, err := s.appendEventTx(ctx, tx, "relation.created", from, map[string]any{
		"relation": rel,
	})
	if err != nil {
		_ = tx.Rollback()
		s.mu.Unlock()
		return domain.Relation{}, err
	}
	if err := s.commitLocked(tx); err != nil {
		s.mu.Unlock()
		return domain.Relation{}, err
	}
	s.mu.Unlock()

	s.notify(ev)
	return rel, nil
}

// Unrelate removes a directed edge between two records.
func (s *Store) Unrelate(ctx context.Context, from domain.Ref, edge string, to domain.Ref) error {
	s.mu.Lock()
	db, err := s.openDBLocked()
	if err != nil {
		s.mu.Unlock()
		return err
	}
	from, to = s.movedLocked(ctx, from), s.movedLocked(ctx, to)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	_, err = tx.ExecContext(ctx,
		`DELETE FROM relations WHERE from_kind=? AND from_id=? AND edge=? AND to_kind=? AND to_id=?`,
		from.Kind, from.ID, edge, to.Kind, to.ID,
	)
	if err != nil {
		_ = tx.Rollback()
		s.mu.Unlock()
		return err
	}
	s.moveEpochLocked(linked(from))
	ev, err := s.appendEventTx(ctx, tx, "relation.deleted", from, map[string]any{
		"edge": edge,
		"to":   to,
	})
	if err != nil {
		_ = tx.Rollback()
		s.mu.Unlock()
		return err
	}
	if err := s.commitLocked(tx); err != nil {
		s.mu.Unlock()
		return err
	}
	s.mu.Unlock()

	s.notify(ev)
	return nil
}

// Related returns all outgoing and incoming relations touching ref (filtered by optional edge).
func (s *Store) Related(ctx context.Context, ref domain.Ref, edge string) ([]domain.Relation, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	db, err := s.openDBLocked()
	if err != nil {
		return nil, err
	}
	ref = s.movedLocked(ctx, ref)
	var rows *sql.Rows
	if edge != "" {
		rows, err = db.QueryContext(ctx,
			`SELECT from_kind, from_id, edge, to_kind, to_id, meta_json, created_at
			 FROM relations
			 WHERE ((from_kind=? AND from_id=?) OR (to_kind=? AND to_id=?)) AND edge=?
			 ORDER BY created_at DESC`,
			ref.Kind, ref.ID, ref.Kind, ref.ID, edge,
		)
	} else {
		rows, err = db.QueryContext(ctx,
			`SELECT from_kind, from_id, edge, to_kind, to_id, meta_json, created_at
			 FROM relations
			 WHERE (from_kind=? AND from_id=?) OR (to_kind=? AND to_id=?)
			 ORDER BY created_at DESC`,
			ref.Kind, ref.ID, ref.Kind, ref.ID,
		)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.Relation
	for rows.Next() {
		var fk, fi, e, tk, ti, metaRaw, tsStr string
		if err := rows.Scan(&fk, &fi, &e, &tk, &ti, &metaRaw, &tsStr); err != nil {
			return nil, err
		}
		meta := map[string]any{}
		_ = json.Unmarshal([]byte(metaRaw), &meta)
		ts, _ := time.Parse(time.RFC3339Nano, tsStr)
		out = append(out, domain.Relation{
			From:      domain.Ref{Kind: fk, ID: fi},
			Edge:      e,
			To:        domain.Ref{Kind: tk, ID: ti},
			Meta:      meta,
			CreatedAt: ts,
		})
	}
	return out, rows.Err()
}

// Events returns recent audit ledger events in reverse chronological order.
func (s *Store) Events(ctx context.Context, limit int) ([]domain.Event, error) {
	if limit <= 0 {
		limit = 50
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	db, err := s.openDBLocked()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx,
		`SELECT seq, ts, kind, ref_kind, ref_id, payload_json FROM events ORDER BY seq DESC LIMIT ?`,
		limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.Event
	for rows.Next() {
		var seq int64
		var tsStr, kind, rk, ri, payloadRaw string
		if err := rows.Scan(&seq, &tsStr, &kind, &rk, &ri, &payloadRaw); err != nil {
			return nil, err
		}
		ts, _ := time.Parse(time.RFC3339Nano, tsStr)
		payload := map[string]any{}
		_ = json.Unmarshal([]byte(payloadRaw), &payload)
		out = append(out, domain.Event{
			Seq:       seq,
			Timestamp: ts,
			Kind:      kind,
			Ref:       domain.Ref{Kind: rk, ID: ri},
			Payload:   payload,
		})
	}
	return out, rows.Err()
}

// TaskTree returns the requested task followed by all recursive descendant subtasks
// in deterministic depth-first order (sorted by `order`, then creation time).
func (s *Store) TaskTree(ctx context.Context, rootID string) ([]domain.Record, error) {
	root, err := s.Get(ctx, domain.Ref{Kind: "task", ID: rootID})
	if err != nil {
		return nil, err
	}
	all, err := s.List(ctx, domain.Query{Kind: "task"})
	if err != nil {
		return nil, err
	}
	children := map[string][]domain.Record{}
	for _, t := range all {
		if pid := t.StringProp("parentId"); pid != "" {
			children[pid] = append(children[pid], t)
		}
	}
	lessTask := func(a, b domain.Record) bool {
		oa, ob := a.IntProp("order"), b.IntProp("order")
		if oa != ob {
			if oa == 0 {
				return false
			}
			if ob == 0 {
				return true
			}
			return oa < ob
		}
		return a.CreatedAt.Before(b.CreatedAt)
	}
	var out []domain.Record
	visited := map[string]bool{}
	var walk func(rec domain.Record)
	walk = func(rec domain.Record) {
		if visited[rec.ID] {
			return
		}
		visited[rec.ID] = true
		out = append(out, rec)
		kids := children[rec.ID]
		sort.SliceStable(kids, func(i, j int) bool { return lessTask(kids[i], kids[j]) })
		for _, k := range kids {
			walk(k)
		}
	}
	walk(root)
	return out, nil
}

func normalizeNewTaskProps(props map[string]any) {
	title, _ := props["title"].(string)
	body, _ := props["body"].(string)
	if domain.IsLongTaskTitle(title) {
		if strings.TrimSpace(body) == "" {
			props["body"] = title
		}
		props["title"] = domain.CompactTaskTitle(title)
		return
	}
	if strings.TrimSpace(body) != "" && strings.TrimSpace(title) == "" {
		props["title"] = domain.CompactTaskTitle(body)
	}
}

func normalizePatchedTaskProps(before domain.Record, patch, props map[string]any) {
	_, hasTitle := patch["title"]
	_, hasBody := patch["body"]
	if hasTitle {
		newTitle, _ := props["title"].(string)
		if domain.IsLongTaskTitle(newTitle) {
			if !hasBody && strings.TrimSpace(before.StringProp("body")) == "" {
				props["body"] = newTitle
			}
			props["title"] = domain.CompactTaskTitle(newTitle)
		}
	}
	if hasBody && !hasTitle {
		newBody, _ := props["body"].(string)
		oldTitle := before.StringProp("title")
		oldBody := before.StringProp("body")
		if strings.TrimSpace(oldTitle) == "" || (oldBody != "" && oldTitle == domain.CompactTaskTitle(oldBody)) {
			if strings.TrimSpace(newBody) != "" {
				props["title"] = domain.CompactTaskTitle(newBody)
			}
		}
	}
}

// FormatTaskTreePrompt renders a task and all its subtasks into a crisp checklist block
// so any dispatched agent immediately sees every subtask and its current state.
func FormatTaskTreePrompt(tree []domain.Record) string {
	if len(tree) == 0 {
		return ""
	}
	root := tree[0]
	var sb strings.Builder
	rootText := root.TaskBody()
	if rootText == "" {
		rootText = root.Title()
	}
	fmt.Fprintf(&sb, "Task [%s] (%s): %s", root.ID, root.StringProp("status"), rootText)
	if notes := strings.TrimSpace(root.StringProp("notes")); notes != "" {
		fmt.Fprintf(&sb, "\nNotes: %s", notes)
	}
	if len(tree) > 1 {
		sb.WriteString("\nSubtasks:")
		baseLevel := root.IntProp("level")
		if baseLevel < 1 {
			baseLevel = 1
		}
		for _, sub := range tree[1:] {
			lvl := sub.IntProp("level") - baseLevel
			if lvl < 1 {
				lvl = 1
			}
			indent := strings.Repeat("  ", lvl)
			box := "[ ]"
			if sub.StringProp("status") == "done" {
				box = "[x]"
			} else if sub.StringProp("status") == "in_progress" {
				box = "[~]"
			}
			subText := sub.TaskBody()
			if subText == "" {
				subText = sub.Title()
			}
			fmt.Fprintf(&sb, "\n%s- %s (%s) %s", indent, box, sub.ID, subText)
		}
	}
	return sb.String()
}

// NounSchemas decodes all first-class `noun` records into NounSchema snapshots.
func (s *Store) NounSchemas(ctx context.Context) ([]domain.NounSchema, error) {
	recs, err := s.List(ctx, domain.Query{Kind: "noun", SortBy: "id"})
	if err != nil {
		return nil, err
	}
	out := make([]domain.NounSchema, 0, len(recs))
	for _, rec := range recs {
		out = append(out, s.NounSchema(ctx, rec))
	}
	return out, nil
}

// NounSchema is the schema in a `noun` record, with what its form fields say.
func (s *Store) NounSchema(ctx context.Context, noun domain.Record) domain.NounSchema {
	return domain.ResolveFields(noun.NounSchema(), func(ref domain.Ref) (domain.Record, bool) {
		rec, err := s.Get(ctx, ref)
		return rec, err == nil
	})
}

func (s *Store) nounSchemaLocked(ctx context.Context, noun domain.Record) domain.NounSchema {
	return domain.ResolveFields(noun.NounSchema(), func(ref domain.Ref) (domain.Record, bool) {
		rec, err := s.getLocked(ctx, ref)
		return rec, err == nil
	})
}

// RecordToNounSchema converts a universal `noun` record into a NounSchema value object.
func RecordToNounSchema(rec domain.Record) domain.NounSchema {
	return rec.NounSchema()
}

// LabelPropForKind resolves the declared label property for a noun kind.
func (s *Store) LabelPropForKind(ctx context.Context, kind string) string {
	rec, err := s.Get(ctx, domain.Ref{Kind: "noun", ID: kind})
	if err != nil {
		return "title"
	}
	return rec.NounSchema().EffectiveLabelProp()
}

// DefaultHarness returns the user's configured `setting:agent.default_harness` value,
// falling back to "claude" when unset.
func (s *Store) DefaultHarness(ctx context.Context) string {
	if s != nil {
		if rec, err := s.Get(ctx, domain.Ref{Kind: "setting", ID: "agent.default_harness"}); err == nil {
			if v := strings.TrimSpace(rec.StringProp("value")); v != "" {
				return v
			}
		}
	}
	return "claude"
}

func applyInlineAutoTagsToProps(props map[string]any, inlineTags []string) {
	if len(inlineTags) == 0 {
		return
	}
	existing := domain.Record{Props: props}.Tags()
	merged, changed := domain.MergeRecordTags(existing, inlineTags)
	if changed || props["tags"] == nil {
		props["tags"] = merged
	}
}

func (s *Store) SearchFuzzy(ctx context.Context, kind, query string, limit int) ([]domain.Record, error) {
	return s.List(ctx, domain.Query{Kind: kind, Search: query, Limit: limit})
}

var ErrAmbiguous = errors.New("ambiguous reference")

type AmbiguousRefError struct {
	Kind, Query string
	Candidates  []domain.Record
	labelProp   string
}

func (e *AmbiguousRefError) Unwrap() error { return ErrAmbiguous }
func (e *AmbiguousRefError) Error() string {
	var items []string
	for _, rec := range e.Candidates[:min(5, len(e.Candidates))] {
		items = append(items, fmt.Sprintf("%q (%s)", rec.Label(e.labelProp), rec.ID))
	}
	return fmt.Sprintf("ambiguous %s %q: matches %d records — %s; refine query or specify ID", e.Kind, e.Query, len(e.Candidates), strings.Join(items, ", "))
}

// ResolveCandidates applies the same resolution rules to live and persisted records. An ID that
// is not there is not found, however similar other records are.
func ResolveCandidates(kind, labelProp, query string, recs []domain.Record) (domain.Record, error) {
	query = strings.TrimSpace(query)
	if query == "" || kind == "" {
		return domain.Record{}, ErrNotFound
	}
	named := domain.NamesID(kind, query, recs)
	find := domain.ReferenceMatches
	if named {
		find = domain.IDMatches
	}
	matches := find(recs, labelProp, query)
	switch len(matches) {
	case 0:
		if named {
			return domain.Record{}, fmt.Errorf("%w: there is no %s with the ID %s", ErrNotFound, kind, strings.TrimPrefix(query, kind+":"))
		}
		return domain.Record{}, fmt.Errorf("%w: no %s matching %q", ErrNotFound, kind, query)
	case 1:
		return matches[0], nil
	default:
		return domain.Record{}, &AmbiguousRefError{Kind: kind, Query: query, Candidates: matches, labelProp: labelProp}
	}
}

func (s *Store) ResolveRef(ctx context.Context, kind, query string) (domain.Record, error) {
	query = strings.TrimSpace(query)
	if query == "" || kind == "" {
		return domain.Record{}, ErrNotFound
	}
	rec, err := s.Get(ctx, domain.Ref{Kind: kind, ID: strings.TrimPrefix(query, kind+":")})
	if !errors.Is(err, ErrNotFound) {
		return rec, err
	}
	records, err := s.List(ctx, domain.Query{Kind: kind, IncludeArchived: true})
	if err != nil {
		return domain.Record{}, err
	}
	labelProp := s.LabelPropForKind(ctx, kind)
	named := domain.NamesID(kind, query, records)
	if !named { // words mean an archived record only when no other has them
		open := slices.DeleteFunc(slices.Clone(records), func(r domain.Record) bool { return r.BoolProp("archived") })
		if rec, err = ResolveCandidates(kind, labelProp, query, open); !errors.Is(err, ErrNotFound) {
			return rec, err
		}
	}
	rec, err = ResolveCandidates(kind, labelProp, query, records)
	if kind != "question" || !errors.Is(err, ErrNotFound) {
		return rec, err
	}
	if named { // the decision has to have this ID as well, and not only a similar one
		query = "decision:" + strings.TrimPrefix(query, "question:")
	}
	if decision, derr := s.ResolveRef(ctx, "decision", query); !errors.Is(derr, ErrNotFound) {
		return decision, derr
	}
	return domain.Record{}, err
}

func (s *Store) appendEventTx(ctx context.Context, tx *sql.Tx, kind string, ref domain.Ref, payload map[string]any) (domain.Event, error) {
	now := time.Now().UTC()
	markAutomatic(ctx, payload)
	raw, err := json.Marshal(payload)
	if err != nil {
		return domain.Event{}, err
	}
	res, err := tx.ExecContext(ctx,
		`INSERT INTO events(ts, kind, ref_kind, ref_id, payload_json) VALUES(?, ?, ?, ?, ?)`,
		now.Format(time.RFC3339Nano), kind, ref.Kind, ref.ID, string(raw),
	)
	if err != nil {
		return domain.Event{}, err
	}
	seq, _ := res.LastInsertId()
	s.outside.stageEvent(tx, seq)
	return domain.Event{
		Seq:       seq,
		Timestamp: now,
		Kind:      kind,
		Ref:       ref,
		Payload:   payload,
	}, nil
}

func (s *Store) notify(ev domain.Event) {
	s.subMu.RLock()
	subs := make([]func(domain.Event), 0, len(s.subscribers))
	for _, fn := range s.subscribers {
		subs = append(subs, fn)
	}
	s.subMu.RUnlock()
	for _, fn := range subs {
		fn(ev)
	}
}

func decodeRecord(kind, id, raw, createdStr, updatedStr string, ep int64) (domain.Record, error) {
	props := map[string]any{}
	if err := json.Unmarshal([]byte(raw), &props); err != nil {
		return domain.Record{}, fmt.Errorf("unmarshal props for %s:%s: %w", kind, id, err)
	}
	createdAt, _ := time.Parse(time.RFC3339Nano, createdStr)
	updatedAt, _ := time.Parse(time.RFC3339Nano, updatedStr)
	return domain.Record{
		ID:        id,
		Kind:      kind,
		Props:     props,
		CreatedAt: createdAt,
		UpdatedAt: updatedAt,
		Epoch:     ep,
	}, nil
}
