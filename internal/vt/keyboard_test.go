package vt

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestKeyboardModeOfEachScreen(t *testing.T) {
	term := New(20, 5)
	for _, step := range []struct {
		out           string
		kitty, modify int
	}{
		{"\x1b[<u", 0, 0},
		{"\x1b[>1u\x1b[>5u\x1b[>4;2m", 5, 2},
		{"\x1b[?1049h", 0, 2},
		{"\x1b[=3u", 3, 2},
		{"\x1b[=4;2u", 7, 2},
		{"\x1b[=1;3u", 6, 2},
		{"\x1b[>4m", 6, 0},
		{"\x1b[?1049l", 5, 0},
		{"\x1b[<u", 1, 0},
		{"\x1b[<9u", 0, 0},
		{"\x1b[>1u\x1b[>4;1m\x1bc", 0, 0},
		{"\x1b[>1u\x1b[>4;1m\x1b[!p", 0, 0},
	} {
		_, _ = term.Write([]byte(step.out))
		if kitty, modify, _ := term.Keyboard(); kitty != step.kitty || modify != step.modify {
			t.Fatalf("after %q: %d and %d, want %d and %d", step.out, kitty, modify, step.kitty, step.modify)
		}
	}
}

func TestKeyboardModeOutlivesAnUpgrade(t *testing.T) {
	term := New(20, 5)
	_, _ = term.Write([]byte("\x1b[>1u\x1b[>4;2m\x1b[?1049h\x1b[>7u"))
	raw, err := json.Marshal(term.ExportState())
	if err != nil {
		t.Fatal(err)
	}
	var st State
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatal(err)
	}
	back := Restore(st)
	if kitty, modify, _ := back.Keyboard(); kitty != 7 || modify != 2 {
		t.Fatalf("got %d and %d", kitty, modify)
	}
	_, _ = back.Write([]byte("\x1b[?1049l"))
	if kitty, _, _ := back.Keyboard(); kitty != 1 {
		t.Fatalf("the main screen has %d", kitty)
	}
}

func TestAnswersComeInTheOrderOfTheQuestions(t *testing.T) {
	term, got := New(20, 5), make(chan string, 64)
	term.SetReplyHandler(func(b []byte) { got <- string(b) })
	want := strings.Repeat("\x1b[?5u\x1b[>4;2m\x1b[?62;22c", 20)
	_, _ = term.Write([]byte("\x1b[>7u\x1b[>4;2m" + strings.Repeat("\x1b[?u\x1b[?4m\x1b[c", 20)))
	var all strings.Builder
	for all.Len() < len(want) {
		select {
		case s := <-got:
			all.WriteString(s)
		case <-time.After(2 * time.Second):
			t.Fatalf("no more answers after %q", all.String())
		}
	}
	if all.String() != want {
		t.Fatalf("got %q", all.String())
	}
}
