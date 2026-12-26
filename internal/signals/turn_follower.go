package signals

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"bright/internal/domain"
	"bright/internal/transcript"
)

var (
	// afterHook lets the tool finish writing its file after it told us of an answer.
	afterHook = 700 * time.Millisecond
	// lookEvery is the least time between two looks for a pane that only fell silent.
	lookEvery = 5 * time.Second
	// lookAgain are the waits before the next look when no conversation has a turn.
	lookAgain = []time.Duration{2 * time.Second, 8 * time.Second, 20 * time.Second}
	// runningEvery is how often the turn of a running pane is looked at.
	runningEvery = 3 * time.Second
)

// maxCandidates bounds how many conversations are searched for the prompt of a turn.
const maxCandidates = 12

// followJob is a look at the conversation of one pane.
type followJob struct {
	pane, tool, path string
	at               time.Time
	try              int
}

// paneSight is when the turn of a pane was last looked at, and how the pane was.
type paneSight struct {
	status string
	at     time.Time
}

// Follower brings the turns of panes up to date with the conversations that agent tools
// save. It works in one goroutine of its own, so no pane and no screen waits for a file.
type Follower struct {
	mu      sync.Mutex
	ex      *Extractor
	home    string
	jobs    map[string]followJob
	talks   map[string]*transcript.Reader // only the goroutine reads them
	looked  map[string]time.Time
	sights  map[string]paneSight
	wake    chan struct{}
	quit    chan struct{}
	done    chan struct{}
	started sync.Once
	stopped sync.Once
}

// NewFollower reads the conversations below a home directory.
func NewFollower(ex *Extractor, home string) *Follower {
	return &Follower{
		ex: ex, home: home,
		jobs: map[string]followJob{}, talks: map[string]*transcript.Reader{},
		looked: map[string]time.Time{}, sights: map[string]paneSight{},
		wake: make(chan struct{}, 1), quit: make(chan struct{}), done: make(chan struct{}),
	}
}

// Start begins the work.
func (f *Follower) Start() {
	f.started.Do(func() { go f.run() })
}

// Stop ends the work and waits for a write that is under way.
func (f *Follower) Stop() {
	f.started.Do(func() { close(f.done) }) // it never began
	f.stopped.Do(func() { close(f.quit) })
	<-f.done
}

// Follow reads what is new in the file that a hook named.
func (f *Follower) Follow(paneID, tool, path string) {
	if paneID != "" && path != "" && transcript.Saves(tool) {
		f.plan(followJob{pane: paneID, tool: tool, path: path, at: time.Now().Add(afterHook)})
	}
}

// Look checks a pane that fell silent, for a tool whose hooks did not say why.
func (f *Follower) Look(paneID, tool string) {
	f.mu.Lock()
	at := f.looked[paneID].Add(lookEvery)
	f.mu.Unlock()
	if soon := time.Now().Add(afterHook); at.Before(soon) {
		at = soon
	}
	f.plan(followJob{pane: paneID, tool: tool, at: at})
}

// DueTurn reports whether the turn of a pane needs a look: always when the pane changed how
// it is, and now and then while it runs. It keeps a busy screen from costing much.
func (f *Follower) DueTurn(paneID, status string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	last, now := f.sights[paneID], time.Now()
	if status == "running" && last.status == status && now.Sub(last.at) < runningEvery {
		return false
	}
	f.sights[paneID] = paneSight{status: status, at: now}
	return true
}

// plan keeps one job for each pane: the earliest time, and the file if one is known.
func (f *Follower) plan(job followJob) {
	f.mu.Lock()
	if old, ok := f.jobs[job.pane]; ok {
		if old.at.Before(job.at) {
			job.at = old.at
		}
		if job.path == "" { // a screen that keeps changing does not start the search anew
			job.path, job.tool, job.try = old.path, old.tool, max(job.try, old.try)
		}
	}
	f.jobs[job.pane] = job
	f.mu.Unlock()
	select {
	case f.wake <- struct{}{}:
	default:
	}
}

// next takes the job that is due, or says how long to wait for one.
func (f *Follower) next() (job followJob, wait time.Duration, ok bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	wait = time.Hour
	for _, j := range f.jobs {
		if left := time.Until(j.at); left < wait {
			job, wait = j, left
		}
	}
	if wait > 0 {
		return followJob{}, wait, false
	}
	delete(f.jobs, job.pane)
	f.looked[job.pane] = time.Now()
	return job, 0, true
}

func (f *Follower) run() {
	defer close(f.done)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for {
		job, wait, ok := f.next()
		if ok {
			select {
			case <-f.quit:
				return
			default:
				f.do(ctx, job)
			}
			continue
		}
		timer := time.NewTimer(wait)
		select {
		case <-f.quit:
			timer.Stop()
			return
		case <-f.wake:
		case <-timer.C:
		}
		timer.Stop()
	}
}

