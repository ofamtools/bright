package render_test

import (
	"testing"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-edit/textedit"
	"pgregory.net/rapid"
)

func TestVisualLineSingleParagraphNoNewlines(t *testing.T) {
	// Wrapped at width 20 by WrapCells:
	// Line 0: "alpha beta gamma "     [0, 17)  (width 17; "delta" len 5 -> 22 > 20)
	// Line 1: "delta epsilon zeta "   [17, 36) (width 19; "eta" len 3 -> 22 > 20)
	// Line 2: "eta theta iota"        [36, 50) (width 14)
	const text = "alpha beta gamma delta epsilon zeta eta theta iota"
	lines, _, _ := render.WrapCells(text, 0, 20)
	if len(lines) != 3 || lines[0] != "alpha beta gamma " || lines[1] != "delta epsilon zeta " || lines[2] != "eta theta iota" {
		t.Fatalf("unexpected render.WrapCells layout: %q", lines)
	}

	t.Run("first visual line", func(t *testing.T) {
		b := textedit.New(text)
		b.SetWrapWidth(20)
		b.SetCursor(8) // inside "beta" on line 0

		// Ctrl+A -> start of line 0 (index 0)
		b.HandleReadline(keymap.Key{Name: "ctrl+a"})
		if b.Cursor() != 0 {
			t.Fatalf("line 0 ctrl+a cursor=%d want 0", b.Cursor())
		}

		// Ctrl+E -> end of line 0, staying on visual row 0
		b.HandleReadline(keymap.Key{Name: "ctrl+e"})
		if b.Cursor() != 16 {
			t.Fatalf("line 0 ctrl+e cursor=%d want 16", b.Cursor())
		}
		_, row, _ := render.WrapCells(b.String(), b.Cursor(), 20)
		if row != 0 {
			t.Fatalf("line 0 ctrl+e jumped to visual row %d, want 0", row)
		}

		// Ctrl+U from middle of line 0 kills only up to start of line 0
		b.SetCursor(6) // "alpha |beta gamma ..."
		b.HandleReadline(keymap.Key{Name: "ctrl+u"})
		if got, want := b.String(), "beta gamma delta epsilon zeta eta theta iota"; got != want || b.Cursor() != 0 {
			t.Fatalf("line 0 ctrl+u got (%q, cur=%d), want (%q, 0)", got, b.Cursor(), want)
		}
		// Undo restores exact text and cursor
		b.HandleReadline(keymap.Key{Name: "ctrl+_"})
		if b.String() != text || b.Cursor() != 6 {
			t.Fatalf("undo after line 0 ctrl+u got (%q, cur=%d)", b.String(), b.Cursor())
		}

		// Ctrl+K from cursor 6 kills rest of visual line 0 ("beta gamma ")
		b.HandleReadline(keymap.Key{Name: "ctrl+k"})
		if got, want := b.String(), "alpha delta epsilon zeta eta theta iota"; got != want || b.Cursor() != 6 {
			t.Fatalf("line 0 ctrl+k got (%q, cur=%d), want (%q, 6)", got, b.Cursor(), want)
		}
		// Ctrl+Y yanks killed segment right back
		b.HandleReadline(keymap.Key{Name: "ctrl+y"})
		if b.String() != text {
			t.Fatalf("yank after line 0 ctrl+k got %q, want %q", b.String(), text)
		}
	})

	t.Run("middle visual line", func(t *testing.T) {
		b := textedit.New(text)
		b.SetWrapWidth(20)
		b.SetCursor(25) // inside "epsilon" on line 1 [17, 36)

		// Ctrl+A -> start of line 1 (index 17, before "delta")
		b.HandleReadline(keymap.Key{Name: "ctrl+a"})
		if b.Cursor() != 17 {
			t.Fatalf("line 1 ctrl+a cursor=%d want 17", b.Cursor())
		}
		_, rowA, colA := render.WrapCells(b.String(), b.Cursor(), 20)
		if rowA != 1 || colA != 0 {
			t.Fatalf("line 1 ctrl+a rendered at (row=%d, col=%d), want (1, 0)", rowA, colA)
		}

		// Ctrl+U at column 0 of line 1 is a no-op (never wipes line 0!)
		b.HandleReadline(keymap.Key{Name: "ctrl+u"})
		if b.String() != text || b.Cursor() != 17 {
			t.Fatalf("ctrl+u at start of middle visual line mutated buffer: (%q, cur=%d)", b.String(), b.Cursor())
		}

		// Ctrl+E -> end of line 1, staying on visual row 1
		b.HandleReadline(keymap.Key{Name: "ctrl+e"})
		if b.Cursor() != 35 {
			t.Fatalf("line 1 ctrl+e cursor=%d want 35", b.Cursor())
		}
		_, rowE, _ := render.WrapCells(b.String(), b.Cursor(), 20)
		if rowE != 1 {
			t.Fatalf("line 1 ctrl+e jumped to visual row %d, want 1", rowE)
		}

		// Ctrl+U from middle of line 1 (cursor 23: "delta |epsilon zeta ") kills only "delta "
		b.SetCursor(23)
		b.HandleReadline(keymap.Key{Name: "ctrl+u"})
		if got, want := b.String(), "alpha beta gamma epsilon zeta eta theta iota"; got != want || b.Cursor() != 17 {
			t.Fatalf("line 1 ctrl+u got (%q, cur=%d), want (%q, 17)", got, b.Cursor(), want)
		}
		// Yank restores "delta "
		b.HandleReadline(keymap.Key{Name: "ctrl+y"})
		if b.String() != text || b.Cursor() != 23 {
			t.Fatalf("yank after line 1 ctrl+u got (%q, cur=%d)", b.String(), b.Cursor())
		}

		// Ctrl+K from start of line 1 kills the entire middle visual line ("delta epsilon zeta ")
		b.SetCursor(17)
		b.HandleReadline(keymap.Key{Name: "ctrl+k"})
		if got, want := b.String(), "alpha beta gamma eta theta iota"; got != want || b.Cursor() != 17 {
			t.Fatalf("line 1 ctrl+k got (%q, cur=%d), want (%q, 17)", got, b.Cursor(), want)
		}
		// Undo restores exact state
		b.HandleReadline(keymap.Key{Name: "ctrl+_"})
		if b.String() != text || b.Cursor() != 17 {
			t.Fatalf("undo after line 1 ctrl+k got (%q, cur=%d)", b.String(), b.Cursor())
		}
	})

	t.Run("last visual line", func(t *testing.T) {
		b := textedit.New(text)
		b.SetWrapWidth(20)
		// Cursor starts at EOF (50), on line 2 [36, 50)

		// Ctrl+A -> start of line 2 (index 36, before "eta")
		b.HandleReadline(keymap.Key{Name: "ctrl+a"})
		if b.Cursor() != 36 {
			t.Fatalf("line 2 ctrl+a cursor=%d want 36", b.Cursor())
		}
		_, rowA, colA := render.WrapCells(b.String(), b.Cursor(), 20)
		if rowA != 2 || colA != 0 {
			t.Fatalf("line 2 ctrl+a rendered at (row=%d, col=%d), want (2, 0)", rowA, colA)
		}

		// Ctrl+E -> EOF (50)
		b.HandleReadline(keymap.Key{Name: "ctrl+e"})
		if b.Cursor() != 50 {
			t.Fatalf("line 2 ctrl+e cursor=%d want 50", b.Cursor())
		}

		// Ctrl+U from EOF kills ONLY last visual line ("eta theta iota"), NOT the whole prompt!
		b.HandleReadline(keymap.Key{Name: "ctrl+u"})
		if got, want := b.String(), "alpha beta gamma delta epsilon zeta "; got != want || b.Cursor() != 36 {
			t.Fatalf("line 2 ctrl+u got (%q, cur=%d), want (%q, 36)", got, b.Cursor(), want)
		}
		// Ctrl+Y restores last visual line
		b.HandleReadline(keymap.Key{Name: "ctrl+y"})
		if b.String() != text || b.Cursor() != 50 {
			t.Fatalf("yank after line 2 ctrl+u got (%q, cur=%d)", b.String(), b.Cursor())
		}

		// Ctrl+K from middle of line 2 (cursor 40: "eta |theta iota")
		b.SetCursor(40)
		b.HandleReadline(keymap.Key{Name: "ctrl+k"})
		if got, want := b.String(), "alpha beta gamma delta epsilon zeta eta "; got != want || b.Cursor() != 40 {
			t.Fatalf("line 2 ctrl+k got (%q, cur=%d), want (%q, 40)", got, b.Cursor(), want)
		}
	})
}

