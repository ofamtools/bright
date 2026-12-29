package app

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

func TestTheQueuesPageReadsInTheBackgroundAndOpensAnEntry(t *testing.T) {
	u := newHub(t, 132, 40)
	u.add("queue", "basket", map[string]any{"title": "Basket", "starts": domain.QueueByKey})
	u.add("queue_entry", "sock", map[string]any{"title": "Red sock", "queueId": "basket", "state": domain.EntryReady})
	// until draws, and draws again when something was read. No clock goes on in between: the
	// next read is due because it is asked for a moment later.
	until := func(what string, ok func() bool) {
		t.Helper()
		limit, at := time.After(10*time.Second), time.Now()
		for u.screen(); !ok(); u.screen() {
			at = at.Add(readPause)
			u.a.feedQueues(at)
			select {
			case <-u.a.dirtyCh:
			case <-limit:
				t.Fatalf("no %q:\n%s", what, u.screen())
			}
		}
	}
	shows := func(text string) {
		t.Helper()
		until(text, func() bool { return strings.Contains(u.screen(), text) })
	}
	// It is the home of an entry, also of one that came in after the last read.
	for _, id := range []string{"sock", "late"} {
		if id == "late" {
			u.add("queue_entry", id, map[string]any{"title": "Late sock", "queueId": "basket", "state": domain.EntryGivenBack, "reason": "a hole"})
		}
		rec := u.get("queue_entry", id)
		u.a.openHome(rec)
		if !u.a.ui.onPage(pageQueues) {
			t.Fatalf("%s opened on %s", id, u.a.ui.currentPage())
		}
		until(rec.Title(), func() bool {
			f, _ := u.a.hostedFacts()
			return f.Focused.Ref() == rec.Ref()
		})
	}
	// The keys of the page change records only with actions, and the page shows it by itself.
	u.press("enter")
	shows("WHAT NOW")
	u.set("queue_entry", "late", "reason", "two holes")
	shows("two holes")
	u.press("esc")
	shows("Red sock")
}
