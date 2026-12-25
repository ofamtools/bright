package mux

import (
	"strings"
	"testing"
	"time"
)

func TestInputBoxFollowsTheKeys(t *testing.T) {
	const esc = "\x1b"
	for _, tc := range []struct {
		name, keys string // keys are split at |
		want       BoxState
		working    bool
		dialog     bool
	}{
		{name: "text", keys: "half a prompt", want: BoxTyped},
		{name: "enter", keys: "hi|\r", want: BoxEmpty},
		{name: "all erased", keys: "né|\x7f|\x7f", want: BoxEmpty},
		{name: "ctrl+u", keys: "a b|\x15", want: BoxEmpty},
		{name: "ctrl+u in the middle", keys: "a b|" + esc + "[D|\x15", want: BoxUnsure},
		{name: "ctrl+w", keys: "one two|\x17|\x17", want: BoxEmpty},
		{name: "ctrl+w over a path", keys: "a/b|\x17", want: BoxUnsure},
		{name: "ctrl+c", keys: "abc|\x03", want: BoxEmpty},
		{name: "ctrl+c at work brings text back", keys: "\x03", want: BoxUnsure, working: true},
		{name: "esc at work brings text back", keys: esc, want: BoxUnsure, working: true},
		{name: "history", keys: esc + "[A", want: BoxUnsure},
		{name: "history, then enter", keys: esc + "[A|\r", want: BoxEmpty},
		{name: "completion", keys: "a|\t", want: BoxUnsure},
		{name: "pasted lines", keys: esc + "[200~one\rtwo" + esc + "[201~", want: BoxTyped},
		{name: "a paste in two parts", keys: esc + "[20|0~one\r" + esc + "[201~", want: BoxTyped},
		{name: "new line", keys: "one|" + esc + "\r", want: BoxTyped},
		{name: "backslash and enter", keys: `one\` + "|\r", want: BoxTyped},
		{name: "a file from the list", keys: "see @ma|\r", want: BoxUnsure},
		{name: "vim mode, backspace moves", keys: "ab|" + esc + "|\x7f|\x7f", want: BoxTyped},
		{name: "vim mode, ctrl+u", keys: "ab|" + esc + "|\x15", want: BoxUnsure},
		{name: "mouse and focus", keys: esc + "[I|" + esc + "[<64;10;5M", want: BoxEmpty},
		{name: "answer of a question", keys: "1", want: BoxEmpty, dialog: true},
		{name: "enter in a question keeps the text", keys: "abc|\r", want: BoxTyped, dialog: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, now := newInputBox(BoxEmpty, ""), time.Now()
			if tc.working {
				b.noteOutput(now)
			}
			for key := range strings.SplitSeq(tc.keys, "|") {
				b.feed([]byte(key), now, scene{dialog: func() bool { return tc.dialog }})
			}
			if got, text := b.export(); got != tc.want {
				t.Fatalf("got %s with %q, want %s", got, text, tc.want)
			}
		})
	}
	if got, _ := newInputBox("", "").export(); got != BoxUnsure {
		t.Fatalf("a box that an older daemon handed over is %s", got)
	}
}

func TestPromptTakenKeepsTheNextPrompt(t *testing.T) {
	sc := scene{dialog: func() bool { return false }}
	b := newInputBox(BoxEmpty, "")
	b.feed([]byte("see @main.go"), time.Now(), sc)
	b.feed([]byte("\r"), time.Now(), sc)
	b.promptTaken()
	if got, _ := b.export(); got != BoxEmpty {
		t.Fatalf("after the tool took the prompt: %s", got)
	}
	b.feed([]byte("\r"), time.Now(), sc)
	b.feed([]byte("next"), time.Now(), sc)
	b.promptTaken()
	if got, text := b.export(); got != BoxTyped || text != "next" {
		t.Fatalf("the next prompt is lost: %s %q", got, text)
	}
}

func TestShowsEmptyBox(t *testing.T) {
	rule := strings.Repeat("─", 40)
	if !showsEmptyBox([]string{"● Done.", rule, "❯\u00a0", rule, "  ? for shortcuts"}) {
		t.Fatal("does not see an empty box")
	}
	for _, box := range [][]string{{"❯ half a prompt"}, {"❯", "  second line"}} {
		if showsEmptyBox(append(append([]string{rule}, box...), rule)) {
			t.Fatalf("%q is not empty", box)
		}
	}
}

// The owner's case: a message must not go out with a half-typed prompt.
func TestDeliverNeverMixesWithUnsentText(t *testing.T) {
	m := New(nil)
	defer m.StopAll()
	pane, err := m.Spawn(SpawnOptions{ID: "p", Harness: "shell", Command: "cat"})
	if err != nil {
		t.Fatal(err)
	}
	shows := func(want string, times int) {
		t.Helper()
		var text string
		for range 60 {
			if text, _ = m.SnapshotText(pane.ID); strings.Count(text, want) == times {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("want %d times %q in:\n%s", times, want, text)
	}
	if err := m.Write(pane.ID, []byte("half a prompt")); err != nil {
		t.Fatal(err)
	}
	shows("half a prompt", 1)
	if sent, err := m.Deliver(pane.ID, "the message", true, false); sent || err != nil {
		t.Fatalf("sent=%v err=%v with unsent text in the box", sent, err)
	}
	time.Sleep(200 * time.Millisecond)
	shows("the message", 0)
	shows("half a prompt", 1) // cat repeats a line only once it is submitted

	if err := m.Write(pane.ID, []byte("\r")); err != nil {
		t.Fatal(err)
	}
	shows("half a prompt", 2)
	if sent, err := m.Deliver(pane.ID, "the message", true, false); !sent || err != nil {
		t.Fatalf("sent=%v err=%v with an empty box", sent, err)
	}
	shows("the message", 2)
	if info, _ := m.Get(pane.ID); info.Box != BoxEmpty {
		t.Fatalf("the box is %s after a message", info.Box)
	}
}
