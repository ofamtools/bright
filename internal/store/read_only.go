package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// OpenReadOnly opens an existing database for reading. SQLite refuses every write, and
// nothing is created, seeded or repaired.
func OpenReadOnly(path string) (*Store, error) {
	db, err := openToRead(path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	readers, err := openReadPool(db)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	s := &Store{db: db, path: path, readers: readers, subscribers: make(map[int]func(domain.Event))}
	s.sizeReadPool(context.Background())
	return s, nil
}

// busyTimeoutMS is how long SQLite waits for another process that has the database.
const busyTimeoutMS = 5000

// openToRead opens connections on which SQLite refuses every write.
func openToRead(path string) (*sql.DB, error) {
	only := url.Values{"mode": {"ro"}, "_query_only": {"1"}, "_busy_timeout": {strconv.Itoa(busyTimeoutMS)}}
	dsn := (&url.URL{Scheme: "file", Opaque: (&url.URL{Path: path}).EscapedPath(), RawQuery: only.Encode()}).String()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open %s for reading: %w", path, err)
	}
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("open %s for reading: %w", path, err)
	}
	return db, nil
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
