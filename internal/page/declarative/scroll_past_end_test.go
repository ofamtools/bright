package declarative_test

import (
	"fmt"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

const simpleListView = `{"ID": "test_list", "Shape": "page", "Sources": [{"Name": "rows", "From": "rows"}],
 "Root": {"use": "list", "args": {"of": "rows"}, "children": [{"use": "text", "each": "rows", "args": {"prop": "title"}}]}}`

type flagStore struct {
	store
	flags map[string]bool
}

func (f flagStore) Flag(name string, fallback bool) bool {
	if v, ok := f.flags[name]; ok {
		return v
	}
	return fallback
}

func newTestHost(n int) *declarative.Host {
	return declarative.New(declarative.Spec{
		View:    []byte(simpleListView),
		Arrange: presenter.NewList,
		Read: func(page.Snapshot) declarative.Reading {
			lines := make([]declarative.Line, n)
			for i := range n {
				title := fmt.Sprintf("row-%02d", i)
				lines[i] = declarative.Line{
					Key:    title,
					Values: func() []value.Field { return []value.Field{{Name: "title", Value: value.TextOf(title)}} },
				}
			}
			return declarative.Reading{Lines: lines}
		},
	})
}

func TestHostObeysScrollPastEndAndScrolloff(t *testing.T) {
	on := flagStore{flags: map[string]bool{domain.ScrollPastEndSetting: true}}
	h := newTestHost(30)
	h.Do(page.Settle{W: 40, H: 10, Scrolloff: 3}, on)

	// Cursor down to last row leaves 3 blank rows below (top=23).
	h.Do(page.Select{Index: 29}, on)
	if got := h.Facts(on).Cursor.ViewTop; got != 23 {
		t.Fatalf("Select last with scroll_past_end=true: ViewTop=%d, want 23", got)
	}

	// Wheel down advances past 23 up to last - scrolloff (26) and stops there.
	h.Do(page.Wheel{Delta: 3}, on)
	if got := h.Facts(on).Cursor.ViewTop; got != 26 {
		t.Fatalf("Wheel +3 at end: ViewTop=%d, want 26", got)
	}
	h.Do(page.Wheel{Delta: 10}, on)
	if got := h.Facts(on).Cursor.ViewTop; got != 26 {
		t.Fatalf("Wheel +10 past maxTop: ViewTop=%d, want 26", got)
	}

	// Reversing back up reaches 0 cleanly.
	h.Do(page.Select{Index: 28}, on)
	if got := h.Facts(on).Cursor.ViewTop; got != 25 {
		t.Fatalf("Select 28 from maxTop: ViewTop=%d, want 25", got)
	}
	h.Do(page.Select{Index: 0}, on)
	if got := h.Facts(on).Cursor.ViewTop; got != 0 {
		t.Fatalf("Select 0: ViewTop=%d, want 0", got)
	}

	// Turning ui.scroll_past_end off restores bottom-clamped top (20).
	off := flagStore{flags: map[string]bool{domain.ScrollPastEndSetting: false}}
	h.Do(page.Settle{W: 40, H: 10, Scrolloff: 3}, off)
	h.Do(page.Select{Index: 29}, off)
	h.Do(page.Wheel{Delta: 10}, off)
	if got := h.Facts(off).Cursor.ViewTop; got != 20 {
		t.Fatalf("with scroll_past_end=false: ViewTop=%d, want 20", got)
	}
}

// Rows that fit again are in sight, also when the cursor is on the last one.
func TestHostShowsAllRowsAgainWhenItGrows(t *testing.T) {
	on := flagStore{flags: map[string]bool{}}
	h := newTestHost(5)
	h.Do(page.Settle{W: 40, H: 1}, on)
	h.Do(page.Select{Index: 4}, on)
	h.Do(page.Settle{W: 40, H: 10}, on)
	if got := h.Facts(on).Cursor.ViewTop; got != 0 {
		t.Fatalf("5 rows in 10 lines: the first in sight is %d, want 0", got)
	}
}
