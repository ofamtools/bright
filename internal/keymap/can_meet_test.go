package keymap

import "testing"

func TestCanMeet(t *testing.T) {
	for _, c := range []struct {
		modeA, whenA, modeB, whenB string
		want                       bool
	}{
		{"normal", "page==lanes || page==pipelines", "normal", "page==pipelines", true},
		{"normal", "page==lanes || page==pipelines", "normal", "page==tasks", false},
		{"normal", "focusedKind==task", "normal", "focusedKind==pane", false},
		{"normal", "focusedKind==task", "normal", "page==tasks", true},
		{"normal", "focusedKind==worktree && page!=worktrees", "normal", "page==worktrees", false},
		{"normal", "page==feed && !hasFocus", "normal", "page==feed && focusedKind==turn", false},
		{"normal", "dotFocused", "normal", "page==tasks && !dotFocused", false},
		{"normal", "tasksList==one && taskUnfolded!=true", "normal", "tasksList==one && taskUnfolded==true", false},
		{"normal", "tasksList==one", "normal", "tasksList==roots", false},
		{"picker", "overlayKind==picker || overlayKind==help", "picker", "overlayKind==input", false},
		{"normal", "", "normal", "liveAttach", true},
		{"minor.task", "", "normal", "focusedKind==pane", false},
		{"minor.task", "", "normal", "page==tasks", true},
		{"minor.task", "", "minor.pane", "", false},
		{"insert", "", "normal", "", false},
		{"insert", "", "global", "", true},
	} {
		a, b := Binding{Mode: c.modeA, When: c.whenA}, Binding{Mode: c.modeB, When: c.whenB}
		if CanMeet(a, b) != c.want || CanMeet(b, a) != c.want {
			t.Errorf("CanMeet(%s %q, %s %q) is not %v both ways", c.modeA, c.whenA, c.modeB, c.whenB, c.want)
		}
	}
}
