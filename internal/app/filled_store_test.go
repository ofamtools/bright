package app

import (
	"context"
	"os"
	"path/filepath"
	"sync"

	"ofam.dev/mabuchii/internal/store"
)

// filled is the database that a new Mabuchii has, with the demo in it. Filling one takes 170 ms
// and a copy 3 ms, so it is filled once for all tests of the package.
var filled = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "bright-filled")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path, ctx := filepath.Join(dir, "filled.db"), context.Background()
	st, err := store.Open(path)
	if err != nil {
		return nil, err
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		return nil, err
	}
	if err := store.SeedDemo(ctx, st); err != nil {
		return nil, err
	}
	if err := st.Close(); err != nil { // that also puts everything into the one file
		return nil, err
	}
	return os.ReadFile(path)
})

// openFilled opens a copy of the filled database in dir.
func openFilled(dir string) (*store.Store, error) {
	data, err := filled()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "bright.db")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return nil, err
	}
	return store.Open(path)
}
