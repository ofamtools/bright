package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"time"

	"ofam.dev/mabuchii/internal/domain"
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

// Readable says why a program that starts now could not use the data at path. It changes nothing.
// Data that are not there yet are fine. It is for a program that has them not open: to close the
// file here would end the locks of SQLite.
func Readable(path string, within time.Duration) error {
	if path == "" || path == ":memory:" {
		return nil
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("the data can not be opened: %w", err)
	}
	_ = f.Close()
	read := make(chan error, 1)
	go func() {
		s, err := OpenReadOnly(path)
		if err == nil {
			_, err = s.List(context.Background(), domain.Query{Kind: "noun", Limit: 1})
			_ = s.Close()
		}
		read <- err
	}()
	select {
	case err := <-read:
		if err != nil {
			return fmt.Errorf("the data at %s can not be read: %w", path, err)
		}
		return nil
	case <-time.After(within):
		return fmt.Errorf("the data at %s can not be read within %s", path, within)
	}
}