func TestLogicalLinesWithNewlinesUnwrappedAndWrapped(t *testing.T) {
	const multi = "first line\nsecond line here\nthird line"

	t.Run("unwrapped wrapWidth=0 never wipes whole multi-line prompt", func(t *testing.T) {
		b := textedit.New(multi)
		if b.WrapWidth() != 0 {
			t.Fatalf("default WrapWidth=%d want 0", b.WrapWidth())
		}

		// Cursor at end of line 3 -> Ctrl+U kills only "third line"
		b.HandleReadline(keymap.Key{Name: "ctrl+u"})
		if got, want := b.String(), "first line\nsecond line here\n"; got != want {
			t.Fatalf("unwrapped ctrl+u got %q want %q", got, want)
		}
		// Second Ctrl+U at column 0 after '\n' is a safe no-op
		b.HandleReadline(keymap.Key{Name: "ctrl+u"})
		if got, want := b.String(), "first line\nsecond line here\n"; got != want {
			t.Fatalf("second ctrl+u at col 0 mutated buffer to %q", got)
		}
		// Yank still restores "third line" (killRing wasn't clobbered by no-op)
		b.HandleReadline(keymap.Key{Name: "ctrl+y"})
		if b.String() != multi {
			t.Fatalf("yank after no-op ctrl+u got %q want %q", b.String(), multi)
		}

		// Move to middle of line 2 (index 18: "second |line here")
		b.SetCursor(18)
		b.HandleReadline(keymap.Key{Name: "ctrl+a"})
		if b.Cursor() != 11 {
			t.Fatalf("line 2 ctrl+a cursor=%d want 11", b.Cursor())
		}
		b.HandleReadline(keymap.Key{Name: "ctrl+e"})
		if b.Cursor() != 27 {
			t.Fatalf("line 2 ctrl+e cursor=%d want 27", b.Cursor())
		}

		// Ctrl+K from middle of line 2 kills up to '\n', preserving '\n' and line 3
		b.SetCursor(18)
		b.HandleReadline(keymap.Key{Name: "ctrl+k"})
		if got, want := b.String(), "first line\nsecond \nthird line"; got != want || b.Cursor() != 18 {
			t.Fatalf("line 2 ctrl+k got (%q, cur=%d), want (%q, 18)", got, b.Cursor(), want)
		}
		// Second Ctrl+K right before '\n' kills the '\n' to join line 3
		b.HandleReadline(keymap.Key{Name: "ctrl+k"})
		if got, want := b.String(), "first line\nsecond third line"; got != want || b.Cursor() != 18 {
			t.Fatalf("second ctrl+k at newline got (%q, cur=%d), want (%q, 18)", got, b.Cursor(), want)
		}
	})

	t.Run("wrapped multi-line mixes hard newlines and soft wraps", func(t *testing.T) {
		b := textedit.New(multi)
		b.SetWrapWidth(12)
		// Visual lines at width 12:
		// 0: "first line"    [0, 10)  (hard '\n' at 10)
		// 1: "second line "  [11, 23) (soft wrap)
		// 2: "here"          [23, 27) (hard '\n' at 27)
		// 3: "third line"    [28, 38) (EOF)
		b.SetCursor(25) // "he|re" on visual line 2
		b.HandleReadline(keymap.Key{Name: "ctrl+a"})
		if b.Cursor() != 23 {
			t.Fatalf("wrapped line 2 ctrl+a cursor=%d want 23", b.Cursor())
		}
		b.HandleReadline(keymap.Key{Name: "ctrl+e"})
		if b.Cursor() != 27 {
			t.Fatalf("wrapped line 2 ctrl+e cursor=%d want 27", b.Cursor())
		}
		b.HandleReadline(keymap.Key{Name: "ctrl+u"})
		if got, want := b.String(), "first line\nsecond line \nthird line"; got != want || b.Cursor() != 23 {
			t.Fatalf("wrapped line 2 ctrl+u got (%q, cur=%d), want (%q, 23)", got, b.Cursor(), want)
		}
	})
}

