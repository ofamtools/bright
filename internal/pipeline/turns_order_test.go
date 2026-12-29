package pipeline

import (
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// A release whose step waits for an install that waits for its own turn is still at work.
func TestOneStaysOneWhileAStepWaits(t *testing.T) {
	w := newWashing(t)
	w.pipeline("Install", map[string]any{"runs": "one"}, holds("install"))
	w.pipeline("Release", map[string]any{"runs": "one"},
		map[string]any{"name": "start", "kind": "record", "action": "start", "args": map[string]any{"who": "Install"}},
		holds("{{who}}"))
	e := w.engine("install", "r1", "r2")
	w.start(e, "Install", "i", false)
	w.begins("install")
	w.start(e, "Release", "r1", false)
	isQueued := func() bool {
		runs, _ := w.st.List(t.Context(), domain.Query{Kind: "run", Filters: map[string]string{"pipelineId": "Install", "status": "queued"}})
		return len(runs) > 0
	}
	for end := time.Now().Add(5 * time.Second); !isQueued() && time.Now().Before(end); {
		time.Sleep(5 * time.Millisecond)
	}
	if r2 := w.start(e, "Release", "r2", false); r2.StringProp("status") != "queued" || r2.StringProp("summary") != `Waits until "Release" is done` {
		t.Errorf("the second release is %s: %s", r2.StringProp("status"), r2.StringProp("summary"))
	}
	at := "install"
	for _, next := range []string{"install", "r1", "install", "r2"} { // only one is at work at a time
		w.let[at] <- true
		w.begins(next)
		at = next
	}
	w.let[at] <- true
	w.start(e, "Release", "r2", true)
}

func TestAloneHoldsUpNobodyWhileItWaits(t *testing.T) {
	w := newWashing(t)
	w.pipeline("Any", map[string]any{}, holds("{{who}}"))
	w.pipeline("One", map[string]any{"runs": "one"}, holds("{{who}}"))
	w.pipeline("Update", map[string]any{"runs": "alone"}, holds("u"))
	e := w.engine("a1", "a2", "a3", "o1", "o2", "u")
	w.start(e, "Any", "a1", false)
	w.begins("a1")
	w.start(e, "Any", "a2", false)
	w.begins("a2")
	update := func(by string) domain.Record {
		t.Helper()
		u, err := e.Start(t.Context(), RunRequest{PipelineID: "Update", NoWait: true, StartedByRunID: by})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	u := update("a1")
	if u.StringProp("summary") != `Waits until "Any" (who a1) and "Any" (who a2) is done` {
		t.Errorf("the update says: %s", u.StringProp("summary"))
	}
	w.start(e, "One", "o1", false)
	w.begins("o1") // it came later and does not wait
	w.start(e, "One", "o2", false)

	// One update is enough. It belongs to the last one that asked, when the first one is over.
	if again := update("a2"); again.ID != u.ID || again.StringProp("startedByRunId") != "a1" {
		t.Errorf("the second update is %s of %s", again.ID, again.StringProp("startedByRunId"))
	}
	w.let["a1"] <- true
	w.start(e, "Any", "a1", true)
	if again := update("a2"); again.ID != u.ID || again.StringProp("startedByRunId") != "a2" {
		t.Errorf("the third update is %s of %s", again.ID, again.StringProp("startedByRunId"))
	}

	w.let["a2"] <- true
	w.start(e, "Any", "a2", true)
	w.let["o1"] <- true
	w.begins("u") // before o2, although that one could go on too
	if a3 := w.start(e, "Any", "a3", false); a3.StringProp("summary") != `Waits until "Update" is done` {
		t.Errorf("one that came while it is at work is %s: %s", a3.StringProp("status"), a3.StringProp("summary"))
	}
	if o2 := w.get("o2"); o2.StringProp("status") != "queued" {
		t.Errorf("o2 is %s beside the update", o2.StringProp("status"))
	}
	w.let["u"] <- true
	for range 2 { // both at the same time
		<-w.starts
	}
	w.let["o2"] <- true
	w.let["a3"] <- true
	w.start(e, "One", "o2", true)
	w.start(e, "Any", "a3", true)
}

// One that waits, is paused and would run alone must not take its turn: nobody else could go on.
// A restart does not change that.
func TestAloneThatIsPausedHoldsUpNobody(t *testing.T) {
	w := newWashing(t)
	w.pipeline("Any", map[string]any{}, holds("{{who}}"))
	w.pipeline("Update", map[string]any{"runs": "alone", "afterRestart": "again"}, holds("{{who}}"))
	e := w.engine("a1", "a2", "a3", "u")
	w.start(e, "Any", "a1", false)
	w.begins("a1")
	w.start(e, "Update", "u", false)
	restart := func() {
		t.Helper()
		if !e.Stop(10 * time.Second) {
			t.Fatal("it did not stop")
		}
		e = w.engine()
		e.AgainAfterRestart()
	}
	goes := func(id string) { // it is at work, although the update came before it
		t.Helper()
		w.start(e, "Any", id, false)
		w.begins(id)
		w.let[id] <- true
		w.start(e, "Any", id, true)
	}
	e.Pause("u")
	w.let["a1"] <- true
	w.start(e, "Any", "a1", true)
	goes("a2")
	restart()
	goes("a3")
	id := w.get("u").ID // the one that goes on
	e.Resume(id)
	w.begins("u")
	w.let["u"] <- true
	if u := w.start(e, "Update", id, true); u.StringProp("status") != "passed" {
		t.Errorf("the update is %s: %s", u.StringProp("status"), u.StringProp("summary"))
	}
}

func TestSinceWhenARunWaitsOutlivesARestart(t *testing.T) {
	old := domain.Record{ID: "u", CreatedAt: time.Now().Add(-time.Hour), Props: map[string]any{"status": "queued"}}
	for range 2 {
		next := domain.Record{ID: "next", CreatedAt: time.Now(), Props: fromBefore(old, nil)}
		if since := domain.RunWaitsSince(next); time.Since(since).Round(time.Minute) != time.Hour {
			t.Errorf("it waits since %s", since)
		}
		next.Props["status"] = "queued"
		old = next
	}
}
