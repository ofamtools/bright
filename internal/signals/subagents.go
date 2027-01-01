package signals

import (
	"cmp"
	"slices"
	"strings"
	"sync"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// subagentTracker maintains live, strictly in-memory ephemeral subagents per parent
// pane across hook events and incremental transcript scans. Zero exported fields.
type subagentTracker struct {
	mu      sync.Mutex
	version uint64
	panes   map[string]*paneSubagentState
}

func newSubagentTracker() *subagentTracker {
	return &subagentTracker{panes: make(map[string]*paneSubagentState)}
}

func (t *subagentTracker) pane(paneID string, create bool) *paneSubagentState {
	st := t.panes[paneID]
	if st == nil && create {
		st = newPaneSubagentState()
		t.panes[paneID] = st
	}
	return st
}

func (t *subagentTracker) trackHook(paneID string, ev HookEvent, now time.Time) bool {
	paneID = strings.TrimSpace(paneID)
	if paneID == "" {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	id := strings.TrimSpace(ev.subagentID)
	if id == "" {
		id = strings.TrimSpace(ev.subagentName)
	}
	if id == "" {
		return false
	}
	event := strings.ToLower(strings.TrimSpace(ev.Event))
	if event == "subagentstop" || event == "subagent_stop" || event == "subagent.stop" {
		st := t.pane(paneID, false)
		if st == nil {
			return false
		}
		if st.stopHook(id, now) {
			t.version++
			return true
		}
		return false
	}
	st := t.pane(paneID, true)
	name := cmp.Or(strings.TrimSpace(ev.subagentName), shortSubagentID(id))
	sub := domain.Subagent{
		ID:             id,
		PaneID:         paneID,
		Name:           name,
		Source:         "hook",
		TranscriptPath: strings.TrimSpace(ev.subagentTranscript),
		StartedAt:      now,
		State:          domain.SubagentRunning,
	}
	if ev.subagentAsks {
		if sub.TranscriptPath == "" {
			sub.TranscriptPath = agentTranscript(ev.TranscriptPath, id)
		}
		if st.ask(sub) {
			t.version++
			return true
		}
		return false
	}
	asked := st.goesOn(id) // whatever else it says
	if st.startHook(sub) || asked {
		t.version++
		return true
	}
	return false
}

func (t *subagentTracker) clearHooks(paneID string) bool {
	paneID = strings.TrimSpace(paneID)
	if paneID == "" {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	st := t.pane(paneID, false)
	if st == nil {
		return false
	}
	if st.clearHooks() {
		t.version++
		return true
	}
	return false
}

func (t *subagentTracker) clearPane(paneID string) bool {
	paneID = strings.TrimSpace(paneID)
	if paneID == "" {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	st := t.panes[paneID]
	if st == nil {
		return false
	}
	had := st.hasActive() || st.hasEnded()
	delete(t.panes, paneID)
	if had {
		t.version++
	}
	return had
}

func (t *subagentTracker) pruneDeadPanes(alive map[string]bool) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	changed := false
	for paneID, st := range t.panes {
		if alive[paneID] {
			continue
		}
		if st.hasActive() || st.hasEnded() {
			changed = true
		}
		delete(t.panes, paneID)
	}
	if changed {
		t.version++
	}
	return changed
}

func (t *subagentTracker) scanTranscript(paneID, harness, path string) bool {
	paneID = strings.TrimSpace(paneID)
	path = strings.TrimSpace(path)
	if paneID == "" || path == "" {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	st := t.pane(paneID, true)
	changed := st.scanTranscript(paneID, harness, path)
	changed = st.settleAsks() || changed
	if st.noteOutput() || changed {
		t.version++
		return true
	}
	return false
}

func (t *subagentTracker) versionNum() uint64 {
	t.mu.Lock()
	v := t.version
	t.mu.Unlock()
	return v
}

func (t *subagentTracker) forPane(paneID string) []domain.Subagent {
	paneID = strings.TrimSpace(paneID)
	if paneID == "" {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	st := t.panes[paneID]
	if st == nil {
		return nil
	}
	return st.active()
}

func (t *subagentTracker) all() []domain.Subagent {
	t.mu.Lock()
	defer t.mu.Unlock()
	var out []domain.Subagent
	for _, st := range t.panes {
		out = append(out, st.active()...)
	}
	sortSubagents(out)
	return out
}

// paneSubagentState holds hook-driven and transcript-driven subagents for one pane.
// Zero exported fields.
type paneSubagentState struct {
	hooks      map[string]domain.Subagent
	stopped    map[string]time.Time
	transcript *transcriptSubagentScanner
	finished   map[string]domain.Subagent // hook-driven ones that ended
	asks       map[string]permissionAsk   // by the agent ID of the hook
	wrote      map[string]time.Time       // last output, by subagent ID
}

func newPaneSubagentState() *paneSubagentState {
	return &paneSubagentState{
		hooks:   make(map[string]domain.Subagent),
		stopped: make(map[string]time.Time),

		finished: make(map[string]domain.Subagent),
		asks:     make(map[string]permissionAsk),
	}
}

func (p *paneSubagentState) startHook(sub domain.Subagent) bool {
	delete(p.stopped, sub.ID)
	delete(p.finished, sub.ID)
	if prev, exists := p.hooks[sub.ID]; exists {
		changed := false
		if sub.Name != "" && prev.Name != sub.Name && prev.Name == shortSubagentID(sub.ID) {
			prev.Name = sub.Name
			changed = true
		}
		if sub.TranscriptPath != "" && prev.TranscriptPath != sub.TranscriptPath {
			prev.TranscriptPath = sub.TranscriptPath
			changed = true
		}
		if changed {
			p.hooks[sub.ID] = prev
		}
		return changed
	}
	p.hooks[sub.ID] = sub
	return true
}

func (p *paneSubagentState) stopHook(id string, now time.Time) bool {
	p.stopped[id] = now
	hook, hadHook := p.hooks[id]
	delete(p.hooks, id)
	hadTx := false
	if p.transcript != nil {
		hadTx = p.transcript.finish(id, domain.SubagentDone, now)
	}
	ask, asked := p.asks[id]
	delete(p.asks, id)
	if !hadHook && asked && !hadTx {
		hook, hadHook = ask.sub, true
	}
	if hadHook && !hadTx {
		hook.State, hook.Since = domain.SubagentDone, now
		p.finished[id] = hook
	}
	return hadHook || hadTx || asked
}

func (p *paneSubagentState) clearHooks() bool {
	asked := p.dropAsks()
	if len(p.hooks) == 0 {
		return asked
	}
	clear(p.hooks)
	return true
}

func (p *paneSubagentState) scanTranscript(paneID, harness, path string) bool {
	if p.transcript == nil {
		p.transcript = newTranscriptSubagentScanner()
	}
	return p.transcript.scan(paneID, harness, path, p.stopped)
}

func (p *paneSubagentState) hasEnded() bool {
	return len(p.finished) > 0 || p.transcript != nil && p.transcript.hasEnded()
}

func (p *paneSubagentState) hasActive() bool {
	if len(p.hooks) > 0 || len(p.asks) > 0 {
		return true
	}
	return p.transcript != nil && p.transcript.count() > 0
}

func (p *paneSubagentState) active() []domain.Subagent {
	if !p.hasActive() {
		return nil
	}
	out := make([]domain.Subagent, 0, len(p.hooks)+4)
	seenID := make(map[string]bool, len(p.hooks)+4)
	seenPath := make(map[string]bool, len(p.hooks)+4)
	for _, s := range p.hooks {
		seenID[s.ID] = true
		if s.TranscriptPath != "" {
			seenPath[s.TranscriptPath] = true
		}
		out = append(out, s)
	}
	if p.transcript != nil {
		for _, s := range p.transcript.list() {
			if seenID[s.ID] || (s.TranscriptPath != "" && seenPath[s.TranscriptPath]) {
				continue
			}
			if _, stopped := p.stopped[s.ID]; stopped {
				continue
			}
			seenID[s.ID] = true
			if s.TranscriptPath != "" {
				seenPath[s.TranscriptPath] = true
			}
			out = append(out, s)
		}
	}
	out = p.markAsks(out)
	sortSubagents(out)
	return out
}

func sortSubagents(list []domain.Subagent) {
	slices.SortFunc(list, func(a, b domain.Subagent) int {
		return cmp.Or(
			cmp.Compare(a.PaneID, b.PaneID),
			a.StartedAt.Compare(b.StartedAt),
			cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)),
			cmp.Compare(a.ID, b.ID),
		)
	})
}

func shortSubagentID(id string) string {
	id = strings.TrimSpace(id)
	if len(id) <= 12 {
		return id
	}
	return id[:8]
}

// ActiveSubagents returns a snapshot of all currently active ephemeral subagents
// across all panes (hook-driven and transcript-driven).
func (e *Extractor) ActiveSubagents() []domain.Subagent {
	if e == nil || e.subagents == nil {
		return nil
	}
	return e.subagents.all()
}

// SubagentsForPane returns all currently active ephemeral subagents belonging to paneID.
func (e *Extractor) SubagentsForPane(paneID string) []domain.Subagent {
	if e == nil || e.subagents == nil {
		return nil
	}
	return e.subagents.forPane(paneID)
}

// SubagentsVersion returns a monotonic counter incremented whenever the live
// ephemeral subagent set changes.
func (e *Extractor) SubagentsVersion() uint64 {
	if e == nil || e.subagents == nil {
		return 0
	}
	return e.subagents.versionNum()
}

// ClearSubagents drops all ephemeral subagents tracked for paneID (called when the
// parent pane exits, closes, or ends its session).
func (e *Extractor) ClearSubagents(paneID string) bool {
	if e == nil || e.subagents == nil {
		return false
	}
	return e.subagents.clearPane(paneID)
}

// PruneSubagentPanes removes tracked subagents for any pane ID not present in alive.
func (e *Extractor) PruneSubagentPanes(alive map[string]bool) bool {
	if e == nil || e.subagents == nil {
		return false
	}
	return e.subagents.pruneDeadPanes(alive)
}

// ScanTranscriptSubagents incrementally tails a pane's agent transcript file (Antigravity
// or Claude) and updates its live subagent set, returning true if the active set changed.
func (e *Extractor) ScanTranscriptSubagents(paneID, harness, path string) bool {
	if e == nil || e.subagents == nil {
		return false
	}
	return e.subagents.scanTranscript(paneID, harness, path)
}

func (e *Extractor) trackSubagentHook(paneID string, ev HookEvent, now time.Time) bool {
	if e == nil || e.subagents == nil {
		return false
	}
	return e.subagents.trackHook(paneID, ev, now)
}

func (e *Extractor) clearHookSubagents(paneID string) bool {
	if e == nil || e.subagents == nil {
		return false
	}
	return e.subagents.clearHooks(paneID)
}
