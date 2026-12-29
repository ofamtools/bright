package queue

import (
	"context"
	"errors"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// TestWhatNobodyHandedInIsNotReady: the yes was for one commit, and the branch has another one.
func TestWhatNobodyHandedInIsNotReady(t *testing.T) {
	for _, pipe := range []string{"", "Wash"} {
		l := newLaundry(t, map[string]any{"readyPipelineId": pipe})
		sock := l.add("sock", "s1")
		if pipe != "" {
			l.look(time.Second)
			l.end(l.began("Wash"), "passed", "")
		}
		l.head["sock"] = "s2"
		l.look(time.Second)
		if e := l.is(sock, domain.EntryGettingReady, "newer commit"); e.StringProp("commit") != "s2" || e.StringProp("readyCommit") != "" {
			t.Errorf("made ready by %q: %v", pipe, e.Props)
		}
	}
}

// TestAClockThatGoesBack starts nothing twice, and nothing an hour late.
func TestAClockThatGoesBack(t *testing.T) {
	l := newLaundry(t, nil)
	sock := l.add("sock", "s1")
	l.look(-time.Hour)
	l.end(l.began("Wash"), "passed", "")
	l.look(time.Second)
	l.is(sock, domain.EntryReady, "")

	l.look(-time.Hour)
	l.look(3 * time.Minute)
	dry := l.began("Dry")
	l.now = l.now.Add(-time.Hour)
	l.end(dry, "passed", "") // and did not take it
	for range 3 {
		l.look(time.Minute)
	}
	l.is(sock, domain.EntryReady, "did not take this")
	l.starts("Wash", "Dry")

	l.now = time.Now().UTC() // StartNow has the real clock
	l.ok(StartNow(context.Background(), l.st, "basket"))
	l.look(-time.Hour)
	dry = l.began("Dry")
	l.look(time.Second)
	l.end(dry, "passed", "")
	l.look(time.Second)
	l.look(time.Second)
	l.starts("Wash", "Dry", "Dry")
}

// TestABranchThatCannotBeReadIsLookedAtAgain, and only one that is gone waits for a person.
func TestABranchThatCannotBeReadIsLookedAtAgain(t *testing.T) {
	l := newLaundry(t, nil)
	shirt, sock := l.ready("shirt", "h1"), l.add("sock", "s1")
	l.look(time.Second)
	wash := l.began("Wash")
	l.gitSays = errors.New("the disk sleeps")
	l.end(wash, "passed", "")
	l.look(time.Second)
	l.is(sock, domain.EntryGettingReady, "the disk sleeps")
	l.look(time.Hour)
	l.is(shirt, domain.EntryReady, "the disk sleeps")
	l.starts("Wash", "Wash")
	l.gitSays = nil
	l.look(time.Second)
	dry := l.began("Dry")
	l.is(sock, domain.EntryReady, "")
	l.gitSays = errors.New("the disk sleeps")
	l.take(dry)
	l.gitSays = nil
	l.end(dry, "passed", "")
	l.look(time.Second)
	dry = l.began("Dry") // by itself, because nothing was wrong with them
	delete(l.head, "sock")
	l.take(dry, shirt)
	l.is(sock, domain.EntryWaitsForYou, "no such branch")
}

// TestAPauseThatWasCutOff ends with the hold of the queue.
func TestAPauseThatWasCutOff(t *testing.T) {
	ctx := context.Background()
	l := newLaundry(t, map[string]any{"starts": domain.QueueAtOnce})
	l.ready("sock", "s1")
	dry := l.began("Dry")
	l.ok(Hold(ctx, l.st, "basket", true))
	l.eng.cutAfterPause = true
	func() {
		defer func() { _ = recover() }()
		l.look(time.Second)
	}()
	l.patch("run", dry, map[string]any{"status": "paused"})
	l.restart(dry)
	l.eng.paused[dry] = true
	l.look(time.Second)
	l.ok(Hold(ctx, l.st, "basket", false))
	l.eng.busy = true // it cannot go on at this moment
	l.look(time.Second)
	l.eng.busy = false
	l.look(time.Second)
	if l.eng.paused[dry] {
		t.Fatal("the run stays paused")
	}
}

// TestWhoCouldNotBeToldIsToldLater, and the entry says so until then.
func TestWhoCouldNotBeToldIsToldLater(t *testing.T) {
	l := newLaundry(t, nil)
	sock := l.ready("sock", "s1")
	l.ok(GiveBack(context.Background(), l.st, sock, "It has a hole"))
	l.deaf = errors.New("nobody at the door")
	told := func() string { return l.is(sock, domain.EntryGivenBack, "hole").StringProp("told") }
	l.look(time.Second)
	if told() != "Not told yet: nobody at the door" {
		t.Fatalf("told %q", told())
	}
	l.deaf = nil
	l.look(time.Hour)
	l.look(time.Hour)
	if told() != "Told" || len(l.told) != 1 {
		t.Fatalf("told %q, %q", told(), l.told)
	}
}
