package contextusage

import (
	"cmp"
	"fmt"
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

// Sample holds the latest observed context-window usage for one agent pane.
type Sample struct {
	PaneID string
	Title  string
	Usage  transcript.ContextUsage
}

type cachedGlob struct {
	at    time.Time
	paths []string
}

// Sampler caches parsed agent transcripts on a background goroutine so Draw
// never performs disk I/O or JSON decoding.
type Sampler struct {
	mu       sync.Mutex
	byPane   map[string]Sample
	files    map[string]cachedTranscriptFile
	globs    map[string]cachedGlob
	stop     chan struct{}
	stopOnce sync.Once
}

func NewSampler() *Sampler {
	return &Sampler{
		byPane: make(map[string]Sample),
		files:  make(map[string]cachedTranscriptFile),
		globs:  make(map[string]cachedGlob),
		stop:   make(chan struct{}),
	}
}

func (s *Sampler) Snapshot(paneID string) (Sample, bool) {
	if s == nil {
		return Sample{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.byPane[paneID]
	return v, ok
}

func (s *Sampler) Highest() (Sample, bool) {
	if s == nil {
		return Sample{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var best Sample
	var found bool
	for _, v := range s.byPane {
		if !found || v.Usage.Percent > best.Usage.Percent || (v.Usage.Percent == best.Usage.Percent && v.Usage.UsedTokens > best.Usage.UsedTokens) {
			best = v
			found = true
		}
	}
	return best, found
}

func (s *Sampler) Set(paneID, title string, u transcript.ContextUsage) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.byPane[paneID] = Sample{PaneID: paneID, Title: title, Usage: u}
	s.mu.Unlock()
}

func (s *Sampler) ReadFileCached(tool, path string) (transcript.ContextUsage, bool) {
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

func (s *Sampler) Close() {
	if s != nil {
		s.stopOnce.Do(func() { close(s.stop) })
	}
}

// RunLoop polls agent transcripts on the caller-provided interval until Close is called.
func (s *Sampler) RunLoop(interval func() time.Duration, enabled func() bool, poll func(*Sampler)) {
	if s == nil || poll == nil {
		return
	}
	poll(s)
	for {
		d := 5 * time.Second
		if interval != nil {
			if got := interval(); got >= time.Second {
				d = got
			}
		}
		timer := time.NewTimer(d)
		select {
		case <-s.stop:
			timer.Stop()
			return
		case <-timer.C:
			if enabled == nil || enabled() {
				poll(s)
			}
		}
	}
}

const globCacheTTL = 30 * time.Second

func (s *Sampler) findTranscriptsCached(home, tool string, since time.Time) []string {
	now := time.Now()
	s.mu.Lock()
	if prev, ok := s.globs[tool]; ok && now.Sub(prev.at) < globCacheTTL {
		paths := prev.paths
		s.mu.Unlock()
		return paths
	}
	s.mu.Unlock()
	paths := transcript.Find(home, tool, since)
	s.mu.Lock()
	s.globs[tool] = cachedGlob{at: now, paths: paths}
	s.mu.Unlock()
	return paths
}

// PollPanes scans active agent transcripts for the given pane records, updates s,
// and invokes patch whenever a pane's persisted context properties changed.
func (s *Sampler) PollPanes(panes []domain.Record, patch func(domain.Ref, map[string]any)) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" || len(panes) == 0 {
		return
	}
	recentByTool := make(map[string][]string)
	since := time.Now().Add(-6 * time.Hour)

	for _, rec := range panes {
		if rec.BoolProp("archived") {
			continue
		}
		if u, has := RecordUsage(rec); has {
			if _, already := s.Snapshot(rec.ID); !already {
				s.Set(rec.ID, cmp.Or(rec.Title(), rec.ID), u)
			}
		}
		tool := transcript.Tool(rec.StringProp("harness"))
		if tool == "" || !transcript.Saves(tool) {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(rec.StringProp("runStatus")), "exited") {
			continue
		}
		paths, loaded := recentByTool[tool]
		if !loaded {
			paths = s.findTranscriptsCached(home, tool, since)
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
		if matchPath == "" || !filepath.IsAbs(matchPath) {
			continue
		}
		u, ok := s.ReadFileCached(tool, matchPath)
		if !ok || u.UsedTokens <= 0 {
			continue
		}
		s.Set(rec.ID, cmp.Or(rec.Title(), rec.ID), u)
		pct := int(math.Round(u.Percent))
		if patch != nil && (rec.IntProp("contextUsed") != int(u.UsedTokens) || rec.IntProp("contextWindow") != int(u.WindowTokens) || rec.IntProp("contextPct") != pct) {
			patch(rec.Ref(), map[string]any{
				"contextUsed":   int(u.UsedTokens),
				"contextWindow": int(u.WindowTokens),
				"contextPct":    pct,
			})
		}
	}
}

// Table binds each owner key to its encapsulated Sampler without adding fields
// to the owner struct.
type Table[K comparable] struct {
	mu        sync.Mutex
	byKey     map[K]*Sampler
	autoStart bool
}

func NewTable[K comparable]() *Table[K] {
	return &Table[K]{
		byKey:     make(map[K]*Sampler),
		autoStart: true,
	}
}

func (t *Table[K]) SetAutoStart(enabled bool) {
	t.mu.Lock()
	t.autoStart = enabled
	t.mu.Unlock()
}

func (t *Table[K]) GetOrStart(key K, start func(*Sampler)) *Sampler {
	t.mu.Lock()
	if s, ok := t.byKey[key]; ok {
		t.mu.Unlock()
		return s
	}
	s := NewSampler()
	t.byKey[key] = s
	run := t.autoStart && start != nil
	t.mu.Unlock()
	if run {
		go start(s)
	}
	return s
}

func (t *Table[K]) Peek(key K) *Sampler {
	t.mu.Lock()
	s := t.byKey[key]
	t.mu.Unlock()
	return s
}

func (t *Table[K]) Remove(key K) *Sampler {
	t.mu.Lock()
	s := t.byKey[key]
	delete(t.byKey, key)
	t.mu.Unlock()
	return s
}

// RecordUsage reads persisted context-usage properties from a pane record.
func RecordUsage(rec domain.Record) (transcript.ContextUsage, bool) {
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

// SelectActive picks the most relevant pane sample (attached > focused > highest
// cached > highest active stored pane) without performing any disk I/O.
func SelectActive(
	s *Sampler,
	attachedID string,
	facts domain.Facts,
	recordFor func(domain.Ref) (domain.Record, bool),
	latestPanes func() []domain.Record,
) (Sample, bool) {
	lookup := func(id string) (Sample, bool) {
		if id == "" {
			return Sample{}, false
		}
		if sample, ok := s.Snapshot(id); ok {
			return sample, true
		}
		if recordFor != nil {
			if rec, ok := recordFor(domain.Ref{Kind: "pane", ID: id}); ok {
				if u, has := RecordUsage(rec); has {
					return Sample{PaneID: rec.ID, Title: cmp.Or(rec.Title(), rec.ID), Usage: u}, true
				}
			}
		}
		return Sample{}, false
	}
	if sample, ok := lookup(attachedID); ok {
		return sample, true
	}
	if facts.FocusedKind == "pane" {
		if sample, ok := lookup(facts.FocusedID); ok {
			return sample, true
		}
	}
	if best, ok := s.Highest(); ok {
		return best, true
	}
	if latestPanes != nil {
		var best Sample
		var found bool
		for _, rec := range latestPanes() {
			if rec.BoolProp("archived") || strings.EqualFold(rec.StringProp("runStatus"), "exited") {
				continue
			}
			u, has := RecordUsage(rec)
			if !has {
				continue
			}
			if !found || u.Percent > best.Usage.Percent {
				best = Sample{PaneID: rec.ID, Title: cmp.Or(rec.Title(), rec.ID), Usage: u}
				found = true
			}
		}
		if found {
			return best, true
		}
	}
	return Sample{}, false
}

// BuildMeter formats a Sample into an actionbar.ContextMeter value.
func BuildMeter(sample Sample, warnPct, critPct int) *actionbar.ContextMeter {
	u := sample.Usage
	usedText := ""
	if u.UsedTokens > 0 && u.WindowTokens > 0 {
		usedText = transcript.FormatContextTokens(u.UsedTokens) + "/" + transcript.FormatContextTokens(u.WindowTokens)
	} else if u.UsedTokens > 0 {
		usedText = transcript.FormatContextTokens(u.UsedTokens)
	}
	return &actionbar.ContextMeter{
		Label:    "ctx",
		UsedText: usedText,
		Percent:  int(math.Round(u.Percent)),
		WarnPct:  warnPct,
		CritPct:  critPct,
		BarWidth: 4,
		Hit:      screen.HitZone{Scope: "shell", Kind: actionbar.HitKindContext, ID: sample.PaneID},
	}
}

// HoverDescription formats the bottom-bar hover readout for a context meter hit.
func HoverDescription(paneID, title string, u transcript.ContextUsage, found bool, meter *actionbar.ContextMeter) string {
	if found {
		modelPart := ""
		if u.Model != "" {
			modelPart = " · " + u.Model
		}
		return fmt.Sprintf("%s · %s/%s (%.0f%%)%s — click to open",
			cmp.Or(title, paneID),
			transcript.FormatContextTokens(u.UsedTokens),
			transcript.FormatContextTokens(u.WindowTokens),
			u.Percent,
			modelPart,
		)
	}
	if meter != nil {
		return fmt.Sprintf("%d%% context used (%s) — click to open pane", meter.Percent, meter.UsedText)
	}
	return "Open agent pane"
}
