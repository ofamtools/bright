package gittrack

import (
	"context"
	"slices"
	"sync"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

const (
	graphsKept = 12
	graphPause = 300 * time.Millisecond // a rebase moves a branch many times in a second
)

// Graphs keeps the commits of repos in memory. It writes nothing. A page asks Have, which never
// waits; an answer for an agent asks Read, which first looks whether a branch has moved.
type Graphs struct {
	store   *store.Store
	changed func(repoID string)
	ctx     context.Context
	stop    context.CancelFunc

	mu    sync.Mutex
	known map[string]*graphEntry
	unsub func()
}

// NewGraphs makes an empty cache. changed is called from another goroutine when there is something
// new to draw. It can be nil.
func NewGraphs(st *store.Store, changed func(repoID string)) *Graphs {
	ctx, cancel := context.WithCancel(context.Background())
	return &Graphs{store: st, changed: changed, known: map[string]*graphEntry{}, ctx: ctx, stop: cancel}
}

// Watch makes the graphs follow the records of repos and worktrees: the tracker changes one when a
// branch moves. It is for a program that stays. Close ends it.
func (c *Graphs) Watch() {
	unsub := c.store.Subscribe(c.onEvent)
	c.mu.Lock()
	c.unsub = unsub
	c.mu.Unlock()
}

// Close stops all reading.
func (c *Graphs) Close() {
	c.mu.Lock()
	unsub := c.unsub
	c.unsub = nil
	c.mu.Unlock()
	if unsub != nil {
		unsub()
	}
	c.stop()
}

// Have is the newest graph in memory. The first time there is none: it is read in the background,
// and changed is called when it is there. problem says why the last read failed.
func (c *Graphs) Have(repoID string) (graph *domain.CommitGraph, problem error) {
	e, isNew := c.entry(repoID)
	if isNew {
		c.look(repoID, 0)
	}
	return e.answer()
}

// Read is the graph as the repo is now. It waits for git, but reads the commits only when a branch
// or a worktree is not where it was.
func (c *Graphs) Read(ctx context.Context, repoID string) (*domain.CommitGraph, error) {
	e, _ := c.entry(repoID)
	if _, err := e.refresh(ctx, c, repoID); err != nil {
		return nil, err
	}
	graph, _ := e.answer()
	return graph, nil
}

func (c *Graphs) entry(repoID string) (e *graphEntry, isNew bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e = c.known[repoID]; e == nil {
		isNew, e = true, &graphEntry{}
		if len(c.known) >= graphsKept {
			oldest := ""
			for id, o := range c.known {
				if oldest == "" || o.lastUse().Before(c.known[oldest].lastUse()) {
					oldest = id
				}
			}
			delete(c.known, oldest)
		}
		c.known[repoID] = e
	}
	e.touch()
	return e, isNew
}

func (c *Graphs) onEvent(ev domain.Event) {
	repo := ev.Ref.ID
	switch ev.Ref.Kind {
	case "repo":
	case "worktree":
		rec, err := c.store.Get(c.ctx, ev.Ref)
		if err != nil {
			return
		}
		repo = rec.StringProp("repoId")
	default:
		return
	}
	c.look(repo, graphPause)
}

// look reads a repo again in the background, if it is one that somebody asked for.
func (c *Graphs) look(repoID string, after time.Duration) {
	c.mu.Lock()
	e := c.known[repoID]
	c.mu.Unlock()
	if e == nil || c.ctx.Err() != nil || !e.queue(true) {
		return
	}
	go func() {
		select {
		case <-c.ctx.Done():
			return
		case <-time.After(after):
		}
		e.queue(false) // what moves from here on needs another look
		if news, err := e.refresh(c.ctx, c, repoID); (news || err != nil) && c.changed != nil && c.ctx.Err() == nil {
			c.changed(repoID)
		}
	}()
}

// read asks git for the graph of a repo. When the repo is still in the state was, there is none.
func (c *Graphs) read(ctx context.Context, repoID, was string) (graph *domain.CommitGraph, state string, err error) {
	repo, err := c.store.Get(ctx, domain.Ref{Kind: "repo", ID: repoID})
	if err != nil {
		return nil, "", err
	}
	common, err := commonDir(ctx, repo.StringProp("path"))
	if err != nil {
		return nil, "", err
	}
	unsaved, err := c.unsaved(ctx, repoID)
	if err != nil {
		return nil, "", err
	}
	main := repo.StringProp("defaultBranch")
	if state, err = graphState(ctx, common, main, unsaved); err != nil || state == was {
		return nil, state, err
	}
	graph, err = readGraph(ctx, common, main, unsaved)
	return graph, state, err
}

// unsaved are the folders of the repo's worktrees with work that is in no commit, as the tracker
// saw them last.
func (c *Graphs) unsaved(ctx context.Context, repoID string) ([]string, error) {
	trees, err := c.store.List(ctx, domain.Query{Kind: "worktree"})
	if err != nil {
		return nil, err
	}
	var out []string
	for _, wt := range trees {
		if wt.StringProp("repoId") == repoID && wt.BoolProp("dirty") {
			out = append(out, wt.StringProp("path"))
		}
	}
	slices.Sort(out)
	return out, nil
}

// graphEntry is what is known of one repo.
type graphEntry struct {
	reading sync.Mutex // one read at a time

	mu     sync.Mutex
	state  string
	graph  *domain.CommitGraph
	err    error
	used   time.Time
	queued bool // a look is going to happen
}

func (e *graphEntry) answer() (*domain.CommitGraph, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.graph, e.err
}

func (e *graphEntry) touch() {
	e.mu.Lock()
	e.used = time.Now()
	e.mu.Unlock()
}

func (e *graphEntry) lastUse() time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.used
}

// queue sets whether a look is going to happen. It answers whether that is a change.
func (e *graphEntry) queue(on bool) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	was := e.queued
	e.queued = on
	return was != on
}

// refresh reads the repo if something moved. When git fails, the older graph stays for pages.
func (e *graphEntry) refresh(ctx context.Context, from *Graphs, repoID string) (news bool, err error) {
	e.reading.Lock()
	defer e.reading.Unlock()
	e.mu.Lock()
	was := e.state
	e.mu.Unlock()
	graph, state, err := from.read(ctx, repoID, was)
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.err = err; err != nil || graph == nil {
		return false, err
	}
	e.graph, e.state = graph, state
	return true, nil
}
