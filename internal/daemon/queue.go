package daemon

import (
	"time"

	"ofam.dev/mabuchii/internal/queue"
)

// startQueues begins to watch the queues. The daemon calls it when it can answer.
func (s *Server) startQueues() {
	k := queue.NewKeeper(s.store, s.pipeline)
	k.Use(s.dispatcher.TellPane, s.dispatcher.BranchHead, s.dispatcher.BranchStands)
	s.mu.Lock()
	s.queues = k
	s.mu.Unlock()
	k.Start()
}

// stopQueues ends it and is false when that takes longer.
func (s *Server) stopQueues(limit time.Duration) bool {
	s.mu.Lock()
	k := s.queues
	s.queues = nil
	s.mu.Unlock()
	return k == nil || k.Stop(limit)
}
