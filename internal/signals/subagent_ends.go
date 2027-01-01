package signals

// What is known of a subagent beyond that it runs: that it ended, well or not, that it waits for
// a person, and when it last wrote.

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// permissionAsk is a subagent that asked for a permission and has not gone on since.
type permissionAsk struct {
	sub  domain.Subagent // as listed when nothing else lists it
	size int64           // of its transcript when it asked; -1 if not known
}

// agentTranscript is the file of a subagent of Claude Code, next to that of its parent.
func agentTranscript(parent, agentID string) string {
	if !strings.HasSuffix(parent, ".jsonl") || agentID == "" || strings.ContainsAny(agentID, `/\`) {
		return ""
	}
	path := filepath.Join(strings.TrimSuffix(parent, ".jsonl"), "subagents", "agent-"+agentID+".jsonl")
	if _, err := os.Stat(path); err != nil {
		return ""
	}
	return path
}

func fileState(path string) (size int64, modTime time.Time) {
	info, err := os.Stat(path)
	if path == "" || err != nil {
		return -1, time.Time{}
	}
	return info.Size(), info.ModTime()
}

func (p *paneSubagentState) ask(sub domain.Subagent) bool {
	if _, asked := p.asks[sub.ID]; asked {
		return false
	}
	size, _ := fileState(sub.TranscriptPath)
	sub.State = domain.SubagentNeedsInput
	p.asks[sub.ID] = permissionAsk{sub: sub, size: size}
	return true
}

func (p *paneSubagentState) dropAsks() bool {
	had := len(p.asks) > 0
	clear(p.asks)
	return had
}

// settleAsks ends the asks of subagents that wrote again: they go on.
func (p *paneSubagentState) settleAsks() bool {
	changed := false
	for id, ask := range p.asks {
		if size, _ := fileState(ask.sub.TranscriptPath); ask.size >= 0 && size > ask.size {
			delete(p.asks, id)
			changed = true
		}
	}
	return changed
}

// noteOutput reads when each subagent last wrote. It reports a change only once a minute of
// one subagent, so that a busy one does not send the list all the time.
func (p *paneSubagentState) noteOutput() bool {
	changed := false
	wrote := map[string]time.Time{}
	for _, s := range p.active() {
		if _, at := fileState(s.TranscriptPath); !at.IsZero() {
			wrote[s.ID] = at
			changed = changed || !at.Truncate(time.Minute).Equal(p.wrote[s.ID].Truncate(time.Minute))
		}
	}
	p.wrote = wrote
	return changed
}

// withOutput is active with the time each one last wrote.
func (p *paneSubagentState) withOutput() []domain.Subagent {
	list := p.active()
	for i := range list {
		list[i].LastOutput = p.wrote[list[i].ID]
	}
	return list
}

// goesOn ends the ask of a subagent, and reports whether it had one.
func (p *paneSubagentState) goesOn(agentID string) bool {
	_, asked := p.asks[agentID]
	delete(p.asks, agentID)
	return asked
}

// hasEnded reports whether the transcript has ones that ended.
func (s *transcriptSubagentScanner) hasEnded() bool { return len(s.done) > 0 }

// markAsks puts needs_input on the listed subagents that asked, and adds those not listed.
func (p *paneSubagentState) markAsks(list []domain.Subagent) []domain.Subagent {
	for _, agentID := range slices.Sorted(maps.Keys(p.asks)) {
		ask := p.asks[agentID]
		at := slices.IndexFunc(list, func(s domain.Subagent) bool {
			return s.ID == agentID || p.transcript != nil && p.transcript.idOf(agentID) == s.ID ||
				ask.sub.TranscriptPath != "" && s.TranscriptPath == ask.sub.TranscriptPath
		})
		if at < 0 {
			list = append(list, ask.sub)
			continue
		}
		list[at].State, list[at].Since = domain.SubagentNeedsInput, ask.sub.StartedAt
	}
	return list
}

// ended lists those that ended after since, and forgets the older ones.
func (p *paneSubagentState) ended(since time.Time) []domain.Subagent {
	all := []map[string]domain.Subagent{p.finished}
	if p.transcript != nil {
		all = append(all, p.transcript.endedOnes())
	}
	seen := map[string]bool{}
	for _, s := range p.active() {
		seen[s.ID] = true
		seen[s.TranscriptPath] = s.TranscriptPath != ""
	}
	var out []domain.Subagent
	for _, ended := range all {
		for _, id := range slices.Sorted(maps.Keys(ended)) {
			s := ended[id]
			if !s.Since.After(since) {
				delete(ended, id)
				continue
			}
			if seen[s.ID] || s.TranscriptPath != "" && seen[s.TranscriptPath] {
				continue
			}
			seen[s.ID], seen[s.TranscriptPath] = true, s.TranscriptPath != ""
			out = append(out, s)
		}
	}
	return out
}

func (t *subagentTracker) dropAsks(paneID string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	st := t.pane(strings.TrimSpace(paneID), false)
	if st == nil || !st.dropAsks() {
		return false
	}
	t.version++
	return true
}

func (t *subagentTracker) listed(now time.Time, keep time.Duration) []domain.Subagent {
	t.mu.Lock()
	defer t.mu.Unlock()
	var out []domain.Subagent
	for _, st := range t.panes {
		out = append(out, st.withOutput()...)
		out = append(out, st.ended(now.Add(-keep))...)
	}
	sortSubagents(out)
	return out
}

// ListedSubagents is ActiveSubagents and those that ended less than keep before now.
func (e *Extractor) ListedSubagents(now time.Time, keep time.Duration) []domain.Subagent {
	if e == nil || e.subagents == nil {
		return nil
	}
	return e.subagents.listed(now, keep)
}

func (e *Extractor) dropSubagentAsks(paneID string) {
	if e != nil && e.subagents != nil {
		e.subagents.dropAsks(paneID)
	}
}
