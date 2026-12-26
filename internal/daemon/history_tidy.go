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
)

// historyTidy removes old steps from the history, away from everything else.
type historyTidy struct {
	cancel context.CancelFunc
	ended  chan struct{}
}

func (s *Server) startHistoryTidy() *historyTidy {
	ctx, cancel := context.WithCancel(context.Background())
	h := &historyTidy{cancel: cancel, ended: make(chan struct{})}
	go func() {
		defer close(h.ended)
		wait := historyTidyFirst
		said := ""
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			wait = historyTidyEvery
			err := s.dispatcher.TidyHistory(ctx)
			if err == nil || errors.Is(err, context.Canceled) {
				said = ""
			} else if err.Error() != said {
				said = err.Error()
				fmt.Fprintf(os.Stderr, "bright daemon: old steps in the history: %v\n", err)
			}
		}
	}()
	return h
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
