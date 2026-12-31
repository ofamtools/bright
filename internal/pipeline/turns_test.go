package pipeline

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// washing is a store with pipelines whose steps hold until they are let go.
type washing struct {
	*testing.T
	st     *store.Store
	starts chan string
	let    map[string]chan bool
}

func newWashing(t *testing.T) *washing {
	st, err := store.Open(filepath.Join(t.TempDir(), "b.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return &washing{T: t, st: st, starts: make(chan string, 9), let: map[string]chan bool{}}
}

func (w *washing) pipeline(id string, props map[string]any, steps ...map[string]any) {
	w.Helper()
	list := []any{}
	for _, step := range steps {
		step["id"] = step["name"]
		list = append(list, step)
	}
	props["title"], props["useWorktree"], props["steps"] = id, false, list
	if _, err := w.st.Upsert(w.Context(), "pipeline", id, props); err != nil {
		w.Fatal(err)
	}
}

func holds(who string) map[string]any {
	return map[string]any{"name": "hold", "kind": "record", "action": "hold", "args": map[string]any{"who": who}}
}

func (w *washing) engine(names ...string) *Engine {
	for _, name := range names {
		w.let[name] = make(chan bool)
	}
	var e *Engine
	e = NewEngine(w.st, nil, func(ctx context.Context, action string, args map[string]any) (any, error) {
		who := domain.FormatValue(args["who"])
		if action == "start" {
			return e.Start(ctx, RunRequest{PipelineID: who})
		}
		w.starts <- who
		select {
		case <-w.let[who]:
			return who, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	return e
}

func (w *washing) begins(want string) {
	w.Helper()
	select {
	case got := <-w.starts:
		if got != want {
			w.Fatalf("%s began, not %s", got, want)
		}
	case <-time.After(10 * time.Second):
		w.Fatalf("%s did not begin", want)
	}
}

func (w *washing) start(e *Engine, pipe, id string, wait bool) domain.Record {
	w.Helper()
	run, err := e.Start(w.Context(), RunRequest{PipelineID: pipe, RunID: id, NoWait: !wait, Values: map[string]any{"who": strings.TrimSuffix(id, "-again")}})
	if err != nil {
		w.Fatal(err)
	}
	return run
}

func TestRunsWaitForTheirTurn(t *testing.T) {
	w := newWashing(t)
	w.pipeline("Wash", map[string]any{"runs": "one"}, holds("{{who}}"))
	w.pipeline("Dry", map[string]any{}, holds("{{who}}"))
	w.pipeline("Clean", map[string]any{"runs": "alone"}, holds("{{who}}"))
	e := w.engine("wash1", "wash2", "wash3", "dry1", "dry2", "clean1")
	queued := func(run domain.Record, want string) {
		t.Helper()
		if run.StringProp("status") != "queued" || run.StringProp("summary") != want {
			t.Errorf("%s is %s: %s", run.ID, run.StringProp("status"), run.StringProp("summary"))
		}
	}

	w.start(e, "Wash", "wash1", false)
	w.begins("wash1")
	queued(w.start(e, "Wash", "wash2", false), `Waits until "Wash" is done`)
	if same := w.start(e, "Wash", "wash2-again", false); same.ID != "wash2" {
		t.Errorf("the same once more became %s", same.ID)
	}
	w.start(e, "Wash", "wash3", false)
	if old := w.start(e, "Wash", "wash2", true); old.StringProp("status") != "cancelled" || !strings.Contains(old.StringProp("summary"), "wash3") {
		t.Errorf("the older one is %s: %s", old.StringProp("status"), old.StringProp("summary"))
	} else if old.StringProp("replacedById") != "wash3" {
		t.Errorf("the older one does not name the newer one: %v", old.Props["replacedById"])
	}

	w.start(e, "Dry", "dry1", false)
	w.begins("dry1") // another pipeline does not wait
	queued(w.start(e, "Clean", "clean1", false), `Waits until "Dry" and "Wash" is done`)
	w.let["wash1"] <- true
	w.begins("wash3")
	w.let["wash3"] <- true
	w.let["dry1"] <- true
	w.begins("clean1")
	queued(w.start(e, "Dry", "dry2", false), `Waits until "Clean" is done`)
	if !e.Cancel("dry2") {
		t.Error("a run that waits cannot be cancelled")
	}
	if run := w.start(e, "Dry", "dry2", true); run.StringProp("status") != "cancelled" {
		t.Errorf("dry2 is %s", run.StringProp("status"))
	}
	w.let["clean1"] <- true
	if run := w.start(e, "Clean", "clean1", true); run.StringProp("status") != "passed" {
		t.Errorf("clean1 is %s", run.StringProp("status"))
	}
}

// Each of two runs waits for a run of its own that wants to be alone.
func TestAloneInsideOfOtherRuns(t *testing.T) {
	w := newWashing(t)
	for _, n := range []string{"1", "2"} {
		w.pipeline("Alone"+n, map[string]any{"runs": "alone"}, holds("alone"+n))
		w.pipeline("Outer"+n, map[string]any{}, holds("outer"+n), map[string]any{"name": "start", "kind": "record", "action": "start", "args": map[string]any{"who": "Alone" + n}})
	}
	e := w.engine("outer1", "outer2", "alone1", "alone2")
	w.start(e, "Outer1", "outer1", false)
	w.begins("outer1")
	w.start(e, "Outer2", "outer2", false)
	w.begins("outer2")
	w.let["outer1"] <- true
	w.let["outer2"] <- true
	for range 2 {
		select {
		case who := <-w.starts:
			w.let[who] <- true
		case <-time.After(10 * time.Second):
			t.Fatal("they wait for each other")
		}
	}
	for _, id := range []string{"outer1", "outer2"} {
		if run := w.start(e, "Outer"+id[5:], id, true); run.StringProp("status") != "passed" {
			t.Errorf("%s is %s", id, run.StringProp("summary"))
		}
	}
}

func TestARunGoesOnAfterARestart(t *testing.T) {
	w := newWashing(t)
	stop := func(e *Engine) {
		t.Helper()
		if !e.Stop(10 * time.Second) {
			t.Fatal("it did not stop")
		}
	}
	get := func(id string) domain.Record {
		t.Helper()
		run, err := w.st.Get(t.Context(), domain.Ref{Kind: "run", ID: id})
		if err != nil {
			t.Fatal(err)
		}
		return run
	}
	again := map[string]any{"afterRestart": "again", "restartTimes": 2, "cwd": t.TempDir()}
	w.pipeline("Wash", again, map[string]any{"name": "count", "kind": "shell", "command": "echo {{who}} >> count; wc -l < count"}, holds("{{who}}"))
	w.pipeline("Dry", map[string]any{}, holds("{{who}}"))
	first := w.engine("wash", "dry")
	w.start(first, "Wash", "wash", false)
	w.begins("wash")
	w.start(first, "Dry", "dry", false)
	w.begins("dry")
	if _, err := w.st.Patch(t.Context(), get("wash").Ref(), map[string]any{"memory": map[string]any{"counts": map[string]any{"count": 2}}}); err != nil {
		t.Fatal(err)
	}
	other := w.engine()
	other.AgainAfterRestart() // nothing: a Mabuchii that is still there follows them
	if runs, _ := w.st.List(t.Context(), domain.Query{Kind: "run"}); len(runs) != 2 {
		t.Fatalf("%d runs", len(runs))
	}
	stop(first)

	// It keeps the steps that it began with, also when the pipeline has others now.
	w.pipeline("Wash", map[string]any{}, map[string]any{"name": "other", "kind": "shell", "command": "exit 1"})
	second := w.engine()
	second.AgainAfterRestart()
	w.begins("wash")
	old := get("wash")
	next := get(old.StringProp("goesOnAs"))
	if next.StringProp("goesOnFrom") != "wash" || old.StringProp("status") != "cancelled" || !strings.Contains(old.StringProp("summary"), next.ID) {
		t.Errorf("the old run says %v", old.Props)
	}
	for _, name := range []string{"values", "steps", "memory"} {
		if !reflect.DeepEqual(next.Props[name], old.Props[name]) || next.Props[name] == nil {
			t.Errorf("%s was %v and is %v", name, old.Props[name], next.Props[name])
		}
	}
	if dry := get("dry"); dry.StringProp("status") != "running" || dry.StringProp("goesOnAs") != "" {
		t.Errorf("a pipeline that leaves its runs: %v", dry.Props)
	}
	got := make(chan domain.Record)
	go func() { got <- w.start(second, "Wash", "wash", true) }() // who has the old ID gets the new run
	w.let["wash"] <- true
	if run := <-got; run.ID != next.ID || run.StringProp("status") != "passed" || ParseStepLogs(run)[0].Output != "2" {
		t.Errorf("it ended as %v", run.Props)
	}

	// Not more often than the pipeline allows.
	w.start(second, "Dry", "dry2", false)
	w.begins("dry2")
	w.pipeline("Wash", map[string]any{}, holds("{{who}}"))
	w.start(second, "Wash", "wash2", false)
	w.begins("wash2")
	for range 2 {
		stop(second)
		second = w.engine()
		second.AgainAfterRestart()
		w.begins("wash2")
	}
	stop(second)
	w.engine().AgainAfterRestart()
	last := get(get(get("wash2").StringProp("goesOnAs")).StringProp("goesOnAs"))
	if last.StringProp("status") != "failed" || !strings.Contains(last.StringProp("summary"), "2 times") {
		t.Errorf("the last one is %s: %s", last.StringProp("status"), last.StringProp("summary"))
	}
}
