package recover

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestBudgetPaneGoneOnceThenExhausted(t *testing.T) {
	b := NewBudget(1, 0)
	if b.Limit() != 1 || b.Used() != 0 {
		t.Fatalf("unexpected initial budget: used=%d limit=%d", b.Used(), b.Limit())
	}
	note, retry := b.OnPaneGone("claude", "pane-1")
	if !retry || !strings.Contains(note, "1/1") || b.Used() != 1 {
		t.Fatalf("first exit: retry=%v note=%q used=%d", retry, note, b.Used())
	}
	if _, retry := b.OnPaneGone("claude", "pane-2"); retry {
		t.Fatal("second exit should not retry after budget exhausted")
	}
}

func TestBudgetSilenceRespectsBackgroundAndUserInput(t *testing.T) {
	b := NewBudget(1, 30)
	t0 := time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)

	// Start silence clock.
	if _, retry := b.OnTick(t0, false, false, false, nil, "claude", "pane-1"); retry {
		t.Fatal("should not retry immediately")
	}
	// Background work resets the clock.
	if _, retry := b.OnTick(t0.Add(35*time.Second), false, false, false, func() bool { return true }, "claude", "pane-1"); retry {
		t.Fatal("should not retry while background work runs")
	}
	// User input resets the clock.
	if _, retry := b.OnTick(t0.Add(70*time.Second), false, false, true, nil, "claude", "pane-1"); retry {
		t.Fatal("should not retry when user typed")
	}
	// Start silence again, then exceed 30s cleanly.
	if _, retry := b.OnTick(t0.Add(80*time.Second), false, false, false, nil, "claude", "pane-1"); retry {
		t.Fatal("should start silence clock")
	}
	note, retry := b.OnTick(t0.Add(111*time.Second), false, false, false, func() bool { return false }, "claude", "pane-1")
	if !retry || !strings.Contains(note, "1/1") || b.Used() != 1 {
		t.Fatalf("expected silent recovery, got retry=%v note=%q used=%d", retry, note, b.Used())
	}
	// Budget exhausted.
	if _, retry := b.OnTick(t0.Add(200*time.Second), false, false, false, nil, "claude", "pane-2"); retry {
		t.Fatal("should not retry after budget exhausted")
	}
}

func TestClassifyFromFullPreTruncationOutput(t *testing.T) {
	pad := strings.Repeat("ok line\n", 500) // > 4000 bytes (past 2000-byte truncation cap)
	cases := []struct {
		name string
		out  string
		err  error
		want string
	}{
		{"clash_deep", pad + "CONFLICT (content): Merge conflict in foo.go", errors.New("exit 1"), ClassClash},
		{"agent_silent", "", errors.New("claude pane pane-7 exited with code 1"), ClassAgentSilent},
		{"flake_race", pad + "WARNING: DATA RACE\nRead at 0x00", errors.New("exit 1"), ClassFlake},
		{"infra_net", pad + "fatal: unable to access 'https://example.com': dial tcp: i/o timeout", errors.New("exit 128"), ClassInfra},
		{"code_default", pad + "FAIL TestSomething: expected 2, got 3", errors.New("exit 1"), ClassCode},
		{"empty", "", nil, ""},
	}
	for _, tc := range cases {
		if got := Classify(tc.out, tc.err); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}
