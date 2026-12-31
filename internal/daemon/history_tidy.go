package daemon

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"ofam.dev/mabuchii/internal/store"
)

const (
	historyTidyFirst      = 2 * time.Minute // a daemon that just started has other work
	historyTidyEvery      = time.Minute     // how often it is asked whether something is due
	historyTidyAgain      = time.Hour       // after an error
	eventRetentionCadence = time.Hour       // how often rolling event retention + incremental vacuum runs once caught up
)

// historyTidy removes old steps and expired events from the history, away from everything else.
type historyTidy struct {
	cancel context.CancelFunc
	ended  chan struct{}
}

func (s *Server) startHistoryTidy() *historyTidy {
	ctx, cancel := context.WithCancel(context.Background())
	h := &historyTidy{cancel: cancel, ended: make(chan struct{})}
	var lastRetention time.Time
	tidy := func(ctx context.Context) error {
		stepErr := s.dispatcher.TidyHistory(ctx)
		if lastRetention.IsZero() || time.Since(lastRetention) >= eventRetentionCadence {
			pruned, err := s.store.TidyEvents(ctx, time.Now())
			if err != nil {
				return errors.Join(stepErr, err)
			}
			// If we hit the batch cap, keep draining on the next tick; otherwise wait a full cadence.
			if pruned < store.EventPruneBatchLimit {
				_, vacErr := s.store.TidyVacuumIfNeeded(ctx)
				if vacErr != nil {
					return errors.Join(stepErr, vacErr)
				}
				lastRetention = time.Now()
			}
		}
		return stepErr
	}
	go h.run(ctx, tidy)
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
			fmt.Fprintf(os.Stderr, "mabuchii daemon: old steps in the history: %v\n", err)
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
