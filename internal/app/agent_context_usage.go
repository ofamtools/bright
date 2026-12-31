package app

import (
	"cmp"
	"context"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/o-agentkit/transcript"
	"ofam.dev/o-tui/actionbar"
	"ofam.dev/o-tui/screen"
)

type cachedTranscriptFile struct {
	modTime time.Time
	size    int64
	usage   transcript.ContextUsage
	ok      bool
}

type paneContextSample struct {
	paneID string
	title  string
	usage  transcript.ContextUsage
}

// contextUsageSampler polls active agent panes' transcripts on a background goroutine
// so Draw never performs disk I/O or JSON decoding.
type contextUsageSampler struct {
	mu       sync.Mutex
	byPane   map[string]paneContextSample
	files    map[string]cachedTranscriptFile
	stop     chan struct{}
	stopOnce sync.Once
}

func newContextUsageSampler() *contextUsageSampler {
	return &contextUsageSampler{
		byPane: make(map[string]paneContextSample),
		files:  make(map[string]cachedTranscriptFile),
		stop:   make(chan struct{}),
	}
}

func (s *contextUsageSampler) snapshot(paneID string) (paneContextSample, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.byPane[paneID]
	return v, ok
}

func (s *contextUsageSampler) highest() (paneContextSample, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var best paneContextSample
	var found bool
	for _, v := range s.byPane {
		if !found || v.usage.Percent > best.usage.Percent || (v.usage.Percent == best.usage.Percent && v.usage.UsedTokens > best.usage.UsedTokens) {
			best = v
			found = true
		}
	}
	return best, found
}

func (s *contextUsageSampler) set(paneID, title string, u transcript.ContextUsage) {
	s.mu.Lock()
	s.byPane[paneID] = paneContextSample{paneID: paneID, title: title, usage: u}
	s.mu.Unlock()
}

func (s *contextUsageSampler) readFileCached(tool, path string) (transcript.ContextUsage, bool) {
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return transcript.ContextUsage{}, false
	}
	s.mu.Lock()
	if prev, ok := s.files[path]; ok && prev.modTime.Equal(st.ModTime()) && prev.size == st.Size() {
		s.mu.Unlock()
		return prev.usage, prev.ok
	}
	s.mu.Unlock()

	u, ok := transcript.ReadContextUsage(tool, path, 0, nil)
	s.mu.Lock()
	s.files[path] = cachedTranscriptFile{modTime: st.ModTime(), size: st.Size(), usage: u, ok: ok}
	s.mu.Unlock()
	return u, ok
}

func (s *contextUsageSampler) close() {
	if s != nil {
		s.stopOnce.Do(func() { close(s.stop) })
	}
}

// contextUsageTable binds each App to its encapsulated contextUsageSampler without
// adding fields to App or uiState (mirroring sysStatsTable).
type contextUsageTable struct {
	mu        sync.Mutex
	byApp     map[*App]*contextUsageSampler
	autoStart bool
}

var appContextUsage = &contextUsageTable{
	byApp:     make(map[*App]*contextUsageSampler),
	autoStart: true,
}

func (t *contextUsageTable) getOrStart(a *App) *contextUsageSampler {
	t.mu.Lock()
	if s, ok := t.byApp[a]; ok {
		t.mu.Unlock()
		return s
	}
	s := newContextUsageSampler()
	t.byApp[a] = s
	start := t.autoStart
	t.mu.Unlock()
	if start {
		go a.runContextUsageLoop(s)
	}
	return s
}

func (t *contextUsageTable) setAutoStart(enabled bool) {
	t.mu.Lock()
	t.autoStart = enabled
	t.mu.Unlock()
}

func (t *contextUsageTable) remove(a *App) *contextUsageSampler {
	t.mu.Lock()
	s := t.byApp[a]
	delete(t.byApp, a)
	t.mu.Unlock()
	return s
}

