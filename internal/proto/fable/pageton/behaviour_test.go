package pageton

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/proto"
)

func of(kind proto.Kind) *driver {
	for _, build := range Set().New {
		if build().Kind() == kind {
			return drive(build)
		}
	}
	return nil
}

func TestQuestionMarkIsTextAndNeverStacks(t *testing.T) {
	d := of(proto.KindList).do("/", "?")
	d.want(t, "? while filtering", "No task matches ?")
	d = of(proto.KindList).do("x", "?")
	if out := d.screen(80, 24); strings.Contains(out, "any key closes") {
		t.Errorf("the keys opened over the delete question:\n%s", out)
	}
}

func TestNoUndoInsideASync(t *testing.T) {
	d := of(proto.KindFeedback).do("x")
	d.want(t, "removed", "u undo")
	left := strings.Count(d.screen(80, 24), "\n")
	d.do("s", "t10", "u")
	if out := d.screen(80, 24); strings.Contains(out, "Put back") || strings.Count(out, "\n") != left {
		t.Errorf("u put a document back into a running sync:\n%s", out)
	}
}

func TestLowWindowsCoverNothing(t *testing.T) {
	d := of(proto.KindList).do("a", "x")
	if out := d.screen(44, 12); !strings.Contains(out, "and 8 more") || !strings.Contains(out, "y delete") {
		t.Errorf("the delete question does not say how many more:\n%s", out)
	}
	for _, build := range Set().New {
		c := drive(build).do("esc", "?")
		out := c.screen(50, 16)
		for _, l := range strings.Split(out, "\n") {
			if _, rest, ok := strings.Cut(l, "any key closes"); ok && strings.Trim(rest, " │┃") != "" {
				t.Errorf("%s: a key row is under the last line: %q", c.c.Title(), l)
			}
		}
	}
	for w := 44; w <= 48; w++ {
		if out := of(proto.KindPage).screen(w, 16); !strings.Contains(out, "too small") && !strings.Contains(out, "Time") {
			t.Errorf("width %d cuts the Time column:\n%s", w, out)
		}
	}
}

func TestAFinishedRunIsNotCancelled(t *testing.T) {
	d := of(proto.KindOverlay).do("esc", "x", "t3000")
	d.do("y")
	d.want(t, "the run ended while the question was open", "Nothing to cancel", "✓ done")
	if out := d.screen(80, 24); strings.Contains(out, "cancelled at") {
		t.Errorf("a finished run was cancelled:\n%s", out)
	}
}
