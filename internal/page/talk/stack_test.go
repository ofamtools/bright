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
