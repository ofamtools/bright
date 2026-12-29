package pipeline

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
)

// crew is a place for agents that go only when the test says so.
type crew struct {
	mux.Backend
	*testing.T
	st   *store.Store
	came chan mux.SpawnOptions

	mu      sync.Mutex
	alive   map[string]bool
	busy    bool // those that a person has open
	stopped int
	fails   error
}

func newCrew(t *testing.T, step map[string]any) *crew {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(t.Context(), st); err != nil {
		t.Fatal(err)
	}
	all := map[string]any{"id": "wash", "name": "Wash", "kind": "agent", "harness": "claude", "prompt": "Wash it"}
	for k, v := range step {
		all[k] = v
	}
	if _, err := st.Create(t.Context(), "pipeline", "laundry", map[string]any{"title": "Laundry", "afterRestart": "again", "cwd": t.TempDir(), "steps": []map[string]any{
		{"id": "sort", "name": "Sort", "kind": "shell", "command": "echo sorted"}, all}}); err != nil {
		t.Fatal(err)
	}
	return &crew{T: t, st: st, came: make(chan mux.SpawnOptions, 5), alive: map[string]bool{}}
}

func (c *crew) Spawn(o mux.SpawnOptions) (mux.PaneInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	id := "pane-" + string(rune('1'+len(c.alive)))
	c.alive[id] = true
	c.came <- o
	return mux.PaneInfo{ID: id, Harness: o.Harness, Status: "running", Alive: true}, nil
}

func (c *crew) Get(id string) (mux.PaneInfo, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	there, known := c.alive[id]
	return mux.PaneInfo{ID: id, Status: "running", Alive: there}, known
}
func (c *crew) SnapshotText(string) (string, error) { return "", nil }
func (c *crew) Ready(string) bool                   { c.mu.Lock(); defer c.mu.Unlock(); return !c.busy }

func (c *crew) Stop(string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stopped++
	return c.fails
}

func (c *crew) let(do func()) { c.mu.Lock(); defer c.mu.Unlock(); do() }

func (c *crew) until(what string, is func() bool) {
	c.Helper()
	for end := time.Now().Add(8 * time.Second); !is(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			c.Fatalf("never: %s; %s", what, c.says())
		}
	}
}

// log is the step in the run that goes on now.
func (c *crew) log() (run domain.Record, step StepResult) {
	runs, _ := c.st.List(c.Context(), domain.Query{Kind: "run"})
	if len(runs) == 0 {
		return run, step
	}
	run, _ = c.st.RunNow(c.Context(), runs[0].ID)
	return run, ParseStepLogs(run)[1]
}

func (c *crew) says() string {
	run, step := c.log()
	return step.Status + ": " + run.StringProp("summary")
}

func (c *crew) askFresh(e *Engine) {
	c.Helper()
	c.until("the step has an agent", func() bool { _, step := c.log(); return step.PaneID != "" })
	c.until("a fresh one is asked for", func() bool { run, _ := c.log(); return e.FreshAgent(run.ID, "wash", "take the blue soap") == nil })
}

func (c *crew) nobodyCame() {
	c.Helper()
	select {
	case <-c.came:
		c.Fatal("a fresh agent works beside the old one")
	default:
	}
}

func (c *crew) fresh() string {
	c.Helper()
	select {
	case o := <-c.came:
		return o.InitialPrompt
	case <-time.After(8 * time.Second):
		c.Fatal("no fresh agent comes; " + c.says())
		return ""
	}
}

