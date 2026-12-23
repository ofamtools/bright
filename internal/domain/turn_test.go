package domain

import "testing"

func TestTurnStatusFollowsItsPane(t *testing.T) {
	for _, c := range []struct {
		current, pane string
		exit          int
		want          string
	}{
		{"answered", "running", 0, "working"},
		{"working", "needs_input", 0, "needs_input"},
		{"working", "idle", 0, "answered"},
		{"queued", "idle", 0, "answered"},
		{"needs_input", "idle", 0, "needs_input"},
		{"done", "idle", 0, "done"},
		{"working", "exited", 0, "done"},
		{"working", "exited", -1, "done"},
		{"working", "exited", 143, "done"},
		{"working", "exited", 2, "failed"},
		{"answered", "exited", 2, "answered"},
		{"answered", "done", 0, "done"},
		{"working", "failed", 0, "failed"},
	} {
		if got := TurnStatus(c.current, c.pane, c.exit); got != c.want {
			t.Errorf("TurnStatus(%q, %q, %d) = %q, want %q", c.current, c.pane, c.exit, got, c.want)
		}
	}
}