// do brings the turns of one pane up to date.
func (f *Follower) do(ctx context.Context, job followJob) {
	pane, err := f.ex.paneRecord(ctx, job.pane)
	if err != nil {
		return
	}
	open, since := f.ex.openTurns(ctx, pane.ID)
	if since.IsZero() || f.ex.screenOnly(ctx) {
		return
	}
	known := map[string]bool{}
	if talk := f.talkOf(ctx, job, open); talk != nil && talk.Read(transcript.Tail) == nil {
		known = f.ex.catchUp(ctx, pane, talk, since)
	}
	if lost := without(open, known); len(lost) > 0 {
		if talk := f.search(ctx, pane, job.tool, lost[len(lost)-1]); talk != nil {
			f.talks[pane.ID] = talk
			for id := range f.ex.catchUp(ctx, pane, talk, since) {
				known[id] = true
			}
		}
	}
	open, _ = f.ex.openTurns(ctx, pane.ID)
	over := pane.StringProp("runStatus") == "exited"
	switch lost := without(open, known); {
	case len(lost) == 0:
		if over {
			f.ex.giveUp(ctx, open, true) // the agent went away in the middle of its answer
			delete(f.talks, pane.ID)
		}
	case job.try < len(lookAgain):
		job.at = time.Now().Add(lookAgain[job.try])
		job.try++
		f.plan(job)
	default:
		f.ex.giveUp(ctx, lost, over)
	}
}

func without(turns []domain.Record, known map[string]bool) []domain.Record {
	return slices.DeleteFunc(slices.Clone(turns), func(tr domain.Record) bool { return known[tr.ID] })
}

// talkOf is the conversation of a pane: the one a hook named, the one it had, or the one
// that a turn from before a restart of the daemon names.
func (f *Follower) talkOf(ctx context.Context, job followJob, open []domain.Record) *transcript.Reader {
	path := job.path
	if path == "" && f.talks[job.pane] == nil {
		for _, tr := range slices.Backward(f.ex.paneTurns(ctx, job.pane)) {
			if path = tr.StringProp("transcriptPath"); path != "" {
				break
			}
		}
	}
	if path != "" {
		talk, err := transcript.Open(job.tool, path)
		if err != nil {
			return nil
		}
		if had := f.talks[job.pane]; had == nil || had.Path() != talk.Path() {
			f.talks[job.pane] = talk
		}
	}
	return f.talks[job.pane]
}

// search finds the conversation that took in the prompt of a turn at that time. Two that
// fit equally well are no answer: a text in the wrong turn is worse than none.
func (f *Follower) search(ctx context.Context, pane domain.Record, tool string, tr domain.Record) *transcript.Reader {
	paths := transcript.Find(f.home, tool, tr.CreatedAt.Add(-time.Minute))
	owners := f.ex.sessionOwners(ctx)
	var best *transcript.Reader
	bestApart, tie := sameTextBefore, false
	for _, path := range paths[:min(len(paths), maxCandidates)] {
		if owner := owners[transcript.SessionOf(tool, path)]; owner != "" && owner != pane.ID {
			continue
		}
		talk, err := transcript.Open(tool, path)
		if err != nil || talk.Read(transcript.Tail) != nil {
			continue
		}
		for _, x := range talk.Exchanges() {
			apart := x.At().Sub(tr.CreatedAt).Abs()
			if apart >= sameTextBefore || !sameWords(tr.StringProp("prompt"), x.Prompt()) {
				continue
			}
			switch {
			case best != nil && best != talk && (apart-bestApart).Abs() < 1500*time.Millisecond:
				tie = true
			case apart < bestApart:
				best, bestApart, tie = talk, apart, false
			}
		}
	}
	if tie {
		return nil
	}
	return best
}

// sameWords is strict with short prompts: "yes" is said in many places.
func sameWords(seen, asked string) bool {
	score := alike(seen, asked)
	return score == 1 || (score > 0.6 && len(strings.TrimSpace(asked)) >= 12)
}

// sessionOwners is the pane of each conversation that has turns.
func (e *Extractor) sessionOwners(ctx context.Context) map[string]string {
	turns, _ := e.store.List(ctx, domain.Query{Kind: "turn", IncludeArchived: true})
	slices.SortStableFunc(turns, func(a, b domain.Record) int { return a.CreatedAt.Compare(b.CreatedAt) })
	owners := map[string]string{}
	for _, tr := range turns {
		if session := tr.StringProp("sessionId"); session != "" {
			owners[session] = tr.StringProp("paneId")
		}
	}
	return owners
}

// HomeOf is the home directory whose conversations belong to a database: the one the
// database lies in, so that a trial with a database elsewhere reads nobody's work.
func HomeOf(dbPath, home string) string {
	if rel, err := filepath.Rel(home, dbPath); home != "" && err == nil && filepath.IsLocal(rel) {
		return home
	}
	return ""
}
