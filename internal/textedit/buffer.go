package textedit

import (
	"unicode"

	"bright/internal/keymap"
)

// Buffer is a strictly encapsulated single-line text editor supporting full
// GNU Readline bindings in insert/input modes and Vim motions in normal mode.
// Zero exported fields.
type Buffer struct {
	runes    []rune
	cursor   int
	killRing string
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

// Set replaces the buffer content and places the cursor at the end.
func (b *Buffer) Set(s string) {
	b.runes = []rune(s)
	b.cursor = len(b.runes)
}

// Clear empties the buffer and resets the cursor to 0.
func (b *Buffer) Clear() {
	b.runes = nil
	b.cursor = 0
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

// HandleReadline applies GNU Readline insert-mode keybindings and printable text input.
// Returns true if the key was consumed.
func (b *Buffer) HandleReadline(k keymap.Key) bool {
	switch k.Name {
	case "ctrl+a", "home":
		b.cursor = 0
		return true
	case "ctrl+e", "end":
		b.cursor = len(b.runes)
		return true
	case "ctrl+b", "left":
		if b.cursor > 0 {
			b.cursor--
		}
		return true
	case "ctrl+f", "right":
		if b.cursor < len(b.runes) {
			b.cursor++
		}
		return true
	case "alt+b", "ctrl+left", "alt+left":
		b.cursor = b.prevWordPos(b.cursor)
		return true
	case "alt+f", "ctrl+right", "alt+right":
		b.cursor = b.nextWordEndPos(b.cursor)
		return true
	case "backspace", "ctrl+h":
		if b.cursor > 0 {
			b.runes = append(b.runes[:b.cursor-1], b.runes[b.cursor:]...)
			b.cursor--
		}
		return true
	case "delete", "ctrl+d":
		if b.cursor < len(b.runes) {
			b.runes = append(b.runes[:b.cursor], b.runes[b.cursor+1:]...)
		}
		return true
	case "ctrl+w", "alt+backspace":
		if b.cursor > 0 {
			start := b.prevWordPos(b.cursor)
			b.killRing = string(b.runes[start:b.cursor])
			b.runes = append(b.runes[:start], b.runes[b.cursor:]...)
			b.cursor = start
		}
		return true
	case "alt+d":
		if b.cursor < len(b.runes) {
			end := b.nextWordEndPos(b.cursor)
			b.killRing = string(b.runes[b.cursor:end])
			b.runes = append(b.runes[:b.cursor], b.runes[end:]...)
		}
		return true
	case "ctrl+u":
		if b.cursor > 0 {
			b.killRing = string(b.runes[:b.cursor])
			b.runes = append([]rune(nil), b.runes[b.cursor:]...)
			b.cursor = 0
		}
		return true
	case "ctrl+k":
		if b.cursor < len(b.runes) {
			b.killRing = string(b.runes[b.cursor:])
			b.runes = b.runes[:b.cursor]
		}
		return true
	case "ctrl+y":
		if b.killRing != "" {
			b.insertRunes([]rune(b.killRing))
		}
		return true
	case "ctrl+t":
		if len(b.runes) >= 2 && b.cursor > 0 {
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

	if k.Rune != 0 {
		b.insertRunes([]rune{k.Rune})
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
		for i := 0; i < count && b.cursor < len(b.runes); i++ {
			b.killRing = string(b.runes[b.cursor : b.cursor+1])
			b.runes = append(b.runes[:b.cursor], b.runes[b.cursor+1:]...)
		}
		b.ClampNormal()
		return true, false
	case "D":
		if b.cursor < len(b.runes) {
			b.killRing = string(b.runes[b.cursor:])
			b.runes = b.runes[:b.cursor]
		}
		b.ClampNormal()
		return true, false
	case "C":
		if b.cursor < len(b.runes) {
			b.killRing = string(b.runes[b.cursor:])
			b.runes = b.runes[:b.cursor]
		}
		return true, true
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
