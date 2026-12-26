package signals

import (
	"context"
	"sync"
	"time"
)

const (
	// settleAfter lets the tool finish writing its file.
	settleAfter = 700 * time.Millisecond
	// settleEvery is the least time between two looks for one pane.
	settleEvery = 5 * time.Second
	// runningEvery is how often the turn of a running pane is looked at.
	runningEvery = 3 * time.Second
)

// paneSight is when the turn of a pane was last looked at, and how the pane was.
type paneSight struct {
	status string
	at     time.Time
}

// Settler looks for the turns of panes that fell silent, in the background, so that no pane
// waits for a file.
type Settler struct {
	mu      sync.Mutex
	ex      *Extractor
	sights  map[string]paneSight
	settled map[string]time.Time
	timers  map[string]*time.Timer
	work    sync.WaitGroup
	stopped bool
}

func NewSettler(ex *Extractor) *Settler {
	return &Settler{ex: ex, sights: map[string]paneSight{}, settled: map[string]time.Time{}, timers: map[string]*time.Timer{}}
}

// Due reports whether the turn of a pane needs a look: always when the pane changed how it
// is, and now and then while it runs. It keeps a busy screen from costing much.
func (s *Settler) Due(paneID, status string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	last, now := s.sights[paneID], time.Now()
	if status == "running" && last.status == status && now.Sub(last.at) < runningEvery {
		return false
	}
	s.sights[paneID] = paneSight{status: status, at: now}
	return true
}

// Later looks for the turns of a pane soon, once for all the calls until then.
func (s *Settler) Later(paneID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped || s.timers[paneID] != nil {
		return
	}
	s.work.Add(1)
	wait := max(settleAfter, time.Until(s.settled[paneID].Add(settleEvery)))
	s.timers[paneID] = time.AfterFunc(wait, func() {
		defer s.work.Done()
		s.mu.Lock()
		delete(s.timers, paneID)
		s.settled[paneID] = time.Now()
		stopped := s.stopped
		s.mu.Unlock()
		if !stopped {
			s.ex.Settle(context.Background(), paneID)
		}
	})
}

// Stop ends the work and waits for a write that is under way.
func (s *Settler) Stop() {
	s.mu.Lock()
	s.stopped = true
	for id, timer := range s.timers {
		if timer.Stop() {
			delete(s.timers, id)
			s.work.Done()
		}
	}
	s.mu.Unlock()
	s.work.Wait()
}
