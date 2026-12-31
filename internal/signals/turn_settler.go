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
	// waitingEvery is how often the turns that wait for helpers of their agent are looked at.
	waitingEvery = time.Minute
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
	quit    chan struct{} // closed when it was stopped
}

func NewSettler(ex *Extractor) *Settler {
	return &Settler{ex: ex, sights: map[string]paneSight{}, settled: map[string]time.Time{}, timers: map[string]*time.Timer{}, quit: make(chan struct{})}
}

// Watch looks now and then for the turns that wait for helpers of their agent, also when nothing
// changes in their pane: the end of the wait may have been missed, or never comes.
func (s *Settler) Watch() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return
	}
	s.work.Add(1)
	go func() {
		defer s.work.Done()
		tick := time.NewTicker(waitingEvery)
		defer tick.Stop()
		for {
			for _, pane := range s.ex.waitingPanes(context.Background()) {
				s.Later(pane)
			}
			select {
			case <-s.quit:
				return
			case <-tick.C:
			}
		}
	}()
}

// Due reports whether the turn of a pane needs a look: always when the pane changed how it
// is, and at most once per runningEvery while its status stays the same (including needs_input
// and idle, where animated spinners or subagent clocks repaint the screen every few hundred ms).
func (s *Settler) Due(paneID, status string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	last, now := s.sights[paneID], time.Now()
	if last.status != "" && last.status == status && now.Sub(last.at) < runningEvery {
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

// PrunePanes evicts tracked sight and settle timestamps for any pane ID not present in live.
func (s *Settler) PrunePanes(live map[string]struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for paneID := range s.sights {
		if _, ok := live[paneID]; !ok {
			delete(s.sights, paneID)
		}
	}
	for paneID := range s.settled {
		if _, ok := live[paneID]; !ok {
			delete(s.settled, paneID)
		}
	}
}

// Stop ends the work and waits for a write that is under way.
func (s *Settler) Stop() {
	s.mu.Lock()
	if !s.stopped {
		close(s.quit)
	}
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
