package store

import (
	"context"
	"database/sql"
	"fmt"
	"sync"

	"ofam.dev/mabuchii/internal/domain"
)

// Reads have connections of their own. One connection writes, and SQLite lets any number of others
// read beside it (WAL). A reading goes like this:
//
//  1. It takes a free connection of the pool, and waits for one without holding any lock.
//  2. It holds Store.mu for reading only while it looks at the epoch and fixes what it sees. SQLite
//     does that at the first SELECT and not at BEGIN, so one tiny SELECT is part of the step.
//  3. It lets go of Store.mu, and then reads and decodes its rows. Writes go on meanwhile, and the
//     reading does not see them.
//
// So a long list stops neither a write nor another reading, and the epoch still belongs to the data.
//
// A reading must not begin another one before it is done: with all connections taken by such
// readings, everybody would wait for everybody. What it needs, it asks the tables that it got.
//
// A database in memory has no pool, because each connection would have an empty one of its own.
// There, and wherever SQLite has no WAL, a reading uses the writer's connection and holds Store.mu
// until it is done.

// ReadConnectionsSetting is how many readings of the database can go on at the same time.
const ReadConnectionsSetting = "store.read_connections"

// defaultReadConnections counts while the setting is not there.
const defaultReadConnections = 6

var readConnections = domain.Ref{Kind: "setting", ID: ReadConnectionsSetting}

// querier is a connection to read from: the writer's, or the one of a reading.
type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// tables reads what is saved, always from the same connection.
type tables struct{ from querier }

func (t tables) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return t.from.QueryContext(ctx, query, args...)
}

func (t tables) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return t.from.QueryRowContext(ctx, query, args...)
}

// beginRead gives the tables as they are now. They stay like that until done is called, which has
// to happen once when there was no error.
func (s *Store) beginRead(ctx context.Context) (now tables, done func(), err error) {
	return s.beginReadAt(ctx, func(int64) {})
}

// beginReadAt is beginRead for somebody who has to know which epoch the tables are of. fixed gets
// it while mu is held for reading, so it can also look at what mu guards.
func (s *Store) beginReadAt(ctx context.Context, fixed func(epoch int64)) (now tables, done func(), err error) {
	view, err := s.readers.begin(ctx)
	if err != nil {
		return tables{}, nil, err
	}
	s.mu.RLock()
	db, err := s.openDBLocked()
	if err == nil && view == nil {
		fixed(s.epoch.Load())
		return tables{from: db}, s.mu.RUnlock, nil
	}
	defer s.mu.RUnlock()
	if err == nil {
		err = view.fix(ctx)
	}
	if err != nil {
		view.end()
		return tables{}, nil, err
	}
	fixed(s.epoch.Load())
	return view.tables(), view.end, nil
}

// sizeReadPool makes the pool as large as the setting says.
func (s *Store) sizeReadPool(ctx context.Context) {
	size := defaultReadConnections
	if rec, err := s.readTables(ctx, readConnections); err == nil {
		size = domain.SettingInt(rec, defaultReadConnections)
	}
	s.readers.resize(size)
}

// readPool has the connections that only read. Without one, which is nil, the writer's is used.
type readPool struct {
	db *sql.DB

	mu     sync.Mutex // guards closed, and that nobody comes in after it
	closed bool
	inside sync.WaitGroup // the readings that are not done
}

// openReadPool opens a pool beside the writer's connection. It is nil when the database is no file
// or has no WAL.
func openReadPool(writer *sql.DB) (*readPool, error) {
	var file, journal string
	if err := writer.QueryRow(`SELECT COALESCE(file, '') FROM pragma_database_list WHERE name='main'`).Scan(&file); err != nil {
		return nil, fmt.Errorf("find the database file: %w", err)
	}
	if err := writer.QueryRow(`PRAGMA journal_mode`).Scan(&journal); err != nil {
		return nil, fmt.Errorf("pragma journal_mode: %w", err)
	}
	if file == "" || journal != "wal" {
		return nil, nil
	}
	db, err := openToRead(file)
	if err != nil {
		return nil, err
	}
	p := &readPool{db: db}
	p.resize(defaultReadConnections)
	return p, nil
}

// resize takes effect at once for who comes next. There is always one connection; for SQL, 0
// would mean that there is no limit.
func (p *readPool) resize(connections int) {
	if p == nil {
		return
	}
	connections = max(connections, 1)
	p.db.SetMaxOpenConns(connections)
	p.db.SetMaxIdleConns(connections)
}

// dropIdle releases idle reader connections before a full-database restore so
// SQLite backup does not contend with cached WAL handles.
func (p *readPool) dropIdle() {
	if p == nil {
		return
	}
	p.db.SetMaxIdleConns(0)
}

// begin waits for a free connection. The view is nil when there is no pool.
func (p *readPool) begin(ctx context.Context) (*readView, error) {
	if p == nil {
		return nil, nil
	}
	if !p.enter() {
		return nil, ErrClosed
	}
	conn, err := p.db.Conn(ctx)
	if err != nil {
		p.inside.Done()
		return nil, err
	}
	// Each query has the caller's ctx. The transaction has not, or it would end by itself, at a
	// time when the connection may not be back yet.
	tx, err := conn.BeginTx(context.WithoutCancel(ctx), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		_ = conn.Close()
		p.inside.Done()
		return nil, err
	}
	return &readView{conn: conn, tx: tx, left: p.inside.Done}, nil
}

func (p *readPool) enter() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return false
	}
	p.inside.Add(1)
	return true
}

// close lets nobody in any more and waits for those inside. Nobody may hold Store.mu here: a
// reading that began still needs it for a moment.
func (p *readPool) close() error {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	p.closed = true
	p.mu.Unlock()
	p.inside.Wait()
	return p.db.Close()
}

// readView is one reading: a connection in a transaction that only reads.
type readView struct {
	conn *sql.Conn
	tx   *sql.Tx
	left func()
}

// fix makes SQLite choose what this reading sees.
func (v *readView) fix(ctx context.Context) error {
	var some bool
	return v.tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema)`).Scan(&some)
}

func (v *readView) tables() tables { return tables{from: v.tx} }

// end gives the connection back. It does nothing for no view.
func (v *readView) end() {
	if v == nil {
		return
	}
	_ = v.tx.Rollback() // nothing was written
	_ = v.conn.Close()
	v.left()
}
