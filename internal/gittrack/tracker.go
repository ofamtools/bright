package gittrack

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

const (
	burstGap  = 400 * time.Millisecond // at most one run per repo in this time while commands pour in
	settleGap = 50 * time.Millisecond  // a command's own follow-up commands arrive within this time
	slowEvery = 5 * time.Minute        // for changes made outside Mabuchii's panes
	maxQueued = 2000
)

// Tracker keeps the records current while the daemon runs. It hears git commands and record
// changes, groups them by repo, and lets one worker run the Reconciler.
type Tracker struct {
	store  *store.Store
	rec    *Reconciler
	laneOf func(paneID string) string // MABUCHII_LANE_ID the pane was started with
	report func(error)

	mu    sync.Mutex
	inbox []job
	wake  chan struct{}
	stop  context.CancelFunc
	ended chan struct{}
	unsub func()
}

// job is something that happened.
type job struct {
	dir     string // look at this repo
	track   bool   // and start tracking it
	touch   Touch
	pane    string // or: this pane record changed
	lane    string // or: this lane record changed
	refresh bool   // or: look at every known repo
}

// NewTracker returns a tracker for st. laneOf tells which lane a pane was started for.
func NewTracker(st *store.Store, laneOf func(paneID string) string, report func(error)) *Tracker {
	return &Tracker{store: st, rec: NewReconciler(st), laneOf: laneOf, report: report, wake: make(chan struct{}, 1), ended: make(chan struct{})}
}

// Start begins tracking, with a look at every known repo and every open pane.
func (t *Tracker) Start(openPanes []string) {
	ctx, cancel := context.WithCancel(context.Background())
	t.mu.Lock()
	t.stop = cancel
	t.unsub = t.store.Subscribe(t.onEvent)
	t.mu.Unlock()
	t.add(job{refresh: true})
	for _, id := range openPanes {
		t.add(job{pane: id})
	}
	go t.work(ctx)
}

// Stop ends the worker and waits for it, so the store can be closed after.
func (t *Tracker) Stop() {
	t.mu.Lock()
	stop, unsub := t.stop, t.unsub
	t.stop, t.unsub = nil, nil
	t.mu.Unlock()
	if stop == nil {
		return
	}
	unsub()
	stop()
	<-t.ended
}

// Command takes a finished git command.
func (t *Tracker) Command(c Command) {
	if c.changesRecords() {
		t.add(job{dir: c.Dir, track: c.startsTracking(), touch: c.touch()})
	}
}

func (t *Tracker) onEvent(ev domain.Event) {
	if store.IsAutomatic(ev) {
		return
	}
	switch ev.Ref.Kind {
	case "pane":
		t.add(job{pane: ev.Ref.ID})
	case "lane":
		t.add(job{lane: ev.Ref.ID})
	case "worktree", "repo":
		// The user changed a value, or another part of Mabuchii recorded a worktree.
		if rec, err := t.store.Get(context.Background(), ev.Ref); err == nil {
			t.add(job{dir: rec.StringProp("path")})
		}
	case "setting":
		if ev.Ref.ID == store.GitTrackSetting || ev.Ref.ID == store.GitIgnoreSetting {
			t.add(job{refresh: true})
		}
	}
}

func (t *Tracker) add(j job) {
	t.mu.Lock()
	if len(t.inbox) < maxQueued && !slices.ContainsFunc(t.inbox, func(o job) bool {
		return o.dir == "" && j.dir == "" && o.pane == j.pane && o.lane == j.lane && o.refresh == j.refresh
	}) {
		t.inbox = append(t.inbox, j)
	}
	t.mu.Unlock()
	select {
	case t.wake <- struct{}{}:
	default:
	}
}

func (t *Tracker) take() []job {
	t.mu.Lock()
	defer t.mu.Unlock()
	jobs := t.inbox
	t.inbox = nil
	return jobs
}

// worker is the state of the one goroutine that runs the Reconciler.
type worker struct {
	store   *store.Store
	rec     *Reconciler
	laneOf  func(paneID string) string
	report  func(error)
	waiting map[string]*visit    // by the repo's shared .git folder
	lastRun map[string]time.Time // when each repo was last looked at
	common  map[string]string    // folder to shared .git folder
	seen    map[string]paneState
	prints  map[string]string // state of each repo at its last run, for the slow timer
}

// visit is a look at one repo that is due.
type visit struct {
	req Request
	due time.Time
}

type paneState struct{ cwd, task, lane string }

func (t *Tracker) work(ctx context.Context) {
	defer close(t.ended)
	w := &worker{store: t.store, rec: t.rec, laneOf: t.laneOf, report: t.report, waiting: map[string]*visit{}, lastRun: map[string]time.Time{}, common: map[string]string{}, seen: map[string]paneState{}, prints: map[string]string{}}
	slow := time.NewTicker(slowEvery)
	defer slow.Stop()
	for ctx.Err() == nil {
		due := time.NewTimer(w.untilDue())
		select {
		case <-ctx.Done():
		case <-t.wake:
			for _, j := range t.take() {
				w.absorb(ctx, j)
			}
		case <-slow.C:
			w.checkKnown(ctx, false)
		case <-due.C:
			w.runDue(ctx)
		}
		due.Stop()
	}
}

func (w *worker) untilDue() time.Duration {
	next := time.Hour
	for _, v := range w.waiting {
		next = min(next, max(0, time.Until(v.due)))
	}
	return next
}