func (a *App) stopAgentContextUsage() {
	if s := appContextUsage.remove(a); s != nil {
		s.close()
	}
}

func (t *contextUsageTable) peek(a *App) *contextUsageSampler {
	t.mu.Lock()
	s := t.byApp[a]
	t.mu.Unlock()
	return s
}

func (a *App) runContextUsageLoop(s *contextUsageSampler) {
	a.pollAgentContextUsage(s)
	for {
		sec := a.ui.settingInt(domain.AgentContextPollSecSetting, 5)
		if sec < 1 {
			sec = 5
		}
		timer := time.NewTimer(time.Duration(sec) * time.Second)
		select {
		case <-s.stop:
			timer.Stop()
			return
		case <-timer.C:
			if a.ui.settingBool(domain.AgentContextUsageSetting, true) {
				a.pollAgentContextUsage(s)
			}
		}
	}
}

func (a *App) pollAgentContextUsage(s *contextUsageSampler) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return
	}
	panes := a.lib.latestRecords("pane", 100)
	if len(panes) == 0 {
		return
	}
	recentByTool := make(map[string][]string)
	since := time.Now().Add(-6 * time.Hour)

	for _, rec := range panes {
		if rec.BoolProp("archived") {
			continue
		}
		tool := transcript.Tool(rec.StringProp("harness"))
		if tool == "" || !transcript.Saves(tool) {
			continue
		}
		status := strings.ToLower(strings.TrimSpace(rec.StringProp("runStatus")))
		if status == "exited" {
			continue
		}
		paths, loaded := recentByTool[tool]
		if !loaded {
			paths = transcript.Find(home, tool, since)
			recentByTool[tool] = paths
		}
		if len(paths) == 0 {
			continue
		}
		sessionID := strings.TrimSpace(rec.StringProp("sessionId"))
		var matchPath string
		if sessionID != "" {
			for _, p := range paths {
				if strings.EqualFold(transcript.SessionOf(tool, p), sessionID) || strings.Contains(p, sessionID) {
					matchPath = p
					break
				}
			}
		}
		if matchPath == "" && len(paths) == 1 {
			matchPath = paths[0]
		}
		if matchPath == "" {
			continue
		}
		// Ensure absolute path before reading.
		if !filepath.IsAbs(matchPath) {
			continue
		}
		u, ok := s.readFileCached(tool, matchPath)
		if !ok || u.UsedTokens <= 0 {
			continue
		}
		title := cmp.Or(rec.Title(), rec.ID)
		s.set(rec.ID, title, u)
		pct := int(math.Round(u.Percent))
		if a.store != nil && (rec.IntProp("contextUsed") != int(u.UsedTokens) || rec.IntProp("contextWindow") != int(u.WindowTokens) || rec.IntProp("contextPct") != pct) {
			_, _ = a.store.Patch(context.Background(), rec.Ref(), map[string]any{
				"contextUsed":   int(u.UsedTokens),
				"contextWindow": int(u.WindowTokens),
				"contextPct":    pct,
			})
		}
	}
}

func (a *App) setAgentContextUsageForTest(paneID, title string, u transcript.ContextUsage) {
	s := appContextUsage.getOrStart(a)
	s.set(paneID, title, u)
}

func (a *App) contextUsageDetails(paneID string) (transcript.ContextUsage, string, bool) {
	if s := appContextUsage.peek(a); s != nil {
		if sample, ok := s.snapshot(paneID); ok {
			return sample.usage, sample.title, true
		}
	}
	if rec, ok := a.recordFor(domain.Ref{Kind: "pane", ID: paneID}); ok {
		if u, has := paneRecordContextUsage(rec); has {
			return u, cmp.Or(rec.Title(), rec.ID), true
		}
	}
	return transcript.ContextUsage{}, "", false
}

