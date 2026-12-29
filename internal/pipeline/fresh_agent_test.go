package pipeline

import (
	"strings"
	"sync"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
)

// shift is a place for agents. It notes when a second one comes while the first is still there.
type shift struct {
	mux.Backend
	mu      sync.Mutex
	alive   map[string]bool
	came    chan mux.SpawnOptions
	crowded bool
}

func (s *shift) Spawn(o mux.SpawnOptions) (mux.PaneInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, there := range s.alive {
		s.crowded = s.crowded || there
	}
	id := "pane-" + string(rune('1'+len(s.alive)))
	s.alive[id] = true
	s.came <- o
	return mux.PaneInfo{ID: id, Harness: o.Harness, Status: "running", Alive: true}, nil
}

func (s *shift) Get(id string) (mux.PaneInfo, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	there, known := s.alive[id]
	return mux.PaneInfo{ID: id, Status: "running", Alive: there}, known
}
func (s *shift) SnapshotText(string) (string, error) { return "", nil }

// Stop is slow, as a program is that still cleans up.
func (s *shift) Stop(id string) error {
	time.AfterFunc(100*time.Millisecond, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.alive[id] = false
	})
	return nil
}

func TestAFreshAgentGetsAStepAfterTheOldOneIsGone(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "pipeline", "laundry", map[string]any{"title": "Laundry", "steps": []map[string]any{
		{"id": "wash", "name": "Wash", "kind": "agent", "harness": "claude", "prompt": "Wash it"}}}); err != nil {
		t.Fatal(err)
	}
	panes := &shift{alive: map[string]bool{}, came: make(chan mux.SpawnOptions, 5)}
	eng := NewEngine(st, panes, nil)
	done := make(chan domain.Record, 1)
	go func() {
		run, _ := eng.Run(ctx, "laundry")
		done <- run
	}()
	agent := func() string {
		t.Helper()
		select {
		case o := <-panes.came:
			return o.InitialPrompt
		case <-time.After(5 * time.Second):
			t.Fatal("no agent comes")
			return ""
		}
	}
	if first := agent(); strings.Contains(first, "had this step before you") {
		t.Errorf("the first agent hears of another one: %s", first)
	}
	runs, _ := st.List(ctx, domain.Query{Kind: "run"})
	run := runs[0].ID
	var old StepResult
	for end := time.Now().Add(5 * time.Second); old.Token == "" && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		rec, _ := st.Get(ctx, runs[0].Ref())
		old = ParseStepLogs(rec)[0]
	}
	if _, err := st.Create(ctx, "check_in", "", map[string]any{"token": old.Token, "state": domain.CheckInAnswered, "doing": "the sleeves", "holdup": "no soap", "left": "the collar"}); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if err = eng.FreshAgent(run, "wash", "take the blue soap"); err == nil || time.Now().After(end) {
			break
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	second := agent()
	for _, want := range []string{"Wash it", "the sleeves", "no soap", "the collar", "take the blue soap"} {
		if !strings.Contains(second, want) {
			t.Errorf("the fresh agent does not hear %q: %s", want, second)
		}
	}
	if panes.crowded {
		t.Error("two agents had the step at the same time")
	}
	if err := eng.FreshAgent(run, "dry", ""); err == nil {
		t.Error("a step that no agent has gets a fresh one")
	}
	for end := time.Now().Add(5 * time.Second); !eng.Advance(run, "ok") && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
	}
	if rec := <-done; rec.StringProp("status") != "passed" || eng.forFresh(ctx, run, "wash") != "" {
		t.Errorf("at the end: %v", rec.Props)
	}
}
