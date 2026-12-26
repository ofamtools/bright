package gittrack

import (
	"context"
	"slices"
	"sync"
	"time"

	"bright/internal/domain"
	"bright/internal/store"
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

	mu    sync.Mutex // guards all below, and what is in the entries
	known map[string]*graphEntry
	unsub func()
	reads int
}

// graphEntry is what is known of one repo.
type graphEntry struct {
	reading sync.Mutex // one read at a time
	state   string
	graph   *domain.CommitGraph
	err     error
	used    time.Time
	queued  bool // a look is going to happen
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
	c.mu.Lock()
	defer c.mu.Unlock()
	return e.graph, e.err
}

// Read is the graph as the repo is now. It waits for git, but reads the commits only when a branch
// or a worktree is not where it was.
func (c *Graphs) Read(ctx context.Context, repoID string) (*domain.CommitGraph, error) {
	e, _ := c.entry(repoID)
	if _, err := c.refresh(ctx, repoID, e); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return e.graph, nil
}

// Reads is how many times commits were read from git.
func (c *Graphs) Reads() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reads
}

func (c *Graphs) entry(repoID string) (e *graphEntry, isNew bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e = c.known[repoID]; e == nil {
		isNew, e = true, &graphEntry{}
		if len(c.known) >= graphsKept {
			oldest := ""
			for id, o := range c.known {
				if oldest == "" || o.used.Before(c.known[oldest].used) {
					oldest = id
				}
			}
			delete(c.known, oldest)
		}
		c.known[repoID] = e
	}
	e.used = time.Now()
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
	if e == nil || e.queued || c.ctx.Err() != nil {
		c.mu.Unlock()
		return
	}
	e.queued = true
	c.mu.Unlock()
	go func() {
		select {
		case <-c.ctx.Done():
			return
		case <-time.After(after):
		}
		c.mu.Lock()
		e.queued = false // what moves from here on needs another look
		c.mu.Unlock()
		if news, err := c.refresh(c.ctx, repoID, e); (news || err != nil) && c.changed != nil && c.ctx.Err() == nil {
			c.changed(repoID)
		}
	}()
}

// refresh reads the repo if something moved. When git fails, the older graph stays for pages.
func (c *Graphs) refresh(ctx context.Context, repoID string, e *graphEntry) (news bool, err error) {
	e.reading.Lock()
	defer e.reading.Unlock()
	graph, state, err := c.readIfMoved(ctx, repoID, e)
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if e.err = err; err != nil || graph == nil {
		return false, err
	}
	e.graph, e.state = graph, state
	c.reads++
	return true, nil
}

// readIfMoved answers without a graph when nothing moved.
func (c *Graphs) readIfMoved(ctx context.Context, repoID string, e *graphEntry) (*domain.CommitGraph, string, error) {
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
	state, err := graphState(ctx, common, main, unsaved)
	if err != nil {
		return nil, "", err
	}
	c.mu.Lock()
	same := e.graph != nil && e.state == state
	c.mu.Unlock()
	if same {
		return nil, state, nil
	}
	graph, err := readGraph(ctx, common, main, unsaved)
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
