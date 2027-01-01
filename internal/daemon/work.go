package daemon

import (
	"context"
	"fmt"
	"os"
	"sync"
	"time"
)

// stopWithin is how long a stop waits for work that is under way. An upgrade has to answer
// again within 5 seconds. What takes longer fails at its next write, because the store is
// closed by then.
const stopWithin = 2 * time.Second

// work counts what writes to the store for somebody else: requests of clients and changes of
// panes. After it was shut nothing new begins.
type work struct {
	mu   sync.Mutex
	busy int
	shut chan struct{} // closed when it was shut and nothing is under way any more
}

func (w *work) begin() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.shut != nil {
		return false
	}
	w.busy++
	return true
}

func (w *work) end() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.busy--
	if w.shut != nil && w.busy == 0 {
		close(w.shut)
	}
}

// finish shuts it and waits for what is under way, but only so long.
func (w *work) finish(limit time.Duration) bool {
	w.mu.Lock()
	if w.shut == nil {
		w.shut = make(chan struct{})
		if w.busy == 0 {
			close(w.shut)
		}
	}
	shut := w.shut
	w.mu.Unlock()
	select {
	case <-shut:
		return true
	case <-time.After(limit):
		return false
	}
}

// stopWork ends everything that writes to the store. A quit and an upgrade both close the
// store next.
func (s *Server) stopWork() {
	end := time.Now().Add(stopWithin)
	late := func(what string) {
		fmt.Fprintf(os.Stderr, "mabuchii daemon: stopping does not wait any longer for %s\n", what)
	}
	webStopped := s.stopWeb(end)
	s.data.end()
	if !s.stopQueues(time.Until(end)) { // before the pipelines, because it starts them
		late("a queue")
	}
	if !s.pipeline.Stop(time.Until(end)) { // early, because schedules and requests wait for runs
		late("a pipeline")
	}
	if !s.scheduler.StopWithin(time.Until(end)) {
		late("a schedule")
	}
	if !s.pipeline.StopCleanups(time.Until(end)) {
		late("the removal of a worktree, which the next cleanup finishes")
	}
	if !s.work.finish(time.Until(end)) {
		late("a request")
	}
	s.stopGitWatch()
	s.stopHistoryTidy()
	s.stopPostUpdateHooks(time.Until(end))
	s.stopUsageRefresher()
	s.stopSubagentWatch()
	s.subBoard.stop()
	s.dispatcher.Releases().Stop()
	s.stopSourceWatch()
	s.stopCourier()
	s.settler.Stop()
	s.storePush.stop()
	<-webStopped
}

// stopWeb ends the web server while the other work ends, because its requests write too.
func (s *Server) stopWeb(end time.Time) <-chan struct{} {
	s.mu.Lock()
	ws := s.webSrv
	s.webSrv = nil
	s.mu.Unlock()
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		if ws != nil {
			ctx, cancel := context.WithDeadline(context.Background(), end)
			defer cancel()
			_ = ws.Stop(ctx)
		}
	}()
	return stopped
}
