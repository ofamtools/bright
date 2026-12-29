package tasks

import (
	"sort"
	"strings"
	"unicode"

	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-edit/modal"
)

const (
	cutRegister  = '-' // where o-edit keeps what was cut
	maxEditMarks = 64
)

// inlineText is the text of the task that is edited in the outline, kept by o-edit. The keys
// work on the lines that people see, and on words that go on over a line end. Places are
// counted in characters.
type inlineText struct {
	editor *modal.Editor
	marks  []editMark
	wrap   int  // the width of the text on the screen, 0 before the first frame
	whole  bool // the line keys go by whole lines, not by the lines on the screen
}

// editMark is where one undo goes back to: the revision of the text, and the caret in it.
type editMark struct{ revision, caret int }

func newInlineText() *inlineText {
	t := &inlineText{editor: modal.New("", modal.Options{})}
	t.editor.Press(modal.Key{Name: "i"})
	return t
}

// text is without the line end that o-edit keeps after the last line.
func (t *inlineText) text() string   { return strings.TrimSuffix(t.editor.Text(), "\n") }
func (t *inlineText) runes() []rune  { return []rune(t.text()) }
func (t *inlineText) size() int      { return len(t.runes()) }
func (t *inlineText) wrapWidth() int { return t.wrap }

func (t *inlineText) caret() int {
	return len([]rune(t.text()[:t.editor.Offset(t.editor.Cursor())]))
}

func (t *inlineText) moveTo(at int) {
	text := t.runes()
	t.editor.Go(t.editor.At(len(string(text[:max(0, min(at, len(text)))]))))
}

func (t *inlineText) setWrap(width int, visualLines bool) {
	t.wrap = max(0, width)
	t.setVisualLines(visualLines)
}

func (t *inlineText) setVisualLines(on bool) { t.whole = !on }

// step ends the undo step of o-edit, so that the next change begins one of its own.
func (t *inlineText) step() {
	at := t.caret()
	t.editor.Press(modal.Key{Name: "esc"})
	t.editor.Press(modal.Key{Name: "i"})
	t.moveTo(at)
}

// mark makes this the place that undo comes back to. What is typed after a change belongs to it.
func (t *inlineText) mark() {
	t.step()
	t.marks = append(t.marks, editMark{revision: t.editor.Revision(), caret: t.caret()})
	t.marks = t.marks[max(0, len(t.marks)-maxEditMarks):]
}

func (t *inlineText) undo() {
	last := len(t.marks) - 1
	if last < 0 {
		return
	}
	to := t.marks[last]
	t.marks = t.marks[:last]
	for t.editor.Revision() != to.revision && t.editor.Undo() {
	}
	t.step()
	t.moveTo(to.caret)
}

// put replaces the characters from a up to b, and leaves the caret behind the new ones.
func (t *inlineText) put(a, b int, text string) {
	old := t.runes()
	start := len(string(old[:a]))
	t.editor.Edit(modal.Edit{Start: start, End: start + len(string(old[a:b])), Text: text})
	t.moveTo(a + len([]rune(text)))
}

// set loads another text.
func (t *inlineText) set(text string) {
	size := t.size()
	if size > 0 {
		t.mark()
	}
	t.put(0, size, text)
}

func (t *inlineText) typeRune(r rune) { t.put(t.caret(), t.caret(), string(r)) }

// replace puts text in place of the back characters before the caret, as one undo.
func (t *inlineText) replace(back int, text string) {
	at := t.caret()
	back = max(0, min(back, at))
	if back == 0 && text == "" {
		return
	}
	t.mark()
	t.put(at-back, at, text)
}

func (t *inlineText) remove(a, b int) {
	if a < b {
		t.mark()
		t.put(a, b, "")
	}
}

func (t *inlineText) cut(a, b int) {
	if a < b {
		gone := string(t.runes()[a:b])
		t.remove(a, b)
		t.editor.Put(cutRegister, gone)
	}
}

// readline does the line editing operation with this name.
func (t *inlineText) readline(op string) {
	at, size := t.caret(), t.size()
	switch op {
	case "start":
		start, _, _ := t.line()
		t.moveTo(start)
	case "end":
		start, end, next := t.line()
		if end == next && next < size && end > start { // the line goes on below: stay on this one
			end--
		}
		t.moveTo(end)
	case "left", "right":
		t.editor.Readline(op)
	case "word-left":
		t.moveTo(t.wordBefore())
	case "word-right":
		t.moveTo(t.wordAfter())
	case "backspace":
		t.remove(max(0, at-1), at)
	case "delete":
		t.remove(at, min(size, at+1))
	case "kill-word":
		t.cut(t.wordBefore(), at)
	case "kill-next":
		t.cut(at, t.wordAfter())
	case "kill-start":
		start, _, _ := t.line()
		t.cut(start, at)
	case "kill-end":
		_, end, next := t.line()
		if at >= end {
			end = next
		}
		t.cut(at, end)
	case "yank":
		t.replace(0, t.editor.Clip(cutRegister))
	case "newline":
		t.replace(0, "\n")
	case "transpose":
		if size >= 2 && at > 0 {
			second := min(at, size-1)
			two := t.runes()[second-1 : second+1]
			t.mark()
			t.put(second-1, second+1, string([]rune{two[1], two[0]}))
		}
	case "undo":
		t.undo()
	}
}

// line is the line on the screen with the caret: its start, its end, and the start of the next
// one. The end and the next start are the same where the line only wraps.
func (t *inlineText) line() (start, end, next int) {
	text, at, width := t.runes(), t.caret(), t.wrap
	if t.whole {
		width = 0
	}
	row := func(caret int) int {
		if width == 0 {
			return strings.Count(string(text[:caret]), "\n")
		}
		_, row, _ := render.WrapCells(string(text), caret, width)
		return row
	}
	here := row(at)
	start = sort.Search(at, func(i int) bool { return row(i) >= here })
	next = at + sort.Search(len(text)+1-at, func(i int) bool { return row(at+i) > here })
	if next > len(text) {
		return start, len(text), len(text)
	}
	end = next
	if text[end-1] == '\n' {
		end--
		if end > start && text[end-1] == '\r' {
			end--
		}
	}
	return start, end, next
}

func inWord(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' }

func (t *inlineText) wordBefore() int {
	text, i := t.runes(), t.caret()-1
	for i > 0 && !inWord(text[i]) {
		i--
	}
	for i > 0 && inWord(text[i-1]) {
		i--
	}
	return max(0, i)
}

func (t *inlineText) wordAfter() int {
	text, i := t.runes(), t.caret()
	for i < len(text) && !inWord(text[i]) {
		i++
	}
	for i < len(text) && inWord(text[i]) {
		i++
	}
	return i
}
