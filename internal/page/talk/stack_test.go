package talk

import (
	"fmt"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

// Scrolling goes from the newest exchange on into the older ones, stops at the end, and lays
// out only what is near the screen.
func TestAStackScrollsThroughItsExchanges(t *testing.T) {
	var list []Exchange
	for i := range 400 {
		list = append(list, Exchange{turn: domain.Record{ID: fmt.Sprint("turn-", i)}})
	}
	laid := 0
	body := func(ex Exchange) []Line { // three lines, and the one that parts them
		laid++
		return []Line{{text: ex.Turn().ID}, {text: "asked"}, {text: "answered"}}
	}
	st := NewStack()
	st.Settle(list, 6, body)
	top := func() string { return st.Shown(list, body)[0].Line().text }
	if got := st.Shown(list, body); len(got) != 6 || top() != "turn-399" || got[4].Line().text != "turn-398" || got[4].At() != 398 {
		t.Fatalf("the newest is on top and the older one below it, got %v", got)
	}
	if !st.Scroll(list, 4, body) || top() != "turn-398" {
		t.Fatalf("four lines down is the older one, got %q", top())
	}
	if !st.Scroll(list, -4, body) || top() != "turn-399" || st.Scroll(list, -4, body) {
		t.Fatalf("and up again, where it ends, got %q", top())
	}
	if laid > 60 {
		t.Fatalf("laid out %d exchanges of 400 for a few screens", laid)
	}
	st.Show(list, 1)
	st.Settle(list, 6, body)
	if !st.Scroll(list, 50, body) || st.Scroll(list, 1, body) || len(st.Shown(list, body)) != 6 {
		t.Fatalf("it ends with the last line of the oldest at the bottom, got %v", st.Shown(list, body))
	}
}

func TestStackAndReaderScrollPastEndUpToScrolloff(t *testing.T) {
	var list []Exchange
	for i := range 3 {
		list = append(list, Exchange{turn: domain.Record{ID: fmt.Sprint("turn-", i)}})
	}
	body := func(ex Exchange) []Line {
		return []Line{{text: ex.Turn().ID}, {text: "asked"}, {text: "answered"}}
	}

	// Stack with pastEnd=true and scrolloff=3 in 10 rows keeps 4 lines (last line at row 3).
	st := NewStack()
	st.SetScroll(3, true)
	st.Show(list, 2)
	st.Settle(list, 10, body)
	if !st.Scroll(list, 50, body) || st.Scroll(list, 1, body) {
		t.Fatalf("expected stack to scroll past end and stop at scrolloff")
	}
	if shown := st.Shown(list, body); len(shown) != 4 || shown[3].Line().text != "answered" {
		t.Fatalf("past end with scrolloff=3: got %d lines (last=%v), want 4 ending in answered", len(shown), shown)
	}

	// With scrolloff=0, stack stops with only the last line visible.
	st.SetScroll(0, true)
	if !st.Scroll(list, 50, body) || st.Scroll(list, 1, body) {
		t.Fatalf("expected stack with scrolloff=0 to stop at last line")
	}
	if shown := st.Shown(list, body); len(shown) != 1 || shown[0].Line().text != "answered" {
		t.Fatalf("past end with scrolloff=0: got %v, want single line answered", shown)
	}

	// Reader with pastEnd=true obeys scrolloff=3 (max scroll = 20 - 1 - 3 = 16).
	var r Reader
	r.SetScroll(3, true)
	lines := make([]Line, 20)
	r.Settle(lines, 10)
	r.ScrollBy(50)
	if r.Scroll() != 16 || r.Step(1) {
		t.Fatalf("reader past end with scrolloff=3: scroll=%d, want 16 and Step(1)=false", r.Scroll())
	}
	r.SetScroll(3, false)
	r.Settle(lines, 10)
	if r.Scroll() != 10 {
		t.Fatalf("reader with pastEnd=false: scroll=%d, want 10", r.Scroll())
	}
}

// With the setting off again, a stack that stands past its end goes back to a full screen. An exchange that
// was put at the top stays there.
func TestAStackComesBackFromPastItsEnd(t *testing.T) {
	var list []Exchange
	for i := range 6 {
		list = append(list, Exchange{turn: domain.Record{ID: fmt.Sprint("turn-", i)}})
	}
	body := func(ex Exchange) []Line { return []Line{{text: ex.Turn().ID}, {text: "asked"}, {text: "answered"}} }
	st := NewStack()
	st.SetScroll(3, true)
	st.Settle(list, 10, body)
	st.Scroll(list, 100, body)
	st.Settle(list, 10, body)
	if got := len(st.Shown(list, body)); got != 4 {
		t.Fatalf("past the end %d lines are left, want 4", got)
	}
	st.SetScroll(3, false)
	st.Settle(list, 10, body)
	if got := st.Shown(list, body); len(got) != 10 || got[9].Line().text != "answered" {
		t.Fatalf("with the setting off %d lines are in sight, want 10", len(got))
	}
	st.Show(list, 0)
	st.Settle(list, 10, body)
	if st.At(list) != 0 {
		t.Fatalf("the oldest was put at the top, and now %d is there", st.At(list))
	}
}
