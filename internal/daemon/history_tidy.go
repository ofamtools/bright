package daemon

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"
)

const (
	historyTidyFirst = 2 * time.Minute // a daemon that just started has other work
	historyTidyEvery = time.Minute     // how often it is asked whether something is due
	historyTidyAgain = time.Hour       // after an error
)

// historyTidy removes old steps from the history, away from everything else.
type historyTidy struct {
	cancel context.CancelFunc
	ended  chan struct{}
}

func (s *Server) startHistoryTidy() *historyTidy {
	ctx, cancel := context.WithCancel(context.Background())
	h := &historyTidy{cancel: cancel, ended: make(chan struct{})}
	go h.run(ctx, s.dispatcher.TidyHistory)
	return h
}

func (h *historyTidy) run(ctx context.Context, tidy func(context.Context) error) {
	defer close(h.ended)
	wait := historyTidyFirst
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = historyTidyEvery
		if err := tidy(ctx); err != nil && !errors.Is(err, context.Canceled) {
			wait = historyTidyAgain
			fmt.Fprintf(os.Stderr, "bright daemon: old steps in the history: %v\n", err)
		}
	}
}

// stop waits for the piece that is at work, because the store is closed next.
func (h *historyTidy) stop() {
	if h == nil {
		return
	}
	h.cancel()
	<-h.ended
}

func (s *Server) stopHistoryTidy() {
	s.mu.Lock()
	tidy := s.tidy
	s.tidy = nil
	s.mu.Unlock()
	tidy.stop()
}
