package vt

import "testing"

// An upgrade can come between any two bytes that a program writes.
func TestStateCarriesASplitSequence(t *testing.T) {
	const text = "a\x1b[1;38;5;196mred\x1b[0m\x1b]0;Title\x07 · ü€😀 end"
	whole := New(40, 3)
	_, _ = whole.Write([]byte(text))
	want := whole.ExportState()
	for i := range len(text) {
		first := New(40, 3)
		_, _ = first.Write([]byte(text[:i]))
		next := Restore(first.ExportState())
		_, _ = next.Write([]byte(text[i:]))
		if got := next.ExportState(); got.CellsB64 != want.CellsB64 || got.Title != want.Title {
			t.Errorf("split after %q: %q, title %q", text[:i], next.PlainText(), got.Title)
		}
	}
}
