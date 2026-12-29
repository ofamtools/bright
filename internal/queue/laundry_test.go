package queue

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
)

// laundry is a queue with a clock of its own and an engine that only writes its runs down.
type laundry struct {
	t    *testing.T
	st   *store.Store
	k    *Keeper
	now  time.Time
	eng  *engine
	head map[string]string // the commit that a branch has
	main string            // the commit of the main branch
	told []string

	gitSays error // instead of a commit
	deaf    error // whoever is told something
}

type engine struct {
	mu      sync.Mutex
	l       *laundry
	began   chan domain.Record
	open    map[string]chan struct{}
	all     *[]string // what was started, also by the engines before this one
	paused  map[string]bool
	refuses error

	cutAfterPause, busy bool
}

func (e *engine) Start(ctx context.Context, req pipeline.RunRequest) (domain.Record, error) {
	e.mu.Lock()
	if e.refuses != nil {
		defer e.mu.Unlock()
		return domain.Record{}, e.refuses
	}
	if req.RunID != "" { // the tests ask for none that goes on
		defer e.mu.Unlock()
		return domain.Record{ID: req.RunID, Kind: "run"}, fmt.Errorf("%s: %w", req.RunID, pipeline.ErrLeftBehind)
	}
	id, at := fmt.Sprintf("run-%d", len(*e.all)+1), stamp(e.l.now)
	*e.all = append(*e.all, req.PipelineID)
	end := make(chan struct{})
	e.open[id] = end
	e.mu.Unlock()
	rec, err := e.l.st.Create(ctx, "run", id, map[string]any{"title": req.PipelineID, "pipelineId": req.PipelineID, "status": "running", "values": req.Values})
	if err == nil {
		rec, err = e.l.st.Patch(ctx, rec.Ref(), map[string]any{"createdAt": at, "updatedAt": at})
	}
	if err != nil {
		return rec, err
	}
	e.began <- rec
	<-end
	return rec, nil
}

func (e *engine) Active() ([]string, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	var ids []string
	for id := range e.open {
		ids = append(ids, id)
	}
	return ids, nil
}

// Pause can be the last thing that this daemon does.
func (e *engine) Pause(id string) bool {
	e.paused[id] = true
	if e.cutAfterPause {
		panic("the daemon is gone")
	}
	return true
}

func (e *engine) Resume(id string) bool {
	if !e.busy {
		delete(e.paused, id)
	}
	return !e.busy
}
func (e *engine) Cancel(id string) bool { e.l.end(id, "cancelled", ""); return true }

func newLaundry(t *testing.T, queue map[string]any) *laundry {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	l := &laundry{t: t, st: st, now: time.Now().UTC(), head: map[string]string{}}
	props := map[string]any{"title": "Basket", "starts": domain.QueueAfterPause, "readyPipelineId": "Wash", "runPipelineId": "Dry"}
	for k, v := range queue {
		props[k] = v
	}
	if _, err := st.Create(context.Background(), "queue", "basket", props); err != nil {
		t.Fatal(err)
	}
	l.restart()
	return l
}

// restart is a daemon that stops at once, and the next one, which goes on with these runs.
func (l *laundry) restart(goesOn ...string) {
	all := new([]string)
	if l.eng != nil {
		all = l.eng.all
		l.k.Stop(0)
	}
	l.eng = &engine{l: l, began: make(chan domain.Record, 9), open: map[string]chan struct{}{}, all: all, paused: map[string]bool{}}
	for _, id := range goesOn {
		l.eng.open[id] = nil
	}
	l.k = NewKeeper(l.st, l.eng)
	l.k.Use(func(_ context.Context, pane, text string) (string, error) {
		if l.deaf != nil {
			return "", l.deaf
		}
		l.told = append(l.told, pane+": "+text)
		return "", nil
	}, l.headOf, func(context.Context, domain.Record, string) (string, error) { return l.main, nil })
}

func (l *laundry) headOf(_ context.Context, e domain.Record) (string, error) {
	if l.gitSays != nil {
		return "", l.gitSays
	}
	if c := l.head[e.StringProp("branch")]; c != "" {
		return c, nil
	}
	return "", fmt.Errorf("no such branch: %w", ErrNoBranch)
}

