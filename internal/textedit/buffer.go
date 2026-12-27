package textedit

import (
	_ "embed"
	"encoding/json"
	"sync"
	"unicode"
)

type undoSnap struct {
	runes  []rune
	cursor int
}

// Buffer is a strictly encapsulated text editor supporting full
// GNU Readline bindings in insert/input modes, Vim motions in normal mode,
// and an undo stack so accidental deletions are always recoverable.
// Zero exported fields.
type Buffer struct {
	runes          []rune
	cursor         int
	killRing       string
	undoStack      []undoSnap
	wrapWidth      int
	wrapMode       WrapMode
	visualLinesOff bool
}

// New creates a Buffer initialized with text and cursor at the end.
func New(initial string) *Buffer {
	r := []rune(initial)
	return &Buffer{
		runes:  r,
		cursor: len(r),
	}
}

// String returns the current text content.
func (b *Buffer) String() string {
	return string(b.runes)
}

// Len returns the number of runes in the buffer.
func (b *Buffer) Len() int {
	return len(b.runes)
}

// Cursor returns the current rune cursor position (0..Len()).
func (b *Buffer) Cursor() int {
	return b.cursor
}

// SetCursor moves the cursor to rune index pos, clamped to [0, Len()].
func (b *Buffer) SetCursor(pos int) {
	if pos < 0 {
		pos = 0
	}
	if pos > len(b.runes) {
		pos = len(b.runes)
	}
	b.cursor = pos
}

// SetWrapWidth records the rendered text width in columns for visual-line
// Readline operations. Values <= 0 disable visual wrapping (logical lines only).
func (b *Buffer) SetWrapWidth(w int) {
	if w < 0 {
		w = 0
	}
	b.wrapWidth = w
}

// WrapWidth returns the configured visual-line wrap width (0 means unwrapped).
func (b *Buffer) WrapWidth() int {
	return b.wrapWidth
}

// SetWrapMode selects how visual lines are wrapped when WrapWidth() > 0.
func (b *Buffer) SetWrapMode(mode WrapMode) {
	b.wrapMode = mode
}

// WrapMode returns the active visual-line wrap mode.
func (b *Buffer) WrapMode() WrapMode {
	return b.wrapMode
}

// SetVisualLines enables or disables visual-line scoping for Readline line
// operations (opt-out for ui.readline_visual_lines=false). When disabled,
// line operations fall back to newline-delimited logical lines.
func (b *Buffer) SetVisualLines(enabled bool) {
	b.visualLinesOff = !enabled
}

// VisualLines reports whether visual-line scoping is enabled (default true).
func (b *Buffer) VisualLines() bool {
	return !b.visualLinesOff
}

func (b *Buffer) currentLineSpan() lineSpan {
	if !b.visualLinesOff && b.wrapWidth > 0 {
		switch b.wrapMode {
		case WrapInput:
			return wrapInputLineAt(b.runes, b.cursor, b.wrapWidth)
		default:
			return wrapCellsLineAt(b.runes, b.cursor, b.wrapWidth)
		}
	}
	return logicalLineAt(b.runes, b.cursor)
}

// Set replaces the buffer content and places the cursor at the end.
func (b *Buffer) Set(s string) {
	if len(b.runes) > 0 {
		b.pushUndo()
	}
	b.runes = []rune(s)
	b.cursor = len(b.runes)
}

// Clear empties the buffer and resets the cursor to 0.
func (b *Buffer) Clear() {
	if len(b.runes) > 0 {
		b.pushUndo()
	}
	b.runes = nil
	b.cursor = 0
}

// InsertText inserts arbitrary text (including pasted text or newlines) at the cursor.
func (b *Buffer) InsertText(s string) {
	if s == "" {
		return
	}
	b.pushUndo()
	b.insertRunes([]rune(s))
}

// ReplaceBeforeCaret atomically replaces back runes immediately before the cursor with s,
// recording a single undo snapshot so prefix completions and register pastes undo cleanly.
func (b *Buffer) ReplaceBeforeCaret(back int, s string) {
	if back < 0 {
		back = 0
	}
	if back > b.cursor {
		back = b.cursor
	}
	if back == 0 && s == "" {
		return
	}
	b.pushUndo()
	if back > 0 {
		b.runes = append(b.runes[:b.cursor-back], b.runes[b.cursor:]...)
		b.cursor -= back
	}
	if s != "" {
		b.insertRunes([]rune(s))
	}
}

// TypeRune inserts one typed character. A run of typing shares one undo step.
func (b *Buffer) TypeRune(r rune) { b.insertRunes([]rune{r}) }

// CanUndo reports whether the buffer has a recorded undo snapshot.
func (b *Buffer) CanUndo() bool {
	return len(b.undoStack) > 0
}

// Undo restores the previous buffer state from the undo stack.
func (b *Buffer) Undo() bool {
	if len(b.undoStack) == 0 {
		return false
	}
	last := b.undoStack[len(b.undoStack)-1]
	b.undoStack = b.undoStack[:len(b.undoStack)-1]
	b.runes = last.runes
	b.cursor = last.cursor
	if b.cursor > len(b.runes) {
		b.cursor = len(b.runes)
	}
	return true
}

