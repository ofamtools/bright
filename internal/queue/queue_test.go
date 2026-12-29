package queue

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

func TestWhatIsReadyGoesAndTheRestGoesNext(t *testing.T) {
	ctx := context.Background()
	l := newLaundry(t, nil)
	sock, shirt := l.ready("sock", "s1"), l.ready("shirt", "h1")
	coat := l.add("coat", "c1")
	l.look(time.Second)
	wash := l.began("Wash")
	next := l.look(time.Minute)
	l.look(next.Sub(l.now) - time.Second)
	l.starts("Wash", "Wash", "Wash")
	l.look(time.Second)
	dry := l.began("Dry")
	l.take(dry, sock, shirt)
	l.patch("run", wash, map[string]any{"status": "needs_input", "summary": "Is the coat wool?"})
	l.look(time.Second)
	l.is(coat, domain.EntryWaitsForYou, "wool")
	l.end(wash, "passed", "")
	l.look(time.Hour)
	l.is(coat, domain.EntryReady, "")
	l.starts("Wash", "Wash", "Wash", "Dry") // one at a time

	l.ok(Done(ctx, l.st, sock))
	l.end(dry, "passed", "")
	l.look(time.Second)
	dry = l.began("Dry") // the coat was ready long ago
	l.is(sock, domain.EntryDone, "")
	l.is(shirt, domain.EntryReady, "did not say")
	l.take(dry, shirt, coat)
	l.ok(Done(ctx, l.st, coat))
	l.end(dry, "passed", "")
	for range 3 { // what nobody speaks of does not start it for ever
		l.look(time.Hour)
	}
	l.is(shirt, domain.EntryReady, "did not say")
	l.starts("Wash", "Wash", "Wash", "Dry", "Dry")
}

// TestARestartBeforeEachLook has nothing started twice, and nothing taken twice or lost.
func TestARestartBeforeEachLook(t *testing.T) {
	ctx := context.Background()
	l := newLaundry(t, nil)
	sock := l.add("sock", "s1")
	l.restart()
	l.look(time.Second)
	wash := l.began("Wash")
	l.restart(wash)
	l.look(time.Second)
	l.starts("Wash") // its run is there, whoever started it
	l.restart()      // and now nobody goes on with it
	l.look(time.Second)
	l.settled()
	l.starts("Wash")
	l.look(time.Second)
	l.is(sock, domain.EntryGettingReady, "The daemon stopped during Wash")
	l.end(l.began("Wash"), "passed", "")
	l.restart()
	l.look(time.Second)
	l.is(sock, domain.EntryReady, "")
	l.restart()
	l.look(3 * time.Minute)
	dry := l.began("Dry")
	l.restart(dry)
	l.look(time.Second)
	l.starts("Wash", "Wash", "Dry") // it has taken nothing yet, and is the one all the same
	l.take(dry, sock)
	l.restart(dry)
	l.look(time.Second)
	l.is(sock, domain.EntryTaken, "")

	// The next daemon goes on with the run. It gets the same, and nothing that came since.
	l.head["sock"] = "s2"
	_, err := l.st.Create(ctx, "run", "dry-again", map[string]any{"title": "Dry", "pipelineId": "Dry", "status": "running", "goesOnFrom": dry})
	l.ok(err)
	_, err = l.st.Patch(ctx, domain.Ref{Kind: "run", ID: dry}, map[string]any{"goesOnAs": "dry-again"})
	l.ok(err)
	l.restart("dry-again")
	late := l.add("late", "l1")
	l.patch(kind, late, map[string]any{"state": domain.EntryReady, "readyAt": stamp(l.now), "readyCommit": "l1"})
	l.look(domain.RunSilence + time.Second) // before the run takes again
	l.is(sock, domain.EntryTaken, "")
	l.take("dry-again", sock)
	l.look(time.Hour)
	if got := l.is(sock, domain.EntryTaken, ""); got.StringProp("runId") != "dry-again" || got.StringProp("readyCommit") != "s1" {
		t.Fatalf("taken by %s with %s", got.StringProp("runId"), got.StringProp("readyCommit"))
	}
	l.starts("Wash", "Wash", "Dry")

	// This one is left for good, and silent for long. What it had goes along with what came since.
	l.head["sock"] = "s1"
	l.restart()
	l.look(time.Second)
	l.is(sock, domain.EntryReady, "The daemon stopped during Dry")
	l.take(l.began("Dry"), sock, late)
}