func paneRecordContextUsage(rec domain.Record) (transcript.ContextUsage, bool) {
	used := int64(rec.IntProp("contextUsed"))
	win := int64(rec.IntProp("contextWindow"))
	pct := float64(rec.IntProp("contextPct"))
	if used <= 0 && pct <= 0 {
		return transcript.ContextUsage{}, false
	}
	if win <= 0 && used > 0 {
		win = transcript.DefaultContextWindow(rec.StringProp("model"))
	}
	if pct <= 0 && used > 0 && win > 0 {
		pct = min(100, (float64(used)*100)/float64(win))
	}
	return transcript.ContextUsage{
		Model:        rec.StringProp("model"),
		UsedTokens:   used,
		WindowTokens: win,
		Percent:      pct,
	}, true
}

// activeContextMeter selects the most relevant agent pane's live context-window usage
// for display on the bottom bar without doing any disk I/O during Draw.
func (a *App) activeContextMeter(facts domain.Facts) *actionbar.ContextMeter {
	if !a.ui.settingBool(domain.AgentContextUsageSetting, true) {
		return nil
	}
	s := appContextUsage.getOrStart(a)

	var (
		paneID string
		title  string
		u      transcript.ContextUsage
		found  bool
	)

	// 1. Attached live terminal pane wins first.
	if attachedID, attached := a.ui.attachedTerminal(); attached && attachedID != "" {
		if sample, ok := s.snapshot(attachedID); ok {
			paneID, title, u, found = sample.paneID, sample.title, sample.usage, true
		} else if rec, ok := a.recordFor(domain.Ref{Kind: "pane", ID: attachedID}); ok {
			if ru, has := paneRecordContextUsage(rec); has {
				paneID, title, u, found = rec.ID, cmp.Or(rec.Title(), rec.ID), ru, true
			}
		}
	}

	// 2. Focused pane (or record linked to a paneId) wins next.
	if !found && facts.FocusedKind == "pane" && facts.FocusedID != "" {
		if sample, ok := s.snapshot(facts.FocusedID); ok {
			paneID, title, u, found = sample.paneID, sample.title, sample.usage, true
		} else if rec, ok := a.recordFor(domain.Ref{Kind: "pane", ID: facts.FocusedID}); ok {
			if ru, has := paneRecordContextUsage(rec); has {
				paneID, title, u, found = rec.ID, cmp.Or(rec.Title(), rec.ID), ru, true
			}
		}
	}

	// 3. Otherwise show the highest-fill active agent pane from cache or stored pane records.
	if !found {
		if best, ok := s.highest(); ok {
			paneID, title, u, found = best.paneID, best.title, best.usage, true
		}
	}
	if !found {
		for _, rec := range a.lib.latestRecords("pane", 60) {
			if rec.BoolProp("archived") || strings.EqualFold(rec.StringProp("runStatus"), "exited") {
				continue
			}
			ru, has := paneRecordContextUsage(rec)
			if !has {
				continue
			}
			if !found || ru.Percent > u.Percent {
				paneID, title, u, found = rec.ID, cmp.Or(rec.Title(), rec.ID), ru, true
			}
		}
	}
	if !found {
		return nil
	}

	usedText := ""
	if u.UsedTokens > 0 && u.WindowTokens > 0 {
		usedText = transcript.FormatContextTokens(u.UsedTokens) + "/" + transcript.FormatContextTokens(u.WindowTokens)
	} else if u.UsedTokens > 0 {
		usedText = transcript.FormatContextTokens(u.UsedTokens)
	}
	_ = title
	return &actionbar.ContextMeter{
		Label:    "ctx",
		UsedText: usedText,
		Percent:  int(math.Round(u.Percent)),
		WarnPct:  a.ui.settingInt(domain.AgentContextWarnPctSetting, 60),
		CritPct:  a.ui.settingInt(domain.AgentContextCritPctSetting, 85),
		BarWidth: 4,
		Hit:      screen.HitZone{Scope: "shell", Kind: actionbar.HitKindContext, ID: paneID},
	}
}
