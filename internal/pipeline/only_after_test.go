package pipeline

import (
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// waits returns when a run is queued and says why.
func (w *washing) waits(run domain.Record, why string) {
	w.Helper()
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		now, err := w.st.RunNow(w.Context(), run.ID)
		if err == nil && now.StringProp("status") == "queued" && now.StringProp("summary") == why {
			return
		}
		if time.Now().After(end) {
			w.Fatalf("%s is %s: %s (%v)", now.ID, now.StringProp("status"), now.StringProp("summary"), err)
		}
	}
}

// A run can wait for the runs of one pipeline and for nothing else, also over a restart. The next
// run of that one begins after it.
func TestARunWaitsOnlyForSomePipelines(t *testing.T) {
	w := newWashing(t)
	again := func(runs string) map[string]any { return map[string]any{"runs": runs, "afterRestart": "again"} }
	w.pipeline("Release", again("one"), holds("{{who}}"))
	w.pipeline("Dry", again("any"), holds("{{who}}"))
	w.pipeline("Update", again("alone"), holds("update"))
	names := []string{"release1", "release2", "dry", "update"}
	e := w.engine(names...)
	update := func(after ...string) domain.Record {
		t.Helper()
		run, err := e.Start(t.Context(), RunRequest{PipelineID: "Update", NoWait: true, After: after})
		if err != nil {
			t.Fatal(err)
		}
		return run
	}

	w.start(e, "Release", "release1", false)
	w.begins("release1")
	w.start(e, "Dry", "dry", false)
	w.begins("dry")
	first := update()
	w.waits(first, `Waits until "Dry" and "Release" is done`)
	for range 2 { // asked for twice, it is there once
		if run := update("Release"); run.ID != first.ID || domain.FormatValue(run.Props["after"]) == "" {
			t.Fatalf("the update that waits already became %s: %v", run.ID, run.Props)
		}
	}
	asked := update()
	if after, waits := e.WaitsFor("Update"); asked.ID != first.ID || len(after) != 1 || !waits {
		t.Error("a later start took the wish back")
	}
	w.waits(first, `Waits until "Release" is done`)

	if !e.Stop(10 * time.Second) {
		t.Fatal("it did not stop")
	}
	e = w.engine(names...)
	e.AgainAfterRestart()
	for range 2 { // in any order
		<-w.starts
	}
	w.waits(first, `Waits until "Release" is done`)
	next := w.start(e, "Release", "release2", false)
	w.let["release1"] <- true
	w.begins("update") // beside the other one
	w.waits(next, `Waits until "Update" is done`)
	w.let["update"] <- true
	w.begins("release2")
	w.let["release2"] <- true
	w.let["dry"] <- true
	if !e.Stop(10 * time.Second) {
		t.Error("it did not stop at the end")
	}
}

// The next run of that pipeline waits also for one that does not run alone, until that one has ended.
// While it is paused before its turn it holds up nobody.
func TestTheNextRunWaitsForOneThatIsAfterIt(t *testing.T) {
	w := newWashing(t)
	w.pipeline("Release", map[string]any{"runs": "one"}, holds("{{who}}"))
	w.pipeline("Note", map[string]any{"runs": "one"}, holds("{{who}}"))
	e := w.engine("release1", "release2", "release3", "note1", "note2")
	note := func(id string) domain.Record {
		t.Helper()
		run, err := e.Start(t.Context(), RunRequest{
			PipelineID: "Note", RunID: id, NoWait: true, After: []string{"Release"}, Values: map[string]any{"who": id},
		})
		if err != nil {
			t.Fatal(err)
		}
		w.waits(run, `Waits until "Release" is done`)
		return run
	}

	w.start(e, "Release", "release1", false)
	w.begins("release1")
	note("note1")
	next := w.start(e, "Release", "release2", false)
	w.let["release1"] <- true
	w.begins("note1")
	w.waits(next, `Waits until "Note" is done`)
	w.let["note1"] <- true
	w.begins("release2")

	paused := note("note2")
	if !e.Pause(paused.ID) {
		t.Fatal("a run that waits cannot be paused")
	}
	w.start(e, "Release", "release3", false)
	w.let["release2"] <- true
	w.begins("release3")
	if !e.Resume(paused.ID) {
		t.Fatal("it does not go on")
	}
	w.waits(paused, `Waits until "Release" is done`)
	w.let["release3"] <- true
	w.begins("note2")
	w.let["note2"] <- true
	if !e.Stop(10 * time.Second) {
		t.Error("it did not stop at the end")
	}
}