func TestAnEntryIsTakenOnce(t *testing.T) {
	ctx := context.Background()
	l := newLaundry(t, nil)
	var want []string
	for i := range 8 {
		id := l.add(fmt.Sprint("sock", i), "c")
		l.patch(kind, id, map[string]any{"state": domain.EntryReady, "readyCommit": "c"})
		want = append(want, id)
	}
	var wg sync.WaitGroup
	got := make([]Taken, 4)
	for i := range got {
		run, err := l.st.Create(ctx, "run", "", map[string]any{"title": "Dry", "status": "running"})
		l.ok(err)
		wg.Go(func() { got[i], _ = Take(ctx, l.st, "basket", run.ID, nil) })
	}
	wg.Wait()
	var all []string
	for _, g := range got {
		all = append(all, g.EntryIDs...)
	}
	slices.Sort(all)
	slices.Sort(want)
	if !slices.Equal(all, want) {
		t.Fatalf("taken %v, want each of %v once", all, want)
	}
}

func TestAFailedStartWaitsForAPerson(t *testing.T) {
	ctx := context.Background()
	l := newLaundry(t, nil)
	sock := l.ready("sock", "s1")
	l.look(2 * time.Minute)
	dry := l.began("Dry")
	l.end(dry, "failed", "The machine is broken") // before it took anything
	l.look(time.Second)
	l.is(sock, domain.EntryWaitsForYou, "broken")
	l.look(time.Hour)
	l.starts("Wash", "Dry")

	l.patch("run", dry, map[string]any{"createdAt": stamp(time.Now().Add(-time.Hour))}) // StartNow has the real clock
	l.now = time.Now().UTC()
	l.ok(StartNow(ctx, l.st, "basket"))
	l.eng.refuses = errors.New("no power")
	l.look(time.Second)
	l.settled()
	l.is(sock, domain.EntryWaitsForYou, "no power")
	l.eng.refuses = nil
	l.ok(StartNow(ctx, l.st, "basket"))
	l.look(time.Second)
	dry = l.began("Dry")
	l.take(dry, sock)
	l.end(dry, "failed", "Too wet")
	l.look(time.Second)
	l.is(sock, domain.EntryWaitsForYou, "Too wet")
	if q, _ := l.st.Get(ctx, domain.Ref{Kind: "queue", ID: "basket"}); q.BoolProp("startNow") {
		t.Fatal("the wish to start stays")
	}
	l.ok(Close(ctx, l.st, sock))
	if err := StartNow(ctx, l.st, "basket"); err == nil {
		t.Fatal("it starts with nothing")
	}
}

func TestANewerCommitIsMadeReadyAgain(t *testing.T) {
	ctx := context.Background()
	l := newLaundry(t, map[string]any{"waitForOthers": false})
	other, sock := l.ready("other", "o1"), l.add("sock", "s1")
	l.look(time.Second)
	wash := l.began("Wash")
	l.head["sock"] = "s2" // repaired in the run
	l.ok(UseCommit(ctx, l.st, sock, "s2"))
	l.end(wash, "passed", "")
	l.look(time.Second)
	if e := l.is(sock, domain.EntryReady, ""); e.StringProp("readyCommit") != "s2" {
		t.Fatalf("ready for %s", e.StringProp("readyCommit"))
	}
	l.head["sock"] = "s3"
	l.look(3 * time.Minute) // the queue starts, but without it
	dry := l.began("Dry")
	if e := l.is(sock, domain.EntryGettingReady, "newer commit"); e.StringProp("commit") != "s3" {
		t.Fatalf("made ready again with %s", e.StringProp("commit"))
	}
	l.head["other"] = "o2" // after the last look of the keeper
	l.take(dry)
	l.is(other, domain.EntryGettingReady, "newer commit")

	// By itself this does not go on for ever. Handing in again counts anew.
	for i := range timesAgain {
		l.patch(kind, sock, map[string]any{"state": domain.EntryReady, "readyCommit": fmt.Sprint("x", i)})
		l.take(dry)
	}
	l.is(sock, domain.EntryWaitsForYou, "3 times already")
	if l.add("sock", "s4") != sock {
		t.Fatal("handing in again makes a second entry")
	}
	if e := l.is(sock, domain.EntryGettingReady, ""); e.StringProp("commit") != "s4" || e.IntProp("timesAgain") != 0 {
		t.Fatalf("%v", e.Props)
	}
}

