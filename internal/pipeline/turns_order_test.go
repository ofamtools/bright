package pipeline

import (
	"testing"
	"time"

	"bright/internal/domain"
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

func TestAloneComesBeforeThoseThatCameLater(t *testing.T) {
	w := newWashing(t)
	w.pipeline("Any", map[string]any{}, holds("{{who}}"))
	w.pipeline("Update", map[string]any{"runs": "alone"}, holds("{{who}}"))
	e := w.engine("a1", "a2", "a3", "u")
	w.start(e, "Any", "a1", false)
	w.begins("a1")
	w.start(e, "Any", "a2", false)
	w.begins("a2")
	if u := w.start(e, "Update", "u", false); u.StringProp("summary") != `Waits until "Any" (who a1) and "Any" (who a2) is done` {
		t.Errorf("the update says: %s", u.StringProp("summary"))
	}
	if a3 := w.start(e, "Any", "a3", false); a3.StringProp("summary") != `Waits until "Update" is done` {
		t.Errorf("one that came later is %s: %s", a3.StringProp("status"), a3.StringProp("summary"))
	}
	for _, next := range [][2]string{{"a1", ""}, {"a2", "u"}, {"u", "a3"}, {"a3", ""}} {
		w.let[next[0]] <- true
		if next[1] != "" {
			w.begins(next[1])
		}
	}
	w.start(e, "Any", "a3", true)
}
