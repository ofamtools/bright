package queue

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/queue/diag"
)

// TestTheQueueWaitsForWhatIsGettingReady, so that both go out together.
func TestTheQueueWaitsForWhatIsGettingReady(t *testing.T) {
	l := newLaundry(t, nil)
	sock, shirt := l.add("sock", "s1"), l.add("shirt", "h1")
	l.look(time.Second)
	one, two := l.began("Wash"), l.began("Wash")
	if run, _ := l.st.Get(t.Context(), domain.Ref{Kind: "run", ID: one}); startedEntry(run) != sock {
		one, two = two, one
	}
	l.end(one, "passed", "")
	l.look(3 * time.Minute) // longer than the pause
	l.is(sock, domain.EntryReady, "")
	l.starts("Wash", "Wash")
	l.end(two, "passed", "")
	l.look(time.Second)
	l.take(l.began("Dry"), sock, shirt)
}

// TestWaitingWithoutALimitNamesNoTime, or the keeper would look again and again without a rest.
func TestWaitingWithoutALimitNamesNoTime(t *testing.T) {
	l := newLaundry(t, map[string]any{"longestSec": 0})
	l.ready("sock", "s1")
	l.add("shirt", "h1")
	l.look(time.Second)
	l.began("Wash")
	if next := l.look(time.Hour); !next.IsZero() {
		t.Fatalf("it looks again at %v, though nobody knows when it starts", next)
	}
	l.starts("Wash", "Wash")
}

// TestWhatStandsStillHoldsUpNobody, also not those who stand in line behind it.
func TestWhatStandsStillHoldsUpNobody(t *testing.T) {
	l := newLaundry(t, nil)
	_, err := l.st.Create(t.Context(), "pipeline", "Wash", map[string]any{"title": "Wash", "runs": domain.RunsOne})
	l.ok(err)
	sock := l.ready("sock", "s1")
	l.add("shirt", "h1")
	l.look(time.Second)
	wash := l.began("Wash")
	l.add("coat", "c1") // stands in line
	l.look(3 * time.Minute)
	l.starts("Wash", "Wash")
	l.patch("run", wash, map[string]any{"status": "paused"})
	l.look(time.Second)
	l.take(l.began("Dry"), sock)
}

// TestWhatFailsOnMainTooIsTriedOnceForEachCommitOfIt, and not reviewed again.
func TestWhatFailsOnMainTooIsTriedOnceForEachCommitOfIt(t *testing.T) {
	l := newLaundry(t, nil)
	sock := l.ready("sock", "s1")
	l.look(3 * time.Minute)
	for _, main := range []string{"m1", "m2"} {
		dry := l.began("Dry")
		l.take(dry, sock)
		l.main = main
		l.patch("run", dry, map[string]any{"stepLogs": []any{map[string]any{"status": "failed",
			"output": `{"answer":"none","breaking":[],"failsOn":{"name":"origin/main","commit":"` + main + `"},"output":"cut of`}}})
		l.end(dry, "failed", "It fails on origin/main too")
		for range 3 {
			if next := l.look(time.Hour); !next.IsZero() {
				t.Fatalf("it looks again at %v, though nothing is due", next)
			}
		}
		l.is(sock, domain.EntryWaitsForYou, "when origin/main has another commit")
		if main == "m1" {
			l.starts("Wash", "Dry")
			l.main = "m2"
			l.look(time.Second)
		}
	}
	l.starts("Wash", "Dry", "Dry")
}

// TestWhatWaitsForAnAnswerIsNotMadeReadyTwice, neither by a new hand-in nor by a retry.
func TestWhatWaitsForAnAnswerIsNotMadeReadyTwice(t *testing.T) {
	l := newLaundry(t, nil)
	sock := l.add("sock", "s1")
	l.look(time.Second)
	wash := l.began("Wash")
	l.patch("run", wash, map[string]any{"status": "needs_input", "summary": "How hot?"})
	l.look(time.Second)
	asked := l.is(sock, domain.EntryWaitsForYou, "How hot?").StringProp("askedAt")

	l.add("sock", "s2")
	if _, err := RetryEntry(t.Context(), l.st, sock, l.headOf); err == nil || !strings.Contains(err.Error(), "waits for an answer") {
		t.Fatalf("the retry answers %v", err)
	}
	l.look(time.Second)
	if e := l.is(sock, domain.EntryWaitsForYou, "How hot?"); e.StringProp("readyRunId") != wash || e.StringProp("askedAt") != asked {
		t.Fatalf("its run was left behind: %v", e.Props)
	}
	l.starts("Wash")

	l.patch("run", wash, map[string]any{"status": "cancelled"}) // nobody has to answer any more
	if e, err := RetryEntry(t.Context(), l.st, sock, l.headOf); err != nil || e.StringProp("state") != domain.EntryGettingReady {
		t.Fatalf("%v, %v", err, e.Props)
	}
}

// TestPuttingBackAgainKeepsTheLimit: a step that is run again after a restart is no retry.
func TestPuttingBackAgainKeepsTheLimit(t *testing.T) {
	for reason, tries := range map[string]map[string]any{"It clashes with shirt": {"clashTries": diag.ClashLimit}, "It is wet": {"timesAgain": timesAgain}} {
		l := newLaundry(t, nil)
		sock := l.ready("sock", "s1")
		l.look(3 * time.Minute)
		l.take(l.began("Dry"), sock)
		l.patch(kind, sock, tries)
		for range 2 {
			l.ok(PutBack(t.Context(), l.st, sock, reason))
			e := l.is(sock, domain.EntryWaitsForYou, reason)
			for name, n := range tries {
				if e.IntProp(name) != n.(int)+1 {
					t.Fatalf("%s is %d", name, e.IntProp(name))
				}
			}
		}
	}
}

func startedEntry(run domain.Record) string { return startedFor(run, "entryId") }
