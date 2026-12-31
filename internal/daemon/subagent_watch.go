package daemon

import (
	"context"
	"strings"
	"sync"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/o-agentkit/transcript"
)

const subagentWatchInterval = 1500 * time.Millisecond

// subagentWatch incrementally scans live panes' agent transcripts off the UI thread
// so transcript-driven subagents (Antigravity invoke_subagent, Claude Agent/Task)
// appear and vanish immediately in connected windows. Zero exported fields.
type subagentWatch struct {
	cancel context.CancelFunc
	ended  chan struct{}
	mu     sync.Mutex
	paths  map[string]string
}

func (s *Server) startSubagentWatch() *subagentWatch {
	ctx, cancel := context.WithCancel(context.Background())
	w := &subagentWatch{
		cancel: cancel,
		ended:  make(chan struct{}),
		paths:  make(map[string]string),
	}
	go w.run(ctx, s.scanLiveSubagentsOnce)
	return w
}

func (w *subagentWatch) run(ctx context.Context, scan func(context.Context)) {
	defer close(w.ended)
	tick := time.NewTicker(subagentWatchInterval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			scan(ctx)
		}
	}
}

func (w *subagentWatch) stop() {
	if w == nil {
		return
	}
	w.cancel()
	<-w.ended
}

func (w *subagentWatch) prune(alive map[string]bool) {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for id := range w.paths {
		if !alive[id] {
			delete(w.paths, id)
		}
	}
}

func (w *subagentWatch) lookup(paneID string) (string, bool) {
	if w == nil {
		return "", false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	p, ok := w.paths[paneID]
	return p, ok
}

func (w *subagentWatch) remember(paneID, path string) {
	if w == nil || path == "" {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.paths == nil {
		w.paths = make(map[string]string)
	}
	w.paths[paneID] = path
}

func (s *Server) subagentWatcher() *subagentWatch {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.subWatch
}

func (s *Server) stopSubagentWatch() {
	s.mu.Lock()
	w := s.subWatch
	s.subWatch = nil
	s.mu.Unlock()
	w.stop()
}

func (s *Server) broadcastSubagents() {
	if s.signals == nil {
		return
	}
	s.broadcast(pushEvent{Event: "subagents", Subagents: s.signals.ActiveSubagents()})
}

func (s *Server) scanLiveSubagentsOnce(ctx context.Context) {
	if s.signals == nil || s.mux == nil || s.store == nil || !s.work.begin() {
		return
	}
	defer s.work.end()

	before := s.signals.SubagentsVersion()
	panes := s.mux.List()
	alive := make(map[string]bool, len(panes))
	for _, p := range panes {
		if p.Alive {
			alive[p.ID] = true
		}
	}
	s.signals.PruneSubagentPanes(alive)
	s.pruneSignalPanes(panes)
	watch := s.subagentWatcher()
	watch.prune(alive)

	for _, p := range panes {
		if !p.Alive || ctx.Err() != nil {
			continue
		}
		tool := transcript.Tool(p.Harness)
		if tool != "antigravity" && tool != "claude" {
			continue
		}
		txPath, ok := watch.lookup(p.ID)
		if !ok {
			txPath = s.paneTranscriptPath(ctx, p.ID)
			if txPath != "" {
				watch.remember(p.ID, txPath)
			}
		}
		if txPath == "" {
			continue
		}
		s.signals.ScanTranscriptSubagents(p.ID, tool, txPath)
	}
	if s.signals.SubagentsVersion() != before {
		s.broadcastSubagents()
	}
}

func (s *Server) paneTranscriptPath(ctx context.Context, paneID string) string {
	if rec, err := s.store.Get(ctx, domain.Ref{Kind: "pane", ID: paneID}); err == nil {
		if p := strings.TrimSpace(rec.StringProp("transcriptPath")); p != "" {
			return p
		}
	}
	turns, err := s.store.List(ctx, domain.Query{
		Kind:    "turn",
		Filters: map[string]string{"paneId": paneID},
		Limit:   1,
	})
	if err != nil || len(turns) == 0 {
		return ""
	}
	return strings.TrimSpace(turns[0].StringProp("transcriptPath"))
}
