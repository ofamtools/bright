package textedit

import (
	"testing"
	"unicode/utf8"

	"pgregory.net/rapid"
)

type bufferMachine struct {
	buf *Buffer
}

func (m *bufferMachine) init(t *rapid.T) {
	initial := rapid.StringOf(rapid.RuneFrom([]rune("abc def\nXYZ-123 🚀日本語"))).Draw(t, "init")
	m.buf = New(initial)
}

func (m *bufferMachine) InsertText(t *rapid.T) {
	s := rapid.StringOfN(rapid.RuneFrom([]rune("abc def\nXYZ-123 🚀日本語")), 1, 16, -1).Draw(t, "insert")
	beforeText := m.buf.String()
	beforeCur := m.buf.Cursor()

	m.buf.InsertText(s)

	if !m.buf.CanUndo() {
		t.Fatalf("expected CanUndo after InsertText(%q)", s)
	}
	// Verify non-empty insert actually grew rune length by len([]rune(s)).
	if got, want := m.buf.Len(), len([]rune(beforeText))+len([]rune(s)); got != want {
		t.Fatalf("Len() after InsertText = %d, want %d", got, want)
	}
	if m.buf.Cursor() != beforeCur+len([]rune(s)) {
		t.Fatalf("Cursor() after InsertText = %d, want %d", m.buf.Cursor(), beforeCur+len([]rune(s)))
	}
}

func (m *bufferMachine) PureMotion(t *rapid.T) {
	before := m.buf.String()
	op := rapid.SampledFrom([]string{"start", "end", "left", "right", "word-left", "word-right"}).Draw(t, "motion")
	m.buf.ApplyReadline(op)
	if m.buf.String() != before {
		t.Fatalf("pure readline motion %q mutated text: %q -> %q", op, before, m.buf.String())
	}
}

func (m *bufferMachine) VimPureMotion(t *rapid.T) {
	before := m.buf.String()
	key := rapid.SampledFrom([]string{"h", "l", "0", "^", "$", "w", "b", "e"}).Draw(t, "vimMotion")
	count := rapid.IntRange(1, 12).Draw(t, "count")
	m.buf.HandleVimMotion(key, count)
	if m.buf.String() != before {
		t.Fatalf("pure vim motion %q (count=%d) mutated text: %q -> %q", key, count, before, m.buf.String())
	}
}

func (m *bufferMachine) ReadlineEditAndCheckUndo(t *rapid.T) {
	beforeText := m.buf.String()
	beforeCur := m.buf.Cursor()
	op := rapid.SampledFrom([]string{
		"backspace", "delete", "kill-word", "kill-next", "kill-start", "kill-end", "yank", "transpose",
	}).Draw(t, "editOp")

	m.buf.ApplyReadline(op)
	afterText := m.buf.String()

	// If text changed, Undo must restore exact prior text and cursor!
	if afterText != beforeText {
		if !m.buf.Undo() {
			t.Fatalf("Undo returned false after mutating op %q (%q -> %q)", op, beforeText, afterText)
		}
		if m.buf.String() != beforeText || m.buf.Cursor() != beforeCur {
			t.Fatalf("Undo after %q gave (%q, cur=%d), want (%q, cur=%d)",
				op, m.buf.String(), m.buf.Cursor(), beforeText, beforeCur)
		}
		// Re-apply so the state machine keeps exploring mutated states.
		m.buf.ApplyReadline(op)
	}
}

func (m *bufferMachine) ConfigureWrap(t *rapid.T) {
	if rapid.Bool().Draw(t, "unwrapped") {
		m.buf.SetWrapWidth(0)
	} else {
		m.buf.SetWrapWidth(rapid.IntRange(1, 32).Draw(t, "wrapWidth"))
	}
	if rapid.Bool().Draw(t, "inputMode") {
		m.buf.SetWrapMode(WrapInput)
	} else {
		m.buf.SetWrapMode(WrapCells)
	}
	m.buf.SetVisualLines(rapid.Bool().Draw(t, "visualLines"))
}

func (m *bufferMachine) SetOrClear(t *rapid.T) {
	if rapid.Bool().Draw(t, "doClear") {
		m.buf.Clear()
	} else {
		s := rapid.StringOf(rapid.RuneFrom([]rune("hello world 🚀\n"))).Draw(t, "set")
		m.buf.Set(s)
	}
}

func (m *bufferMachine) Undo(t *rapid.T) {
	m.buf.Undo()
}

func (m *bufferMachine) Check(t *rapid.T) {
	s := m.buf.String()
	if !utf8.ValidString(s) {
		t.Fatalf("invalid UTF-8 in buffer: %q", s)
	}
	runes := []rune(s)
	if m.buf.Len() != len(runes) {
		t.Fatalf("Len()=%d != rune count %d", m.buf.Len(), len(runes))
	}
	if m.buf.Cursor() < 0 || m.buf.Cursor() > m.buf.Len() {
		t.Fatalf("Cursor()=%d out of bounds [0, %d]", m.buf.Cursor(), m.buf.Len())
	}
}

func TestBufferStateMachineRapid(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		m := &bufferMachine{}
		m.init(t)
		t.Repeat(rapid.StateMachineActions(m))
	})
}
