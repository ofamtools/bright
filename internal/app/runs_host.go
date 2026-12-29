package app

import (
	"encoding/binary"
	"hash/fnv"
	"slices"
	"sync"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/runs"
	"ofam.dev/mabuchii/internal/pipeline"
)

const followedEvery = 5 * time.Second

// runsHost knows which runs the engine is busy with, and how many runs need the owner. The
// engine is in the daemon, so it is asked in the background and no frame waits for it.
type runsHost struct {
	mu    sync.Mutex
	asked bool // there was an answer, or an error
	busy  bool
	next  time.Time
	ids   []string
	known bool

	print uint64 // of the runs that count is for
	count int

	read map[string]readRun
}

// readRun is what the steps of a run gave, as it was at that time.
type readRun struct {
	at   time.Time
	logs []pipeline.StepResult
}

func (r readRun) of(run domain.Record) ([]pipeline.StepResult, bool) {
	return r.logs, r.logs != nil && r.at.Equal(run.UpdatedAt)
}

// steps are what the steps of a run gave. A list has thousands of runs and few that changed, so each
// is read only once.
func (h *runsHost) steps(run domain.Record) []pipeline.StepResult {
	h.mu.Lock()
	defer h.mu.Unlock()
	if logs, ok := h.read[run.ID].of(run); ok {
		return logs
	}
	logs := pipeline.ParseStepLogs(run)
	if h.read == nil {
		h.read = map[string]readRun{}
	}
	h.read[run.ID] = readRun{at: run.UpdatedAt, logs: logs}
	return logs
}

// forget drops the runs that are no longer there.
func (h *runsHost) forget(there map[string]bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for id := range h.read {
		if !there[id] {
			delete(h.read, id)
		}
	}
}

// start reports whether to ask now. The first time somebody waits for the answer.
func (h *runsHost) start(now time.Time, first bool) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.busy || first == h.asked || !first && now.Before(h.next) {
		return false
	}
	h.busy, h.next = true, now.Add(followedEvery)
	return true
}

// finish keeps the answer, and reports whether it is another one.
func (h *runsHost) finish(ids []string, known bool) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	changed := h.known != known || !slices.Equal(h.ids, ids)
	h.asked, h.busy, h.ids, h.known = true, false, ids, known
	return changed
}

func (h *runsHost) followed() ([]string, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.ids, h.known
}

func (h *runsHost) counted(print uint64) (int, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.count, h.print == print
}

func (h *runsHost) keep(print uint64, count int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.print, h.count = print, count
}

// FollowedRuns is the page.RunFollower capability.
func (d pageSnapshot) FollowedRuns() ([]string, bool) { return d.app.followedRuns() }

func (a *App) followedRuns() ([]string, bool) {
	if a.runs.start(time.Now(), true) {
		a.runs.finish(a.askFollowed())
	}
	return a.runs.followed()
}

func (a *App) askFollowed() ([]string, bool) {
	follower, ok := a.pipeline.(pipeline.Follower)
	if !ok {
		return nil, false
	}
	ids, err := follower.Active()
	return ids, err == nil
}

// readFollowed asks again now and then, and wants a new frame only for another answer.
func (a *App) readFollowed(now time.Time) {
	if !a.runs.start(now, false) {
		return
	}
	go func() {
		if a.runs.finish(a.askFollowed()) {
			a.markDirty()
		}
	}()
}

// runsThatNeedYou is the number beside Pipelines in the list of pages. The runs are read again
// only when one of them changed, or when time may have made one silent.
func (a *App) runsThatNeedYou() int {
	if !a.ui.pipelinesPageOn() {
		return 0
	}
	sum := fnv.New64a()
	add := func(text string, n int64) {
		_, _ = sum.Write(binary.LittleEndian.AppendUint64([]byte(text), uint64(n)))
	}
	there := map[string]bool{}
	for rec := range a.lib.cachedRecords("run") {
		there[rec.ID] = true
		add(rec.ID, rec.UpdatedAt.UnixNano())
	}
	grouped := a.ui.settingBool(domain.PipelinesGroupSetting, true)
	if len(there) == 0 {
		a.runs.forget(there)
		if !grouped { // else a branch can need you before anything ran
			return 0
		}
	} else {
		ids, known := a.followedRuns()
		for _, id := range ids {
			add(id, 0)
		}
		if known {
			add("known", 0)
		}
	}
	add("", time.Now().Unix()/int64(followedEvery/time.Second))
	add("releases", a.ui.releasesChanged())
	if grouped {
		add("grouped", 0)
	}
	print := sum.Sum64()
	if n, ok := a.runs.counted(print); ok {
		return n
	}
	a.runs.forget(there)
	n := runs.NeedYou(newPageSnapshot(a))
	a.runs.keep(print, n)
	return n
}