func TestVisualLinesOptOut(t *testing.T) {
	const text = "alpha beta gamma delta epsilon"
	b := textedit.New(text)
	b.SetWrapWidth(12)
	if !b.VisualLines() {
		t.Fatalf("VisualLines should default to true")
	}

	// Opt-out disables visual wrapping and restores logical-line behavior
	b.SetVisualLines(false)
	if b.VisualLines() {
		t.Fatalf("VisualLines should be false after SetVisualLines(false)")
	}
	b.HandleReadline(keymap.Key{Name: "ctrl+a"})
	if b.Cursor() != 0 {
		t.Fatalf("with visual lines disabled, ctrl+a cursor=%d want 0", b.Cursor())
	}
	b.HandleReadline(keymap.Key{Name: "ctrl+e"})
	if b.Cursor() != len([]rune(text)) {
		t.Fatalf("with visual lines disabled, ctrl+e cursor=%d want %d", b.Cursor(), len([]rune(text)))
	}
	b.HandleReadline(keymap.Key{Name: "ctrl+u"})
	if b.String() != "" || b.Cursor() != 0 {
		t.Fatalf("with visual lines disabled on single-paragraph text, ctrl+u got (%q, cur=%d)", b.String(), b.Cursor())
	}
}

func TestWideRunesEmojiCJKAndTrailingSpaces(t *testing.T) {
	t.Run("CJK and emoji cell width", func(t *testing.T) {
		// Each CJK / emoji rune takes 2 cells. At width 8:
		// Row 0: "日本語テ" (4 runes = 8 cells) [0, 4)
		// Row 1: "スト🚀!" (2+2+2+1 = 7 cells)  [4, 8)
		const text = "日本語テスト🚀!"
		lines, _, _ := render.WrapCells(text, 0, 8)
		if len(lines) != 2 || lines[0] != "日本語テ" || lines[1] != "スト🚀!" {
			t.Fatalf("unexpected WrapCells for CJK/emoji: %q", lines)
		}

		b := textedit.New(text)
		b.SetWrapWidth(8)

		// Cursor at end (8) -> Ctrl+A lands at rune 4 ('ス')
		b.HandleReadline(keymap.Key{Name: "ctrl+a"})
		if b.Cursor() != 4 {
			t.Fatalf("CJK row 1 ctrl+a cursor=%d want 4", b.Cursor())
		}
		// Ctrl+E -> rune 8
		b.HandleReadline(keymap.Key{Name: "ctrl+e"})
		if b.Cursor() != 8 {
			t.Fatalf("CJK row 1 ctrl+e cursor=%d want 8", b.Cursor())
		}
		// Ctrl+U kills only row 1 ("スト🚀!")
		b.HandleReadline(keymap.Key{Name: "ctrl+u"})
		if got, want := b.String(), "日本語テ"; got != want || b.Cursor() != 4 {
			t.Fatalf("CJK row 1 ctrl+u got (%q, cur=%d), want (%q, 4)", got, b.Cursor(), want)
		}
		// Undo restores full string
		b.HandleReadline(keymap.Key{Name: "ctrl+_"})
		if b.String() != text || b.Cursor() != 8 {
			t.Fatalf("CJK undo got (%q, cur=%d)", b.String(), b.Cursor())
		}

		// Row 0: Ctrl+E stays on row 0 (rune 3, 'テ'), Ctrl+K from rune 1 kills "本語テ"
		b.SetCursor(1)
		b.HandleReadline(keymap.Key{Name: "ctrl+e"})
		if b.Cursor() != 3 {
			t.Fatalf("CJK row 0 ctrl+e cursor=%d want 3", b.Cursor())
		}
		_, row, _ := render.WrapCells(b.String(), b.Cursor(), 8)
		if row != 0 {
			t.Fatalf("CJK row 0 ctrl+e jumped to row %d", row)
		}
		b.SetCursor(1)
		b.HandleReadline(keymap.Key{Name: "ctrl+k"})
		if got, want := b.String(), "日スト🚀!"; got != want || b.Cursor() != 1 {
			t.Fatalf("CJK row 0 ctrl+k got (%q, cur=%d), want (%q, 1)", got, b.Cursor(), want)
		}
	})

	t.Run("trailing spaces before soft wrap", func(t *testing.T) {
		// Width 10: Row 0 = "hello   " [0, 8), Row 1 = "world" [8, 13)
		const text = "hello   world"
		b := textedit.New(text)
		b.SetWrapWidth(10)
		b.SetCursor(2)
		b.HandleReadline(keymap.Key{Name: "ctrl+e"})
		if b.Cursor() != 7 {
			t.Fatalf("trailing spaces ctrl+e cursor=%d want 7", b.Cursor())
		}
		_, row, _ := render.WrapCells(b.String(), b.Cursor(), 10)
		if row != 0 {
			t.Fatalf("trailing spaces ctrl+e landed on row %d want 0", row)
		}
	})

	t.Run("textedit.WrapInput fixed rune wrap mode", func(t *testing.T) {
		// Width 6 in textedit.WrapInput mode:
		// Row 0: "hello " [0, 6)
		// Row 1: "world!" [6, 12)
		// Row 2: "123"    [12, 15)
		const text = "hello world!123"
		b := textedit.New(text)
		b.SetWrapMode(textedit.WrapInput)
		b.SetWrapWidth(6)
		if b.WrapMode() != textedit.WrapInput {
			t.Fatalf("textedit.WrapMode=%v want textedit.WrapInput", b.WrapMode())
		}

		b.SetCursor(9) // on Row 1 ("wor|ld!")
		b.HandleReadline(keymap.Key{Name: "ctrl+a"})
		if b.Cursor() != 6 {
			t.Fatalf("textedit.WrapInput row 1 ctrl+a cursor=%d want 6", b.Cursor())
		}
		b.HandleReadline(keymap.Key{Name: "ctrl+e"})
		if b.Cursor() != 11 {
			t.Fatalf("textedit.WrapInput row 1 ctrl+e cursor=%d want 11", b.Cursor())
		}
		b.SetCursor(9)
		b.HandleReadline(keymap.Key{Name: "ctrl+u"})
		if got, want := b.String(), "hello ld!123"; got != want || b.Cursor() != 6 {
			t.Fatalf("textedit.WrapInput row 1 ctrl+u got (%q, cur=%d), want (%q, 6)", got, b.Cursor(), want)
		}
	})

	t.Run("previous and next remain unhandled by Buffer", func(t *testing.T) {
		b := textedit.New("alpha\nbeta")
		b.SetWrapWidth(4)
		if b.ApplyReadline("previous") {
			t.Fatalf("ApplyReadline(previous) must return false so callers handle history/navigation")
		}
		if b.ApplyReadline("next") {
			t.Fatalf("ApplyReadline(next) must return false so callers handle history/navigation")
		}
	})
}

