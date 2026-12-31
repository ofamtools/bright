package daemon

import (
	"context"
	"fmt"
	"os"
	"time"

	"ofam.dev/mabuchii/internal/gittrack"
)

// outsideEvery is how often the daemon looks for writes by the CLI, MCP and open apps.
const outsideEvery = 500 * time.Millisecond

// gitWatch is the part of the daemon that follows git: the socket that hears git commands run
// in panes, and the tracker that turns them into repo and worktree records.
type gitWatch struct {
	tracker  *gittrack.Tracker
	listener *gittrack.Listener
	unwatch  func()
}

func (w *gitWatch) stop() {
	if w == nil {
		return
	}
	if w.listener != nil {
		w.listener.Close()
	}
	w.unwatch()
	w.tracker.Stop()
}

// startGitWatch runs after the panes of an earlier daemon were taken over and before new panes
// can start, so every pane is seen.
func (s *Server) startGitWatch() *gitWatch {
	warn := func(err error) { fmt.Fprintf(os.Stderr, "mabuchii daemon: git tracking: %v\n", err) }
	tracker := gittrack.NewTracker(s.store, func(paneID string) string {
		info, _ := s.mux.Get(paneID)
		return info.LaneID
	}, warn)
	socket := gittrack.TraceSocketPath(s.sockPath)
	listener, err := gittrack.Listen(socket, tracker.Command)
	if err != nil {
		warn(err) // the timer still finds changes
	} else {
		s.mux.SetPaneEnv(func(env []string) []string { return gittrack.PaneEnv(env, socket) })
	}
	var open []string
	for _, info := range s.mux.List() {
		if info.Alive {
			open = append(open, info.ID)
		}
	}
	tracker.Start(open)
	ctx, cancel := context.WithCancel(context.Background())
	unwatched := make(chan struct{})
	go func() {
		defer close(unwatched)
		s.store.WatchOutside(ctx, outsideEvery)
	}()
	return &gitWatch{tracker: tracker, listener: listener, unwatch: func() { cancel(); <-unwatched }}
}

// stopGitWatch ends git tracking. It waits for a running look at git, because the store is
// closed next.
func (s *Server) stopGitWatch() {
	s.mu.Lock()
	watch := s.git
	s.git = nil
	s.mu.Unlock()
	watch.stop()
}
