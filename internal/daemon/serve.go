package daemon

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"time"
)

// Serve runs the daemon until it is stopped or replaced. If the exec of an upgrade fails, this
// process still has all panes and the program that is running, whatever is on the disk by now.
// So it goes on itself, with a new Server around the same panes. prepare is done to each Server
// before it starts.
func Serve(ctx context.Context, data Data, sockPath string, prepare ...func(*Server)) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	w, err := takenOver(sockPath)
	if err != nil {
		return err
	}
	var srv *Server
	if w == nil {
		if srv, err = firstServer(ctx, data, sockPath); err != nil {
			return err
		}
	}
	for {
		if w != nil {
			st, late := w.open(ctx, data, stop)
			if st == nil {
				w.end()
				return nil
			}
			srv = w.server(st)
			if late != "" {
				srv.moveLater(data, late)
			}
		}
		for _, do := range prepare {
			do(srv)
		}
		err := srv.Start(ctx)
		srv.closeStore()
		if !srv.execFailed() {
			return err
		}
		w = srv.goOn()
	}
}

// firstServer is for a daemon without panes: it can give up. Beside another daemon it must not
// touch the data.
func firstServer(ctx context.Context, data Data, sockPath string) (*Server, error) {
	if dc, err := Dial(sockPath); err == nil || errors.Is(err, ErrNoAnswer) {
		if err == nil {
			_ = dc.Detach()
		}
		return nil, fmt.Errorf("a mabuchii daemon is already listening on %s", sockPath)
	}
	st, err := data.Open(ctx)
	if err != nil {
		return nil, err
	}
	if err := data.MoveOn(ctx, st); err != nil {
		_ = st.Close()
		return nil, err
	}
	return NewServer(st, sockPath), nil
}

// moveLater goes on with old data, and moves them on as soon as that works.
func (s *Server) moveLater(data Data, why string) {
	fmt.Fprintln(os.Stderr, "mabuchii daemon:", why)
	s.data.follow(why, func(ctx context.Context) string {
		still := moveData(ctx, data, s.store)
		if still == "" {
			fmt.Fprintln(os.Stderr, "mabuchii daemon: the saved data are moved on now")
		}
		return still
	}, &s.work)
}

func (s *Server) closeStore() { _ = s.store.Close() }

func (s *Server) execFailed() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.failed != nil
}

// goOn is what is left of this daemon after a failed exec: the same panes, and the same socket,
// in which clients already wait.
func (s *Server) goOn() *waiting {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mux.Resume()
	return &waiting{sockPath: s.sockPath, mux: s.mux, listener: s.listener, generation: s.generation + 1, startedAt: s.startedAt, failed: s.failed}
}

// takeOver has this Server follow a daemon that waited. ready is called when it can answer.
func (s *Server) takeOver(generation int, startedAt time.Time, ln net.Listener, reason error, ready func(serveConn)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.generation = generation // clients wait for the next one
	s.startedAt = startedAt
	s.listener = ln
	s.ready = ready
	if reason != nil {
		s.notUpgraded = notUpgraded(reason)
	}
}
