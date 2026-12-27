package app

import (
	"testing"
	"time"
)

// The time of a snapshot stands still, and all snapshots of one frame have the same.
func TestTimeStandsStillInAFrame(t *testing.T) {
	a := &App{}
	start := time.Now().Add(-time.Hour)
	a.frame.begin(start)
	first, second := newPageSnapshot(a), newPageSnapshot(a)
	a.frame.end()
	if !first.Now().Equal(start) || !second.Now().Equal(start) {
		t.Errorf("one frame, several times: %v and %v, want %v", first.Now(), second.Now(), start)
	}
	between := newPageSnapshot(a)
	at := between.Now()
	time.Sleep(time.Millisecond)
	if !at.After(start) || !between.Now().Equal(at) {
		t.Errorf("after the frame it is %v, and then %v", at, between.Now())
	}
}