func TestGivenBackIsToldOnceAndComesInAsNewWork(t *testing.T) {
	ctx := context.Background()
	l := newLaundry(t, nil)
	sock := l.ready("sock", "s1")
	if GiveBack(ctx, l.st, sock, " ") == nil {
		t.Fatal("no reason is needed")
	}
	tries, err := ParseTries(`[{"what": "alone", "ok": false, "result": "torn", "seconds": 2}]`)
	l.ok(err)
	l.ok(GiveBack(ctx, l.st, sock, "It has a hole", tries...))
	l.look(time.Second)
	l.restart()
	l.look(time.Second)
	if len(l.told) != 1 || !strings.HasPrefix(l.told[0], "pane-sock: ") || !strings.Contains(l.told[0], "It has a hole") {
		t.Fatalf("told %q", l.told)
	}
	again := l.add("sock", "s1")
	e := l.is(again, domain.EntryGettingReady, "")
	if again == sock || e.StringProp("replacesId") != sock || e.Props["tries"] != nil {
		t.Fatalf("%v", e.Props)
	}
	before, _ := l.st.Get(ctx, domain.Ref{Kind: kind, ID: sock})
	before.Props["readyCommit"] = "s2"
	if v := valuesOf(e, before); v["earlierCommit"] != "s2" || !strings.Contains(fmt.Sprint(v["earlierReason"]), "hole") {
		t.Fatalf("the run does not hear why it came back: %v", v)
	}
	if list, _ := l.is(sock, domain.EntryGivenBack, "hole").Props["tries"].([]any); len(list) != 1 {
		t.Fatal("how it was found out is gone")
	}

	// One that is closed while it is made ready needs no run any more.
	l.look(time.Second)
	l.began("Wash")
	l.ok(Close(ctx, l.st, again))
	l.look(time.Second)
	if ids, _ := l.eng.Active(); len(ids) > 0 {
		t.Fatal("its run goes on")
	}
	for _, bad := range []any{"torn", `{"what": "x"}`, `[{"ok": true}]`, []any{map[string]any{"what": "x"}}, `[{"what": "x", "ok": "no"}]`} {
		if _, err := ParseTries(bad); err == nil || !strings.Contains(err.Error(), "a list such as") {
			t.Errorf("%v: %v", bad, err)
		}
	}
}

func TestTheSameBranchAtTheSameMomentIsOneEntry(t *testing.T) {
	l := newLaundry(t, nil)
	var wg sync.WaitGroup
	ids := make([]string, 6)
	for i := range ids {
		wg.Go(func() {
			rec, err := Add(context.Background(), l.st, Entry{QueueID: "basket", Branch: "sock", Commit: "s1", Handoff: fmt.Sprint(i)})
			if err != nil {
				t.Error(err)
			}
			ids[i] = rec.ID
		})
	}
	wg.Wait()
	if slices.Sort(ids); ids[0] != ids[5] {
		t.Fatalf("entries %v", ids)
	}
	_, err := Add(context.Background(), l.st, Entry{QueueID: "basket", Branch: "sock", Commit: "s1", Handoff: "The heel is new"})
	l.ok(err)
	if e := l.is(ids[0], domain.EntryGettingReady, ""); valuesOf(e, domain.Record{})["handoff"] != "The heel is new" {
		t.Fatalf("the run gets %v", valuesOf(e, domain.Record{}))
	}
	l.patch(kind, ids[0], map[string]any{"state": domain.EntryTaken, "readyCommit": "s1"})
	if l.add("sock", "s1") != ids[0] || l.add("sock", "s2") == ids[0] {
		t.Fatal("only a newer commit is new work once a run has it")
	}
}

