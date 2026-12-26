package daemon

import "time"

// startQueues begins to watch the queues. The daemon calls it when it can answer.
func (s *Server) startQueues() {} // not built yet

// stopQueues ends it and is false when that takes longer.
func (s *Server) stopQueues(_ time.Duration) bool { return true } // not built yet
