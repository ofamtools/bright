package daemon

import (
	"context"
	"fmt"
	"os"
	"time"

	"ofam.dev/mabuchii/internal/daemon/upgradehooks"
)

// AllowPostUpdateHooks enables automatic post-update hooks and scripts/release/pipelines.json
// sync after the daemon starts or upgrades. Only the daemon entry point enables this so tests
// that instantiate Server never execute host hooks unless explicitly invoked.
func (s *Server) AllowPostUpdateHooks() { s.postHooks = true }

type postUpdateRunner struct {
	cancel context.CancelFunc
	done   <-chan upgradehooks.Report
}

func (r *postUpdateRunner) stop(limit time.Duration) {
	if r == nil {
		return
	}
	r.cancel()
	if limit <= 0 {
		return
	}
	select {
	case <-r.done:
	case <-time.After(limit):
	}
}

func (s *Server) startPostUpdateHooks(parent context.Context) *postUpdateRunner {
	if !s.postHooks {
		return nil
	}
	ctx, cancel := context.WithCancel(parent)
	done := upgradehooks.RunAsync(ctx, s.store, upgradehooks.Options{
		DBPath:     s.dbPath,
		SocketPath: s.sockPath,
		Log: func(format string, args ...any) {
			fmt.Fprintf(os.Stderr, "mabuchii daemon: "+format+"\n", args...)
		},
		OnPostUpdate: func(rep upgradehooks.Report) {
			s.broadcast(pushEvent{Event: upgradehooks.EventPostUpdate, Text: rep.CurrentVersion})
		},
	})
	return &postUpdateRunner{cancel: cancel, done: done}
}

func (s *Server) stopPostUpdateHooks(limit time.Duration) {
	s.mu.Lock()
	r := s.postRun
	s.postRun = nil
	s.mu.Unlock()
	r.stop(limit)
}