func TestAHeldQueueStopsWhatIsAtWork(t *testing.T) {
	ctx := context.Background()
	l := newLaundry(t, map[string]any{"starts": domain.QueueAtOnce})
	l.ready("sock", "s1")
	dry := l.began("Dry")
	l.add("shirt", "h1")
	l.ok(Hold(ctx, l.st, "basket", true))
	l.look(time.Hour)
	if !l.eng.paused[dry] {
		t.Fatal("the run goes on")
	}
	l.starts("Wash", "Dry")
	l.restart(dry) // the next daemon still knows that the queue paused it
	l.eng.paused[dry] = true
	l.ok(Hold(ctx, l.st, "basket", false))
	l.look(time.Second)
	if l.eng.paused[dry] {
		t.Fatal("the run does not go on")
	}
	l.began("Wash")
}

// TestAPipelineThatRunsOneAtATime loses no entry: of the runs that wait only the newest is kept.
func TestAPipelineThatRunsOneAtATime(t *testing.T) {
	ctx := context.Background()
	l := newLaundry(t, nil)
	for _, pipe := range []string{"Wash", "Dry"} {
		_, err := l.st.Create(ctx, "pipeline", pipe, map[string]any{"title": pipe, "runs": domain.RunsOne})
		l.ok(err)
	}
	// A run by hand takes the place of one that waited, and is over after a while.
	instead := func(run, pipe string, starts ...string) {
		hand, err := l.st.Create(ctx, "run", "", map[string]any{"title": pipe, "pipelineId": pipe, "status": "running"})
		l.ok(err)
		l.patch("run", hand.ID, map[string]any{"createdAt": stamp(l.now.Add(time.Millisecond))})
		l.eng.open[hand.ID] = nil
		l.end(run, "cancelled", "A newer one waits in its place")
		l.look(time.Second)
		l.look(time.Second)
		l.starts(starts...) // it would only take the place of the other one
		l.end(hand.ID, "passed", "")
		l.look(time.Second)
	}
	sock, shirt := l.add("sock", "s1"), l.add("shirt", "h1")
	l.look(time.Second)
	wash := l.began("Wash")
	l.look(time.Second)
	l.starts("Wash")
	l.end(wash, "passed", "")
	l.look(time.Second)
	instead(l.began("Wash"), "Wash", "Wash", "Wash")
	l.is(sock, domain.EntryReady, "")
	l.is(shirt, domain.EntryGettingReady, "")
	l.end(l.began("Wash"), "passed", "")
	l.look(time.Second)
	l.look(time.Hour)
	instead(l.began("Dry"), "Dry", "Wash", "Wash", "Wash", "Dry")
	l.take(l.began("Dry"), sock, shirt)
}

// The same work handed in again from the right branch closes the entry that was stopped, and nothing else.
func TestAWrongBranchIsClosedWhenTheRightOneComes(t *testing.T) {
	ctx := context.Background()
	l := newLaundry(t, nil)
	in := func(branch, lane, state string) string {
		t.Helper()
		rec, err := Add(ctx, l.st, Entry{QueueID: "basket", Title: "Clean socks", Branch: branch, Commit: branch + "1", LaneID: lane})
		l.ok(err)
		if state != "" {
			l.patch(kind, rec.ID, map[string]any{"state": state})
		}
		return rec.ID
	}
	wrong := in("hamper", "lane-1", domain.EntryStopped)
	other := in("shelf", "lane-2", domain.EntryStopped)
	back := in("drawer", "lane-1", domain.EntryGivenBack)
	right := in("sock", "lane-1", "")
	l.is(wrong, domain.EntryClosed, "")
	l.is(other, domain.EntryStopped, "")
	l.is(back, domain.EntryGivenBack, "")
	l.is(right, domain.EntryGettingReady, "")
}
