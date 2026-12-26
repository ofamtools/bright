package domain

import (
	"testing"
	"time"
)

func TestSleepMathUsesWallClockTime(t *testing.T) {
	liveNow := time.Now()
	want := liveNow.Round(0)
	if liveNow == want {
		t.Fatal("time.Now() had no monotonic reading to strip")
	}
	if got := wallTime(liveNow); got != want {
		t.Fatalf("wallTime(liveNow) = %v, want %v (monotonic reading not stripped)", got, want)
	}
	if got := (Sleeps{}).After(liveNow, 0); got != want {
		t.Fatalf("Sleeps{}.After(liveNow, 0) = %v, want %v (monotonic reading not stripped)", got, want)
	}

	slept := Sleeps{{From: liveNow.Add(10 * time.Minute), To: liveNow.Add(5*time.Hour + 10*time.Minute)}}
	if got := slept.Awake(liveNow, liveNow.Add(5*time.Hour+30*time.Minute)); got != 30*time.Minute {
		t.Fatalf("Awake across 5h sleep = %v, want 30m", got)
	}
	if got, wantAfter := slept.After(liveNow, 30*time.Minute), want.Add(5*time.Hour+30*time.Minute); got != wantAfter {
		t.Fatalf("After across 5h sleep = %v, want %v", got, wantAfter)
	}
}
