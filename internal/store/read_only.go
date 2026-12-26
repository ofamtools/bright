package store

import (
	"database/sql"
	"fmt"
	"net/url"

	"bright/internal/domain"
)

// OpenReadOnly opens an existing database for reading. SQLite refuses every write, and
// nothing is created, seeded or repaired.
func OpenReadOnly(path string) (*Store, error) {
	dsn := (&url.URL{Scheme: "file", Opaque: (&url.URL{Path: path}).EscapedPath(), RawQuery: "mode=ro&_pragma=busy_timeout(5000)"}).String()
	db, err := sql.Open("sqlite", dsn)
	if err == nil {
		err = db.Ping()
	}
	if err != nil {
		return nil, fmt.Errorf("open %s for reading: %w", path, err)
	}
	db.SetMaxOpenConns(1)
	return &Store{db: db, path: path, subscribers: make(map[int]func(domain.Event))}, nil
}
