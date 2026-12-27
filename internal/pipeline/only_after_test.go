package pipeline

import (
	"testing"
	"time"

	"bright/internal/domain"
)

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
	waits := func(run domain.Record, why string) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			now, err := w.st.RunNow(t.Context(), run.ID)
			if err == nil && now.StringProp("status") == "queued" && now.StringProp("summary") == why {
				return
			}
			if time.Now().After(end) {
				t.Fatalf("%s is %s: %s (%v)", now.ID, now.StringProp("status"), now.StringProp("summary"), err)
			}
		}
	}

	w.start(e, "Release", "release1", false)
	w.begins("release1")
	w.start(e, "Dry", "dry", false)
	w.begins("dry")
	first := update()
	waits(first, `Waits until "Dry" and "Release" is done`)
	for range 2 { // asked for twice, it is there once
		if run := update("Release"); run.ID != first.ID || domain.FormatValue(run.Props["after"]) == "" {
			t.Fatalf("the update that waits already became %s: %v", run.ID, run.Props)
		}
	}
	if update().ID != first.ID || len(e.WaitsOnlyFor("Update")) != 1 {
		t.Error("a later start took the wish back")
	}
	waits(first, `Waits until "Release" is done`)

	if !e.Stop(10 * time.Second) {
		t.Fatal("it did not stop")
	}
	e = w.engine(names...)
	e.AgainAfterRestart()
	for range 2 { // in any order
		<-w.starts
	}
	waits(first, `Waits until "Release" is done`)
	next := w.start(e, "Release", "release2", false)
	w.let["release1"] <- true
	w.begins("update") // beside the other one
	waits(next, `Waits until "Update" is done`)
	w.let["update"] <- true
	w.begins("release2")
	w.let["release2"] <- true
	w.let["dry"] <- true
	if !e.Stop(10 * time.Second) {
		t.Error("it did not stop at the end")
	}
}
