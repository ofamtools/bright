package app

import (
	"testing"
	"time"
)

// A done task leaves the Active view with no key pressed: the main loop asks the page on
// screen when to redraw, and draws when that time comes.
func TestTasksPageWakesTheLoopWhenADoneTaskExpires(t *testing.T) {
	u := newHub(t, 200, 60)
	u.task("moving", "Moving", "in_progress")
	u.task("shipped", "Shipped", "done") // the store stamps completedAt now
	u.outliner()

	now := time.Now()
	if u.a.over.hostedWakeDue(now) {
		t.Fatal("nothing has expired yet, so the idle loop must not redraw")
	}
	if !u.a.over.hostedWakeDue(now.Add(31 * time.Minute)) {
		t.Fatal("after 30 minutes the Tasks page must ask for a redraw")
	}
}
