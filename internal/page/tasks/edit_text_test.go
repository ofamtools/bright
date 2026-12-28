package tasks

import (
	"fmt"
	"math/rand"
	"testing"

	"bright/internal/textedit"
)

// The keys of the inline edit are those that every other text field has: whatever people do,
// the text and the caret are the same as in a textedit.Buffer.
func TestInlineTextKeepsTheKeysOfTheOtherTextFields(t *testing.T) {
	ops := []string{"start", "end", "left", "right", "word-left", "word-right", "backspace", "delete", "kill-word", "kill-next",
		"kill-start", "kill-end", "yank", "undo", "newline", "transpose", "previous", "next", "tab"}
	texts := []string{"", "one", "a long line of words that has to wrap more than once\nand 日本語 a second\n\n", "\n", "x_1, y-2\r\nend", "averyveryverylongwordwithoutspaces tail "}
	for seed := range int64(300) {
		rng := rand.New(rand.NewSource(seed))
		got, want := newInlineText(), textedit.New("")
		var done []string
		do := func(name string, a, b func()) {
			a()
			b()
			done = append(done, name)
			if got.text() != want.String() || got.caret() != want.Cursor() || got.size() != want.Len() {
				t.Fatalf("seed %d after %q:\n got %q at %d\nwant %q at %d", seed, done, got.text(), got.caret(), want.String(), want.Cursor())
			}
		}
		width := rng.Intn(30)
		for range 120 {
			switch n := rng.Intn(20); {
			case n == 0:
				text := texts[rng.Intn(len(texts))]
				do("set "+text, func() { got.set(text) }, func() { want.Set(text) })
			case n == 1:
				at := rng.Intn(90) - 5
				do(fmt.Sprint("caret ", at), func() { got.moveTo(at) }, func() { want.SetCursor(at) })
			case n == 2:
				back, text := rng.Intn(5)-1, []string{"", "xy", "p\nq"}[rng.Intn(3)]
				do(fmt.Sprint("replace ", back, text), func() { got.replace(back, text) }, func() { want.ReplaceBeforeCaret(back, text) })
			case n == 3:
				visual := rng.Intn(3) > 0
				do(fmt.Sprint("wrap ", width, visual), func() { got.setWrap(width, visual) }, func() { want.SetWrapWidth(width); want.SetVisualLines(visual) })
			case n < 9:
				r := []rune("ab 語_\t")[rng.Intn(6)]
				do("type "+string(r), func() { got.typeRune(r) }, func() { want.TypeRune(r) })
			default:
				op := ops[rng.Intn(len(ops))]
				do(op, func() { got.readline(op) }, func() { want.ApplyReadline(op) })
			}
		}
	}
}