func TestVisualLineMatchesRenderWrapCellsRapid(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		text := rapid.StringOfN(rapid.RuneFrom([]rune("abc def\n\r\tXYZ-123 🚀日本語")), 0, 80, -1).Draw(t, "text")
		width := rapid.IntRange(1, 24).Draw(t, "width")
		runes := []rune(text)
		cur := rapid.IntRange(0, len(runes)).Draw(t, "cursor")

		_, rowBefore, _ := render.WrapCells(text, cur, width)

		// Ctrl+A (start) must keep cursor on exact same visual row at col 0.
		b := textedit.New(text)
		b.SetWrapWidth(width)
		b.SetCursor(cur)
		b.ApplyReadline("start")
		_, rowA, colA := render.WrapCells(b.String(), b.Cursor(), width)
		if rowA != rowBefore || colA != 0 {
			t.Fatalf("start on %q (w=%d, cur=%d -> %d): row=%d col=%d, want row=%d col=0",
				text, width, cur, b.Cursor(), rowA, colA, rowBefore)
		}

		// Ctrl+E (end) must keep cursor on exact same visual row.
		b.SetCursor(cur)
		b.ApplyReadline("end")
		_, rowE, _ := render.WrapCells(b.String(), b.Cursor(), width)
		if rowE != rowBefore {
			t.Fatalf("end on %q (w=%d, cur=%d -> %d): row=%d, want row=%d",
				text, width, cur, b.Cursor(), rowE, rowBefore)
		}

		// Round-trip: end then start stays on same row at col 0.
		b.ApplyReadline("start")
		_, rowEA, colEA := render.WrapCells(b.String(), b.Cursor(), width)
		if rowEA != rowBefore || colEA != 0 {
			t.Fatalf("end->start on %q (w=%d, cur=%d -> %d): row=%d col=%d, want row=%d col=0",
				text, width, cur, b.Cursor(), rowEA, colEA, rowBefore)
		}

		// Ctrl+U (kill-start) must never delete before lineStart, and Undo restores exact state.
		b.SetCursor(cur)
		b.ApplyReadline("start")
		lineStart := b.Cursor()
		b.SetCursor(cur)
		b.ApplyReadline("kill-start")
		if b.Cursor() != lineStart {
			t.Fatalf("kill-start cursor=%d want lineStart=%d", b.Cursor(), lineStart)
		}
		if cur == lineStart && b.String() != text {
			t.Fatalf("kill-start at col 0 mutated text: %q -> %q", text, b.String())
		}
		if b.String() != text {
			if !b.Undo() || b.String() != text || b.Cursor() != cur {
				t.Fatalf("undo after kill-start failed: got (%q, cur=%d) want (%q, cur=%d)",
					b.String(), b.Cursor(), text, cur)
			}
		}

		// Ctrl+K (kill-end) undo restores exact state.
		b.SetCursor(cur)
		b.ApplyReadline("kill-end")
		if b.String() != text {
			if !b.Undo() || b.String() != text || b.Cursor() != cur {
				t.Fatalf("undo after kill-end failed: got (%q, cur=%d) want (%q, cur=%d)",
					b.String(), b.Cursor(), text, cur)
			}
		}
	})
}
