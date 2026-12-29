package reply

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

var (
	one = domain.Ref{Kind: "turn", ID: "one"}
	two = domain.Ref{Kind: "turn", ID: "two"}
	t0  = time.Unix(0, 0)
)

func write(b *Box, text string) {
	for _, r := range text {
		b.Type(r)
	}
}

func TestSlidesOutAndBackThenRests(t *testing.T) {
	b := New()
	if b.Tick(t0) {
		t.Error("a closed box must not ask for a redraw")
	}
	b.Open(Target{Thread: one}, t0, true)
	write(b, "x") // focused before anything has moved
	if b.Text() != "x" || !b.Editing() {
		t.Error("the box must take text from the first key")
	}
	full := b.FullHeight(60, 20)
	last := b.Height(60, 20)
	for ms := 40; ms <= 160; ms += 40 {
		if !b.Tick(t0.Add(time.Duration(ms) * time.Millisecond)) {
			t.Fatalf("still sliding at %d ms", ms)
		}
		h := b.Height(60, 20)
		if h <= last {
			t.Fatalf("height at %d ms = %d, want more than %d", ms, h, last)
		}
		last = h
	}
	if last != full || b.Tick(t0.Add(time.Second)) {
		t.Errorf("height = %d of %d, and the box must rest once it is out", last, full)
	}

	b.Close(t0.Add(time.Second))
	if b.Editing() || b.Height(60, 20) != full {
		t.Error("a closing box gives up the focus at once and still takes its height")
	}
	b.Tick(t0.Add(2 * time.Second))
	if _, open := b.Target(); open || b.Height(60, 20) != 0 || b.Tick(t0.Add(3*time.Second)) {
		t.Error("the box must be gone after the slide")
	}

	b.Open(Target{Thread: one}, t0, false)
	if b.Height(60, 20) != full {
		t.Error("without the slide the box is out at once")
	}
	if b.Close(t0); b.Height(60, 20) != 0 {
		t.Error("without the slide the box is gone at once")
	}
}

func TestDraftBelongsToItsThread(t *testing.T) {
	b := New()
	b.Open(Target{Thread: one}, t0, false)
	write(b, "half a thought")
	b.Open(Target{Thread: two}, t0, false)
	if b.Text() != "" || b.Under(one) {
		t.Errorf("text = %q, want an empty box under the second thread only", b.Text())
	}
	b.Drop(t0)
	b.Open(Target{Thread: one}, t0, false)
	if b.Text() != "half a thought" {
		t.Errorf("text = %q, want the first thread's draft", b.Text())
	}
	b.Clear()
	b.Close(t0)
	b.Open(Target{Thread: one}, t0, false)
	if b.Text() != "" {
		t.Errorf("text = %q, a sent reply leaves no draft", b.Text())
	}
}

func TestGrowsWithTextThenScrollsToTheCursor(t *testing.T) {
	b := New()
	b.Open(Target{Thread: one}, t0, false)
	small := b.Height(40, 30)
	write(b, strings.Repeat("line\n", 30)+"the end")
	if h := b.Height(40, 30); h != frame+maxText || h <= small {
		t.Errorf("height = %d, want the limit %d", h, frame+maxText)
	}
	for _, room := range []int{-2, 3, 5, 8} {
		h := b.Height(40, room)
		if h != max(minHeight, room) {
			t.Errorf("height in %d rows = %d", room, h)
		}
		s := render.NewScreen(40, 12)
		b.Draw(page.Canvas{Screen: s, Area: render.Rect{W: 40, H: h}, Live: true}, "Builder", false)
		x, y, visible := s.Cursor()
		if !visible || y < 1 || y > h-2 || s.CellAt(x-1, y).Rune != 'd' {
			t.Errorf("in %d rows the cursor is at %d,%d (%v), want it after the last letter", room, x, y, visible)
		}
	}
}

func TestKeysAfterADropAreStrayUntilAPause(t *testing.T) {
	b := New()
	b.Open(Target{Thread: one}, t0, true)
	at := func(ms int) time.Time { return t0.Add(time.Duration(ms) * time.Millisecond) }
	b.Drop(at(0))
	for _, ms := range []int{100, 500, 900} {
		if !b.Stray(at(ms)) {
			t.Errorf("the key at %d ms was still meant for the box", ms)
		}
	}
	if b.Stray(at(1400)) || b.Stray(at(1410)) {
		t.Error("after a pause, keys are commands again")
	}
	b.Open(Target{Thread: one}, at(2000), true)
	b.Close(at(2100))
	if b.Stray(at(2101)) {
		t.Error("a box the owner closed leaves no stray keys")
	}
}

func TestReplyVisualLineReadlineOperations(t *testing.T) {
	b := New()
	b.Open(Target{Thread: one}, t0, false)
	// W=24 -> textWidth=20: "alpha beta gamma " (17) wraps before "delta epsilon" (13).
	const sample = "alpha beta gamma delta epsilon"
	write(b, sample)
	s := render.NewScreen(24, 10)
	b.Draw(page.Canvas{Screen: s, Area: render.Rect{W: 24, H: 8}, Live: true}, "Builder", false)

	b.Edit("start")
	if at, _ := b.Caret(); at != 17 {
		t.Fatalf("ctrl+a caret = %d, want 17 (start of wrapped line 2)", at)
	}
	b.Edit("end")
	if at, n := b.Caret(); at != n {
		t.Fatalf("ctrl+e caret = %d, want %d", at, n)
	}
	b.Edit("kill-start")
	if got := b.Text(); got != "alpha beta gamma " {
		t.Fatalf("ctrl+u text = %q, want %q", got, "alpha beta gamma ")
	}

	// Re-open keeps wrap width synced; verify ctrl+k kills only the current visual line.
	b.Clear()
	write(b, sample)
	b.Close(t0)
	b.Open(Target{Thread: one}, t0, false)
	b.Edit("start") // 17
	b.Edit("left")  // 16 (visual line 0)
	b.Edit("start") // 0
	for range 5 {
		b.Edit("right")
	}
	b.Edit("kill-end")
	if got := b.Text(); got != "alphadelta epsilon" {
		t.Fatalf("ctrl+k text = %q, want %q", got, "alphadelta epsilon")
	}

	// Opt-out disables visual-line scoping and jumps to index 0.
	b.SetVisualLines(false)
	b.Clear()
	write(b, sample)
	b.Edit("start")
	if at, _ := b.Caret(); at != 0 {
		t.Fatalf("ctrl+a with visual lines off = %d, want 0", at)
	}
}
