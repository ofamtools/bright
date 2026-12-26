package daemon

import (
	"context"
	"fmt"
	"net"
	"os"
	"time"

	"bright/internal/store"
)

// Serve runs the daemon until it is stopped or replaced. If the exec of an upgrade fails, this
// process still has all panes and the program that is running, whatever is on the disk by now.
// So it goes on itself, with a new Server around the same panes.
func Serve(ctx context.Context, open func() (*store.Store, error), sockPath string) error {
	st, err := open()
	if err != nil {
		return err
	}
	srv := NewServer(st, sockPath)
	for {
		err := srv.Start(ctx)
		_ = st.Close()
		if !srv.execFailed() {
			return err
		}
		// The panes end with this process, so it does not give up.
		for st, err = open(); err != nil; st, err = open() {
			fmt.Fprintf(os.Stderr, "bright daemon: open the database again: %v\n", err)
			select {
			case <-ctx.Done():
				return err
			case <-time.After(time.Second):
			}
		}
		srv = srv.goOn(st)
	}
}

func (s *Server) execFailed() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.failed != nil
}

// goOn makes the Server that follows this one after a failed exec. It has the same panes, and
// the same socket, in which clients already wait.
func (s *Server) goOn(st *store.Store) *Server {
	next := newServer(st, s.sockPath, s.mux)
	s.mu.Lock()
	next.takeOver(s.generation, s.startedAt, s.listener, s.failed)
	s.mu.Unlock()
	s.mux.Resume()
	return next
}

func (s *Server) takeOver(generation int, startedAt time.Time, ln net.Listener, reason error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.generation = generation + 1 // clients wait for the next one
	s.startedAt = startedAt
	s.listener = ln
	s.notUpgraded = notUpgraded(reason)
}
