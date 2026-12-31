package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	sqlite "modernc.org/sqlite"
)

type timedSeedRef struct {
	kind, id string
	props    map[string]any
}

type seedTemplateCache struct {
	mu         sync.Mutex
	emptyCalls atomic.Int64
	uri        string
	keepAlive  *Store
	maxEpoch   int64
	timedRefs  []timedSeedRef
	ready      bool
}

var processSeedTemplate = &seedTemplateCache{uri: "file:mabuchii_seed_template?mode=memory&cache=shared"}

func (c *seedTemplateCache) tryRestore(ctx context.Context, s *Store) (bool, error) {
	if !s.eligibleForSeedTemplate(ctx) || c.emptyCalls.Add(1) < 2 {
		return false, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureLocked(); err != nil {
		return false, err
	}
	return s.restoreSeedTemplate(ctx, c.uri, c.maxEpoch, c.timedRefs)
}

func (c *seedTemplateCache) ensureLocked() error {
	if c.ready {
		return nil
	}
	tmpl, err := Open(c.uri)
	if err != nil {
		return fmt.Errorf("open seed template: %w", err)
	}
	if err := seedDefaultsFull(Automatic(context.Background()), tmpl); err != nil {
		_ = tmpl.Close()
		return err
	}
	c.maxEpoch = tmpl.Epoch()
	c.timedRefs = collectTimedSeedRefs()
	c.keepAlive = tmpl
	c.ready = true
	return nil
}

func collectTimedSeedRefs() []timedSeedRef {
	var out []timedSeedRef
	for _, src := range []map[string]map[string]map[string]any{cachedBuiltins().all.EnsureRecords, cachedBuiltins().all.Records} {
		for kind, recs := range src {
			for id, props := range recs {
				timed := map[string]any{}
				for k, v := range props {
					if text, ok := v.(string); ok && strings.HasPrefix(text, "{{in ") {
						timed[k] = text
					}
				}
				if len(timed) > 0 {
					out = append(out, timedSeedRef{kind: kind, id: id, props: timed})
				}
			}
		}
	}
	return out
}

func (s *Store) hasSubscribers() bool {
	s.subMu.RLock()
	n := len(s.subscribers)
	s.subMu.RUnlock()
	return n > 0
}

func (s *Store) eligibleForSeedTemplate(ctx context.Context) bool {
	if askedIn(ctx) != nil || s.outside.isNoting() || s.memory.latest() != nil || s.memory.shown() != nil || s.hasSubscribers() {
		return false
	}
	s.mu.RLock()
	db, shared, sideWrites, ep := s.db, s.shared, s.sideWrites, s.epoch.Load()
	s.mu.RUnlock()
	return db != nil && shared == nil && sideWrites == 0 && ep == 0 && isStoreDBEmpty(ctx, db)
}

const emptyDBQuery = `SELECT NOT EXISTS(SELECT 1 FROM records) AND NOT EXISTS(SELECT 1 FROM relations) AND NOT EXISTS(SELECT 1 FROM events) AND NOT EXISTS(SELECT 1 FROM undo_nodes) AND NOT EXISTS(SELECT 1 FROM undo_state) AND NOT EXISTS(SELECT 1 FROM record_signals) AND NOT EXISTS(SELECT 1 FROM message_okays) AND NOT EXISTS(SELECT 1 FROM message_checks) AND NOT EXISTS(SELECT 1 FROM topic_sorts) AND NOT EXISTS(SELECT 1 FROM topic_calls) AND NOT EXISTS(SELECT 1 FROM summary_calls) AND NOT EXISTS(SELECT 1 FROM summary_asks) AND NOT EXISTS(SELECT 1 FROM ai_calls) AND NOT EXISTS(SELECT 1 FROM history_runs) AND NOT EXISTS(SELECT 1 FROM source_reads) AND NOT EXISTS(SELECT 1 FROM source_details) AND NOT EXISTS(SELECT 1 FROM action_history)`

func isStoreDBEmpty(ctx context.Context, db *sql.DB) bool {
	var empty bool
	return db.QueryRowContext(ctx, emptyDBQuery).Scan(&empty) == nil && empty
}

func (s *Store) restoreSeedTemplate(ctx context.Context, srcURI string, maxEpoch int64, timed []timedSeedRef) (bool, error) {
	s.mu.Lock()
	if s.db == nil || s.shared != nil || s.sideWrites != 0 || s.epoch.Load() != 0 || !isStoreDBEmpty(ctx, s.db) {
		s.mu.Unlock()
		return false, nil
	}
	s.readers.dropIdle()
	err := copySQLiteFromURI(ctx, s.db, srcURI)
	if err == nil {
		err = reapplyPragmasAfterRestore(s.db, s.readers != nil)
	}
	if err == nil {
		err = refreshTimedSeedRecords(ctx, s.db, timed, time.Now())
	}
	if err != nil {
		s.mu.Unlock()
		s.sizeReadPool(context.Background())
		return false, err
	}
	s.epoch.Store(maxEpoch)
	s.changes.begin(maxEpoch)
	s.mu.Unlock()
	s.sizeReadPool(ctx)
	return true, nil
}

func copySQLiteFromURI(ctx context.Context, db *sql.DB, srcURI string) error {
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	type backupRestorer interface {
		NewRestore(srcUri string) (*sqlite.Backup, error)
	}
	return conn.Raw(func(driverConn any) error {
		restorer, ok := driverConn.(backupRestorer)
		if !ok {
			return fmt.Errorf("sqlite driver connection does not support NewRestore")
		}
		b, err := restorer.NewRestore(srcURI)
		if err != nil {
			return err
		}
		_, stepErr := b.Step(-1)
		finErr := b.Finish()
		if stepErr != nil {
			return stepErr
		}
		return finErr
	})
}

func reapplyPragmasAfterRestore(db *sql.DB, hasWAL bool) error {
	pragmas := []string{fmt.Sprintf(`PRAGMA busy_timeout=%d;`, busyTimeoutMS), `PRAGMA foreign_keys=ON;`}
	if hasWAL {
		pragmas = append(pragmas, `PRAGMA journal_mode=WAL;`, `PRAGMA synchronous=NORMAL;`, fmt.Sprintf(`PRAGMA journal_size_limit=%d;`, journalLimit))
	}
	for _, p := range pragmas {
		if _, err := db.Exec(p); err != nil {
			return fmt.Errorf("restore pragma %s: %w", p, err)
		}
	}
	return nil
}

func refreshTimedSeedRecords(ctx context.Context, db *sql.DB, timed []timedSeedRef, now time.Time) error {
	if len(timed) == 0 {
		return nil
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	for _, ref := range timed {
		var raw string
		if tx.QueryRowContext(ctx, `SELECT props_json FROM records WHERE kind=? AND id=?`, ref.kind, ref.id).Scan(&raw) != nil {
			continue
		}
		var props map[string]any
		if err := json.Unmarshal([]byte(raw), &props); err != nil {
			_ = tx.Rollback()
			return err
		}
		fresh := cloneAnyMap(ref.props)
		if err := fillTimes(fresh, now); err != nil {
			_ = tx.Rollback()
			return err
		}
		for k, v := range fresh {
			props[k] = v
		}
		encoded, err := json.Marshal(props)
		if err != nil {
			_ = tx.Rollback()
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE records SET props_json=? WHERE kind=? AND id=?`, string(encoded), ref.kind, ref.id); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}