// TestTheAgentOfAPersonEndsItsTurnFirst, and is not stopped.
func TestTheAgentOfAPersonEndsItsTurnFirst(t *testing.T) {
	c := newCrew(t, map[string]any{"paneId": "mine"})
	c.alive["mine"], c.busy = true, true
	e := NewEngine(c.st, c, func(ctx context.Context, action string, args map[string]any) (any, error) {
		if action != "pane.send" {
			return nil, errors.New("not wired")
		}
		state := domain.MessageSent
		if strings.Contains(args["text"].(string), "went to another agent") {
			state = domain.MessageWaiting // because it is at work
		}
		return c.st.Create(ctx, "message", "", map[string]any{"title": "m", "paneId": args["id"], "text": args["text"], "state": state})
	})
	defer e.Stop(5 * time.Second)
	e.RunAsync("laundry")
	c.askFresh(e)
	c.until("it says what it waits for", func() bool {
		return strings.Contains(c.says(), "as soon as the agent in mine has read that and ended its turn")
	})
	told := func() domain.Record {
		all, _ := c.st.List(t.Context(), domain.Query{Kind: "message", Filters: map[string]string{"state": domain.MessageWaiting}})
		return all[0]
	}()
	c.let(func() { c.busy = false })
	time.Sleep(quietFor + 300*time.Millisecond) // it is free, and has not read it
	c.nobodyCame()
	if _, err := c.st.Patch(t.Context(), told.Ref(), map[string]any{"state": domain.MessageSent}); err != nil {
		t.Fatal(err)
	}
	if prompt := c.fresh(); !strings.Contains(prompt, "take the blue soap") || !strings.Contains(prompt, "was told to leave it to you") {
		t.Errorf("the fresh one hears: %s", prompt)
	}
	if c.stopped > 0 || !c.alive["mine"] {
		t.Error("the pane of the person was stopped")
	}
}

// TestAnAgentThatDoesNotEndFailsNothing: the step waits for it, and says so.
func TestAnAgentThatDoesNotEndFailsNothing(t *testing.T) {
	c := newCrew(t, nil)
	c.fails = errors.New("no such right")
	e := NewEngine(c.st, c, nil)
	defer e.Stop(5 * time.Second)
	e.RunAsync("laundry")
	c.fresh()
	c.askFresh(e)
	c.until("it says so", func() bool {
		return strings.Contains(c.says(), "needs_input: A fresh agent gets Wash as soon as the one in pane-1 is gone. It cannot be stopped: no such right")
	})
	c.nobodyCame()
	c.let(func() { c.alive["pane-1"] = false })
	c.fresh()
	if run, _ := c.log(); domain.RunEnded(run) {
		t.Errorf("the run is %s", run.StringProp("status"))
	}
}

// TestTheWishForAFreshAgentOutlivesARestart, whether the old one is gone by then or not.
func TestTheWishForAFreshAgentOutlivesARestart(t *testing.T) {
	for _, goes := range []bool{true, false} {
		c := newCrew(t, nil)
		e := NewEngine(c.st, c, nil)
		e.RunAsync("laundry")
		c.fresh()
		c.askFresh(e)
		c.until("the old one is stopped", func() (yes bool) { c.let(func() { yes = c.stopped > 0 }); return yes })
		if !e.Stop(5 * time.Second) {
			t.Fatal("it does not stop")
		}
		c.let(func() { c.alive["pane-1"], c.stopped = !goes, 0 })
		e = NewEngine(c.st, c, nil)
		e.AgainAfterRestart()
		if !goes {
			c.until("the old one is stopped again", func() (yes bool) { c.let(func() { yes = c.stopped > 0 }); return yes })
			c.nobodyCame()
			c.let(func() { c.alive["pane-1"] = false })
		}
		if prompt := c.fresh(); !strings.Contains(prompt, "take the blue soap") {
			t.Errorf("gone %v: the fresh one hears: %s", goes, prompt)
		}
		c.until("the step has the new one", func() bool { _, step := c.log(); return step.PaneID == "pane-2" })
		if !e.Stop(5 * time.Second) { // once more: now the new one is the one that keeps it
			t.Fatal("it does not stop")
		}
		e = NewEngine(c.st, c, nil)
		e.AgainAfterRestart()
		c.until("it goes on with it", func() bool { run, step := c.log(); return step.PaneID == "pane-2" && e.Advance(run.ID, "ok") })
		c.until("it ends", func() bool { run, _ := c.log(); return run.StringProp("status") == "passed" })
		c.nobodyCame()
		if run, _ := c.log(); e.forFresh(t.Context(), run.ID, "wash") != "" {
			t.Error("the word for the fresh one stays")
		}
		e.Stop(5 * time.Second)
	}
}
