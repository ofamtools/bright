package pipeline

import (
	"fmt"
	"os"
	"time"

	"ofam.dev/mabuchii/internal/store"
)

// longestPause is between two tries to use a database that another program has.
const longestPause = 5 * time.Second

// whenFree reads or writes what must not be left out. While the database is locked or the disk is
// full it tries again, and says so in the log of the daemon, until Mabuchii stops.
func (e *Engine) whenFree(what string, do func() error) error {
	for pause := 100 * time.Millisecond; ; pause = min(2*pause, longestPause) {
		err := do()
		if !store.Passes(err) {
			return err
		}
		fmt.Fprintf(os.Stderr, "mabuchii: %s: waits until the database can be used again: %v\n", what, err)
		select {
		case <-e.quit:
			return ErrStopped
		case <-time.After(pause):
		}
	}
}