// look is a look after some time.
func (l *laundry) look(later time.Duration) time.Time {
	l.t.Helper()
	l.now = l.now.Add(later)
	next, err := l.k.look(context.Background(), l.now)
	l.ok(err)
	return next
}

// began is the run that was just started. It fails when none was.
func (l *laundry) began(pipe string) string {
	l.t.Helper()
	select {
	case r := <-l.eng.began:
		if r.StringProp("pipelineId") != pipe {
			l.t.Fatalf("started %s, want %s", r.StringProp("pipelineId"), pipe)
		}
		return r.ID
	case <-time.After(5 * time.Second):
		l.t.Fatalf("%s did not start", pipe)
	}
	return ""
}

// starts are all that ever began. Nothing else may be on its way.
func (l *laundry) starts(want ...string) {
	l.t.Helper()
	if l.startsOnTheWay() {
		l.t.Fatal("a start is on its way")
	}
	l.eng.mu.Lock()
	defer l.eng.mu.Unlock()
	if got := *l.eng.all; !slices.Equal(got, want) {
		l.t.Fatalf("started %v, want %v", got, want)
	}
}

// settled returns when the keeper knows what became of all that it asked the engine for.
func (l *laundry) settled() {
	for l.startsOnTheWay() {
		<-l.k.wake
	}
}

// startsOnTheWay is true while the keeper waits for a run that is not there.
func (l *laundry) startsOnTheWay() bool {
	l.k.mu.Lock()
	defer l.k.mu.Unlock()
	l.eng.mu.Lock()
	defer l.eng.mu.Unlock()
	there := 0
	for _, end := range l.eng.open {
		if end != nil { // one that this keeper started
			there++
		}
	}
	return len(l.k.starting) > there
}

func (l *laundry) end(run, status, summary string) {
	l.t.Helper()
	l.patch("run", run, map[string]any{"status": status, "summary": summary})
	l.eng.mu.Lock()
	end := l.eng.open[run]
	delete(l.eng.open, run)
	l.eng.mu.Unlock()
	if end != nil {
		close(end)
		l.settled()
	}
}

func (l *laundry) patch(kind, id string, props map[string]any) {
	l.t.Helper()
	_, err := l.st.Patch(context.Background(), domain.Ref{Kind: kind, ID: id}, props)
	l.ok(err)
}

func (l *laundry) add(branch, commit string) string {
	l.t.Helper()
	l.head[branch] = commit
	rec, err := Add(context.Background(), l.st, Entry{QueueID: "basket", Branch: branch, Commit: commit, PaneID: "pane-" + branch, At: l.now})
	l.ok(err)
	return rec.ID
}

// ready hands in a branch and has it made ready.
func (l *laundry) ready(branch, commit string) string {
	l.t.Helper()
	id := l.add(branch, commit)
	l.look(time.Second)
	l.end(l.began("Wash"), "passed", "")
	l.look(time.Second)
	l.is(id, domain.EntryReady, "")
	return id
}

func (l *laundry) take(run string, want ...string) {
	l.t.Helper()
	got, err := Take(context.Background(), l.st, "basket", run, l.headOf)
	l.ok(err)
	if !slices.Equal(got.EntryIDs, want) {
		l.t.Fatalf("%s took %v, want %v", run, got.EntryIDs, want)
	}
}

func (l *laundry) is(id, state, reason string) domain.Record {
	l.t.Helper()
	e, err := l.st.Get(context.Background(), domain.Ref{Kind: kind, ID: id})
	l.ok(err)
	if e.StringProp("state") != state || !strings.Contains(e.StringProp("reason"), reason) {
		l.t.Fatalf("%s is %s (%s), want %s (%s)", id, e.StringProp("state"), e.StringProp("reason"), state, reason)
	}
	return e
}

func (l *laundry) ok(err error) {
	l.t.Helper()
	if err != nil {
		l.t.Fatal(err)
	}
}
