package daemon

import (
	"cmp"
	"context"
	"strings"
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
}

func (s *Server) startSubagentWatch() *subagentWatch {
	ctx, cancel := context.WithCancel(context.Background())
	w := &subagentWatch{cancel: cancel, ended: make(chan struct{})}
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

	for _, p := range panes {
		if !p.Alive || ctx.Err() != nil {
			continue
		}
		harness, txPath := s.paneTranscriptPath(ctx, p.ID, p.Harness)
		if txPath == "" {
			continue
		}
		tool := transcript.Tool(harness)
		if tool != "antigravity" && tool != "claude" {
			continue
		}
		s.signals.ScanTranscriptSubagents(p.ID, tool, txPath)
	}
	if s.signals.SubagentsVersion() != before {
		s.broadcastSubagents()
	}
}

func (s *Server) paneTranscriptPath(ctx context.Context, paneID, fallbackHarness string) (harness, path string) {
	harness = fallbackHarness
	if rec, err := s.store.Get(ctx, domain.Ref{Kind: "pane", ID: paneID}); err == nil {
		harness = cmp.Or(strings.TrimSpace(rec.StringProp("harness")), harness)
		if p := strings.TrimSpace(rec.StringProp("transcriptPath")); p != "" {
			return harness, p
		}
	}
	turns, err := s.store.List(ctx, domain.Query{Kind: "turn", Filters: map[string]string{"paneId": paneID}})
	if err != nil || len(turns) == 0 {
		return harness, ""
	}
	var newest domain.Record
	for _, tr := range turns {
		if strings.TrimSpace(tr.StringProp("transcriptPath")) == "" {
			continue
		}
		if newest.ID == "" || tr.CreatedAt.After(newest.CreatedAt) {
			newest = tr
		}
	}
	if newest.ID == "" {
		return harness, ""
	}
	return cmp.Or(strings.TrimSpace(newest.StringProp("harness")), harness), strings.TrimSpace(newest.StringProp("transcriptPath"))
}