func (b *Buffer) pushUndo() {
	cp := make([]rune, len(b.runes))
	copy(cp, b.runes)
	b.undoStack = append(b.undoStack, undoSnap{runes: cp, cursor: b.cursor})
	if len(b.undoStack) > 64 {
		b.undoStack = b.undoStack[len(b.undoStack)-64:]
	}
}

// ClampNormal ensures cursor sits on a valid rune in Vim normal mode (0..Len-1).
func (b *Buffer) ClampNormal() {
	if len(b.runes) == 0 {
		b.cursor = 0
		return
	}
	if b.cursor >= len(b.runes) {
		b.cursor = len(b.runes) - 1
	}
	if b.cursor < 0 {
		b.cursor = 0
	}
}

//go:embed readline.json
var readlineJSON []byte

// defaultReadline is the operation of each key, for programs with no bindings of their own.
var defaultReadline = sync.OnceValue(func() map[string]string {
	ops := map[string]string{}
	if err := json.Unmarshal(readlineJSON, &ops); err != nil {
		panic("textedit: readline.json: " + err.Error())
	}
	return ops
})

// Key is a key as it was pressed: its name, such as ctrl+a, and the character that it types,
// or 0.
type Key interface {
	Pressed() (name string, char rune)
}

// HandleReadline is the standalone buffer entry point. Application input
// resolves live user bindings before calling ApplyReadline directly.
func (b *Buffer) HandleReadline(k Key) bool {
	name, char := k.Pressed()
	if op, ok := defaultReadline()[name]; ok {
		return b.ApplyReadline(op)
	}
	if char != 0 {
		b.insertRunes([]rune{char})
		return true
	}
	return false
}

// ApplyReadline applies a semantic editing operation to this buffer.
func (b *Buffer) ApplyReadline(op string) bool {
	switch op {
	case "start":
		line := b.currentLineSpan()
		b.cursor = line.Start
		return true
	case "end":
		line := b.currentLineSpan()
		if line.SoftEnd && line.End > line.Start {
			b.cursor = line.End - 1
		} else {
			b.cursor = line.End
		}
		return true
	case "left":
		if b.cursor > 0 {
			b.cursor--
		}
		return true
	case "right":
		if b.cursor < len(b.runes) {
			b.cursor++
		}
		return true
	case "word-left":
		b.cursor = b.prevWordPos(b.cursor)
		return true
	case "word-right":
		b.cursor = b.nextWordEndPos(b.cursor)
		return true
	case "backspace":
		if b.cursor > 0 {
			b.pushUndo()
			b.runes = append(b.runes[:b.cursor-1], b.runes[b.cursor:]...)
			b.cursor--
		}
		return true
	case "delete":
		if b.cursor < len(b.runes) {
			b.pushUndo()
			b.runes = append(b.runes[:b.cursor], b.runes[b.cursor+1:]...)
		}
		return true
	case "kill-word":
		if b.cursor > 0 {
			b.pushUndo()
			start := b.prevWordPos(b.cursor)
			b.killRing = string(b.runes[start:b.cursor])
			b.runes = append(b.runes[:start], b.runes[b.cursor:]...)
			b.cursor = start
		}
		return true
	case "kill-next":
		if b.cursor < len(b.runes) {
			b.pushUndo()
			end := b.nextWordEndPos(b.cursor)
			b.killRing = string(b.runes[b.cursor:end])
			b.runes = append(b.runes[:b.cursor], b.runes[end:]...)
		}
		return true
	case "kill-start":
		line := b.currentLineSpan()
		if b.cursor > line.Start {
			b.pushUndo()
			b.killRing = string(b.runes[line.Start:b.cursor])
			out := make([]rune, 0, len(b.runes)-(b.cursor-line.Start))
			out = append(out, b.runes[:line.Start]...)
			out = append(out, b.runes[b.cursor:]...)
			b.runes = out
			b.cursor = line.Start
		}
		return true
	case "kill-end":
		line := b.currentLineSpan()
		killTo := line.End
		if b.cursor >= killTo && !line.SoftEnd && line.NextStart > b.cursor {
			killTo = line.NextStart
		}
		if b.cursor < killTo {
			b.pushUndo()
			b.killRing = string(b.runes[b.cursor:killTo])
			out := make([]rune, 0, len(b.runes)-(killTo-b.cursor))
			out = append(out, b.runes[:b.cursor]...)
			out = append(out, b.runes[killTo:]...)
			b.runes = out
		}
		return true
	case "yank":
		if b.killRing != "" {
			b.pushUndo()
			b.insertRunes([]rune(b.killRing))
		}
		return true
	case "undo":
		b.Undo()
		return true
	case "newline":
		b.InsertText("\n")
		return true
	case "transpose":
		if len(b.runes) >= 2 && b.cursor > 0 {
			b.pushUndo()
			pos := b.cursor
			if pos == len(b.runes) {
				pos--
			}
			b.runes[pos-1], b.runes[pos] = b.runes[pos], b.runes[pos-1]
			if b.cursor < len(b.runes) {
				b.cursor++
			}
		}
		return true
	}

	return false
}