func (w *worker) absorb(ctx context.Context, j job) {
	switch {
	case j.refresh:
		w.checkKnown(ctx, true)
	case j.lane != "":
		if err := w.rec.LaneChanged(ctx, j.lane); err != nil && !errors.Is(err, store.ErrNotFound) {
			w.fail(ctx, err)
		}
	case j.pane != "":
		w.paneChanged(ctx, j.pane)
	case j.dir != "":
		w.schedule(ctx, Request{Dir: j.dir, Track: j.track, Touches: touches(j.touch)})
	}
}

func touches(t Touch) []Touch {
	if t.Pane == "" {
		return nil
	}
	return []Touch{t}
}

// paneChanged looks at a pane's folder when the pane is new, or has another task or lane.
func (w *worker) paneChanged(ctx context.Context, id string) {
	pane, err := w.store.Get(ctx, domain.Ref{Kind: "pane", ID: id})
	if err != nil {
		delete(w.seen, id)
		return
	}
	if pane.StringProp("runStatus") == "exited" || pane.BoolProp("archived") {
		delete(w.seen, id)
		return
	}
	now := paneState{cwd: pane.StringProp("cwd"), task: pane.StringProp("taskId"), lane: pane.StringProp("laneId")}
	if now.cwd == "" || w.seen[id] == now {
		return
	}
	w.seen[id] = now
	w.schedule(ctx, Request{Dir: domain.ResolveCwd(now.cwd), Track: true, Touches: []Touch{{Pane: id, Lane: w.laneOf(id), Dir: domain.ResolveCwd(now.cwd)}}})
}

// schedule adds a request to its repo's next run.
func (w *worker) schedule(ctx context.Context, req Request) {
	common, ok := w.common[req.Dir]
	if !ok {
		pol := readPolicy(ctx, w.store)
		if !pol.tracks() {
			return
		}
		var err error
		if common, err = commonDir(ctx, req.Dir); err != nil {
			return // not in a repo, or the folder is gone
		}
		if len(w.common) > 5000 {
			clear(w.common)
		}
		w.common[req.Dir] = common
	}
	v := w.waiting[common]
	if v == nil {
		due := time.Now().Add(settleGap)
		if next := w.lastRun[common].Add(burstGap); next.After(due) {
			due = next
		}
		v = &visit{req: Request{Dir: common}, due: due}
		w.waiting[common] = v
	}
	v.req.Track = v.req.Track || req.Track
	for _, touch := range req.Touches {
		if len(v.req.Touches) < maxQueued && !slices.ContainsFunc(v.req.Touches, touch.same) {
			v.req.Touches = append(v.req.Touches, touch)
		}
	}
}

func (t Touch) same(o Touch) bool {
	return t.Pane == o.Pane && t.Task == o.Task && t.Lane == o.Lane && t.Run == o.Run && t.Dir == o.Dir && t.Made == o.Made && slices.Equal(t.Adds, o.Adds)
}

func (w *worker) runDue(ctx context.Context) {
	for common, v := range w.waiting {
		if time.Now().Before(v.due) {
			continue
		}
		delete(w.waiting, common)
		synced, err := w.rec.Sync(ctx, v.req)
		w.lastRun[common] = time.Now()
		if err != nil {
			w.fail(ctx, err)
			continue
		}
		before := w.prints[common]
		w.prints[common], _ = fingerprint(ctx, common)
		if before != "" && w.prints[common] != before {
			if err := w.rec.branchesMoved(ctx, synced.Repo.Ref()); err != nil {
				w.fail(ctx, err)
			}
		}
	}
}

func (w *worker) fail(ctx context.Context, err error) {
	if ctx.Err() == nil && !errors.Is(err, ErrUntracked) && !errors.Is(err, errNotRepo) && w.report != nil {
		w.report(err)
	}
}

// checkKnown looks at every tracked repo. Unless all is set it skips those without an open pane
// where no worktree or branch moved, which takes a few short git reads, but not those whose main
// folder could not be moved on.
func (w *worker) checkKnown(ctx context.Context, all bool) {
	if !readPolicy(ctx, w.store).tracks() {
		return
	}
	repos, err := w.store.List(ctx, domain.Query{Kind: "repo"})
	if err != nil {
		w.fail(ctx, err)
		return
	}
	busy := map[string]bool{}
	for _, pane := range w.seen {
		busy[w.common[domain.ResolveCwd(pane.cwd)]] = true
	}
	// Files that are in the way can go without a branch moving.
	stuck := map[string]bool{}
	if trees, err := w.store.List(ctx, domain.Query{Kind: "worktree", Filters: map[string]string{"mainCheckout": "true"}}); err == nil {
		for _, wt := range trees {
			if wt.StringProp("status") != "removed" && wt.StringProp("notMovedOn") != "" {
				stuck[wt.StringProp("repoId")] = true
			}
		}
	}
	clear(w.common) // folders can have become other repos
	for _, repo := range repos {
		path := repo.StringProp("path")
		if path == "" || missing(path) {
			continue // for example a disk that is not mounted: leave its records alone
		}
		common, err := commonDir(ctx, path)
		if err != nil {
			continue
		}
		if !all && !busy[common] && !stuck[repo.ID] {
			if print, err := fingerprint(ctx, common); err != nil || print == w.prints[common] {
				continue
			}
		}
		w.schedule(ctx, Request{Dir: path})
	}
}

// fingerprint is the state of a repo's worktrees and branches, as one string.
func fingerprint(ctx context.Context, common string) (string, error) {
	g := newGitDir(common)
	list, err := g.run(ctx, "worktree", "list", "--porcelain")
	if err != nil {
		return "", err
	}
	heads, err := g.run(ctx, "for-each-ref", "--format=%(objectname) %(refname)", "refs/heads", "refs/remotes/origin")
	return shortHash(list + "\n" + heads), err
}
