package textedit

import (
	"testing"

	"bright/internal/keymap"
)

func TestReadlineInsertMode(t *testing.T) {
	b := New("hello world bright")

	// ctrl+a -> start of line
	b.HandleReadline(keymap.Key{Name: "ctrl+a"})
	if b.Cursor() != 0 {
		t.Fatalf("ctrl+a cursor=%d want 0", b.Cursor())
	}

	// alt+f -> end of "hello"
	b.HandleReadline(keymap.Key{Name: "alt+f"})
	if b.Cursor() != 5 {
		t.Fatalf("alt+f cursor=%d want 5", b.Cursor())
	}

	// ctrl+k -> kill " world bright"
	b.HandleReadline(keymap.Key{Name: "ctrl+k"})
	if b.String() != "hello" {
		t.Fatalf("after ctrl+k got %q want hello", b.String())
	}

	// ctrl+y -> yank back
	b.HandleReadline(keymap.Key{Name: "ctrl+y"})
	if b.String() != "hello world bright" {
		t.Fatalf("after ctrl+y got %q", b.String())
	}

	// ctrl+w -> kill previous word ("bright")
	b.HandleReadline(keymap.Key{Name: "ctrl+w"})
	if b.String() != "hello world " {
		t.Fatalf("after ctrl+w got %q", b.String())
	}

	// ctrl+u -> kill to start of line
	b.HandleReadline(keymap.Key{Name: "ctrl+u"})
	if b.String() != "" || b.Cursor() != 0 {
		t.Fatalf("after ctrl+u got %q cursor=%d", b.String(), b.Cursor())
	}

	// ctrl+y restores killed line
	b.HandleReadline(keymap.Key{Name: "ctrl+y"})
	if b.String() != "hello world " {
		t.Fatalf("after second ctrl+y got %q", b.String())
	}

	// ctrl+t transposes last two chars
	b.Set("ab")
	b.HandleReadline(keymap.Key{Name: "ctrl+t"})
	if b.String() != "ba" {
		t.Fatalf("after ctrl+t got %q want ba", b.String())
	}
}

func TestVimMotionsOutsideInsert(t *testing.T) {
	b := New("  one two three")
	b.HandleVimMotion("0", 1)
	if b.Cursor() != 0 {
		t.Fatalf("0 cursor=%d", b.Cursor())
	}
	b.HandleVimMotion("^", 1)
	if b.Cursor() != 2 {
		t.Fatalf("^ cursor=%d want 2", b.Cursor())
	}
	b.HandleVimMotion("w", 2)
	if b.Cursor() != 10 {
		t.Fatalf("2w cursor=%d want 10 (at 'three')", b.Cursor())
	}
	b.HandleVimMotion("b", 1)
	if b.Cursor() != 6 {
		t.Fatalf("b cursor=%d want 6 (at 'two')", b.Cursor())
	}
	b.HandleVimMotion("e", 1)
	if b.Cursor() != 8 {
		t.Fatalf("e cursor=%d want 8 (end of 'two')", b.Cursor())
	}
	b.HandleVimMotion("$", 1)
	if b.Cursor() != 14 {
		t.Fatalf("$ cursor=%d want 14", b.Cursor())
	}
	// C kills from cursor to end and enters insert mode
	b.HandleVimMotion("b", 1)
	consumed, ins := b.HandleVimMotion("C", 1)
	if !consumed || !ins || b.String() != "  one two " {
		t.Fatalf("C failed: consumed=%v ins=%v text=%q", consumed, ins, b.String())
	}
}