// HandleVimMotion executes horizontal Vim motions and single-key edits on the buffer
// when outside insert mode. Returns (consumed, enterInsert).
func (b *Buffer) HandleVimMotion(keyName string, count int) (bool, bool) {
	if count < 1 {
		count = 1
	}
	switch keyName {
	case "h", "left":
		b.cursor -= count
		if b.cursor < 0 {
			b.cursor = 0
		}
		return true, false
	case "l", "right":
		b.cursor += count
		b.ClampNormal()
		return true, false
	case "0":
		b.cursor = 0
		return true, false
	case "^":
		b.cursor = 0
		for b.cursor < len(b.runes) && unicode.IsSpace(b.runes[b.cursor]) {
			b.cursor++
		}
		b.ClampNormal()
		return true, false
	case "$":
		b.cursor = len(b.runes)
		b.ClampNormal()
		return true, false
	case "w":
		for i := 0; i < count; i++ {
			b.cursor = b.nextWordStartPos(b.cursor)
		}
		b.ClampNormal()
		return true, false
	case "b":
		for i := 0; i < count; i++ {
			b.cursor = b.prevWordPos(b.cursor)
		}
		return true, false
	case "e":
		for i := 0; i < count; i++ {
			b.cursor = b.vimWordEndPos(b.cursor)
		}
		b.ClampNormal()
		return true, false
	case "x":
		if b.cursor < len(b.runes) {
			b.pushUndo()
		}
		for i := 0; i < count && b.cursor < len(b.runes); i++ {
			b.killRing = string(b.runes[b.cursor : b.cursor+1])
			b.runes = append(b.runes[:b.cursor], b.runes[b.cursor+1:]...)
		}
		b.ClampNormal()
		return true, false
	case "D":
		if b.cursor < len(b.runes) {
			b.pushUndo()
			b.killRing = string(b.runes[b.cursor:])
			b.runes = b.runes[:b.cursor]
		}
		b.ClampNormal()
		return true, false
	case "C":
		if b.cursor < len(b.runes) {
			b.pushUndo()
			b.killRing = string(b.runes[b.cursor:])
			b.runes = b.runes[:b.cursor]
		}
		return true, true
	case "u":
		if b.Undo() {
			b.ClampNormal()
			return true, false
		}
		return false, false
	case "a":
		if b.cursor < len(b.runes) {
			b.cursor++
		}
		return true, true
	case "A":
		b.cursor = len(b.runes)
		return true, true
	case "I":
		b.cursor = 0
		for b.cursor < len(b.runes) && unicode.IsSpace(b.runes[b.cursor]) {
			b.cursor++
		}
		return true, true
	case "i":
		return true, true
	}
	return false, false
}

func (b *Buffer) insertRunes(ins []rune) {
	if b.cursor < 0 {
		b.cursor = 0
	}
	if b.cursor > len(b.runes) {
		b.cursor = len(b.runes)
	}
	out := make([]rune, 0, len(b.runes)+len(ins))
	out = append(out, b.runes[:b.cursor]...)
	out = append(out, ins...)
	out = append(out, b.runes[b.cursor:]...)
	b.runes = out
	b.cursor += len(ins)
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
}

func (b *Buffer) prevWordPos(pos int) int {
	if pos <= 0 {
		return 0
	}
	i := pos - 1
	for i > 0 && !isWordRune(b.runes[i]) {
		i--
	}
	for i > 0 && isWordRune(b.runes[i-1]) {
		i--
	}
	return i
}

func (b *Buffer) nextWordEndPos(pos int) int {
	n := len(b.runes)
	i := pos
	for i < n && !isWordRune(b.runes[i]) {
		i++
	}
	for i < n && isWordRune(b.runes[i]) {
		i++
	}
	return i
}

func (b *Buffer) nextWordStartPos(pos int) int {
	n := len(b.runes)
	if n == 0 || pos >= n-1 {
		return n
	}
	i := pos
	if isWordRune(b.runes[i]) {
		for i < n && isWordRune(b.runes[i]) {
			i++
		}
	} else if !unicode.IsSpace(b.runes[i]) {
		for i < n && !isWordRune(b.runes[i]) && !unicode.IsSpace(b.runes[i]) {
			i++
		}
	}
	for i < n && unicode.IsSpace(b.runes[i]) {
		i++
	}
	return i
}

func (b *Buffer) vimWordEndPos(pos int) int {
	n := len(b.runes)
	if n == 0 {
		return 0
	}
	i := pos + 1
	if i >= n {
		return n - 1
	}
	for i < n && unicode.IsSpace(b.runes[i]) {
		i++
	}
	if i >= n {
		return n - 1
	}
	if isWordRune(b.runes[i]) {
		for i+1 < n && isWordRune(b.runes[i+1]) {
			i++
		}
	} else {
		for i+1 < n && !isWordRune(b.runes[i+1]) && !unicode.IsSpace(b.runes[i+1]) {
			i++
		}
	}
	return i
}
