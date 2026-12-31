package app

import (
	"slices"
	"sync"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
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

	revision int64 // changes when the engine reports a different set of runs

	// Only the window thread consumes answers and starts the next count.
	requested runCountKey
	pending   <-chan int
	counted   bool
	count     int

	read   sync.Map // run ID to readRun
	shared func(domain.Record) []pipeline.StepResult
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
	if h.shared != nil {
		return h.shared(run)
	}
	if cached, ok := h.read.Load(run.ID); ok {
		if logs, ok := cached.(readRun).of(run); ok {
			return logs
		}
	}
	logs := pipeline.ParseStepLogs(run)
	h.read.Store(run.ID, readRun{at: run.UpdatedAt, logs: logs})
	return logs
}

// forget can walk the memo on the worker without locking the window out.
func (h *runsHost) forget(there map[string]bool) {
	h.read.Range(func(id, _ any) bool {
		if !there[id.(string)] {
			h.read.Delete(id)
		}
		return true
	})
}

// start reports whether to ask now. A projection already has its answer.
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
	if changed {
		h.revision++
	}
	h.asked, h.busy, h.ids, h.known = true, false, ids, known
	return changed
}

func (h *runsHost) followed() ([]string, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.ids, h.known
}

// forProjection freezes the follower answer without starting daemon reads.
func (h *runsHost) forProjection() *runsHost {
	if h == nil {
		return &runsHost{asked: true}
	}
	ids, known := h.followed()
	return &runsHost{asked: true, ids: ids, known: known, shared: h.steps}
}

func (h *runsHost) followerRevision() int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.revision
}

// FollowedRuns is the page.RunFollower capability.
func (d pageSnapshot) FollowedRuns() ([]string, bool) { return d.app.followedRuns() }

func (a *App) followedRuns() ([]string, bool) {
	if a.runs.start(time.Now(), true) {
		if a.projecting {
			go a.updateFollowed()
		} else {
			a.runs.finish(a.askFollowed())
		}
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
	go a.updateFollowed()
}

func (a *App) updateFollowed() {
	if a.runs.finish(a.askFollowed()) {
		a.markDirty()
	}
}

type runCountKey struct {
	records, followed, tick int64
	overlay                 string
}

var runCountNouns = append([]string{"run", "pipeline", "release", "release_part", "queue", "queue_entry", "check_in", "decision", "setting", "lane"}, page.ProjectNouns...)

// runsThatNeedYou is the badge beside Pipelines. Time alone can make a
// run silent, and a queue entry can need attention even before the first run.
func (a *App) runsThatNeedYou() int {
	if !a.ui.pipelinesPageOn() {
		return 0
	}
	s := newPageSnapshot(a)
	a.followedRuns()
	key := runCountKey{
		records:  page.Version(s, runCountNouns...),
		followed: a.runs.followerRevision(),
		tick:     s.Now().UnixNano() / int64(followedEvery),
		overlay:  s.ProjectionRevision(),
	}
	return a.runs.badge(key, s, s.BackgroundProjection)
}

// Keep one reading in flight. During a burst of writes, show the completed
// count while scheduling the latest snapshot. Never queue intervening frames.
func (h *runsHost) badge(key runCountKey, s page.Snapshot, start func(func(page.Snapshot)) bool) int {
	if h.pending != nil {
		select {
		case h.count = <-h.pending:
			h.pending, h.counted = nil, true
		default:
			return h.count
		}
	}
	if h.counted && key == h.requested {
		return h.count
	}
	h.requested = key
	done := make(chan int, 1)
	read := func(s page.Snapshot) {
		there := map[string]bool{}
		for rec := range s.Records("run") {
			there[rec.ID] = true
		}
		h.forget(there)
		done <- runs.NeedYou(s)
	}
	if start(read) {
		h.pending = done
	} else {
		read(s)
		h.count, h.counted = <-done, true
	}
	return h.count
}
