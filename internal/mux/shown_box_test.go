package mux

import (
	"bufio"
	"os"
	"strings"
	"testing"
	"time"

	"ofam.dev/o-term/vt"
)

func TestReadBox(t *testing.T) {
	rule := strings.Repeat("─", 40) + "\r\n"
	shade := func(s string) string { return "\x1b[48;2;34;44;55m" + s + "\x1b[K\x1b[0m\r\n" }
	const status = "  ? for shortcuts"
	for _, tc := range []struct {
		name, screen, text string
		found              bool
	}{
		{"claude, empty", "● 1. one\r\n  Do you want to go on?\r\n" + rule + "❯\u00a0\x1b[7m \x1b[0m\r\n" + rule + status, "", true},
		{"antigravity, empty", rule + ">\r\n" + rule + status, "", true},
		{"codex, hint", rule + "\x1b[1m›\x1b[0m \x1b[2mAsk Codex to do anything\x1b[0m\r\n" + rule + status, "", true},
		{"codex, shaded", shade("") + shade("› \x1b[2mAsk Codex to do anything\x1b[22m") + shade("") + status, "", true},
		{"codex, shaded text", shade("") + shade("› half a") + shade("  prompt") + shade("") + status, "halfaprompt", true},
		{"codex, only a sent prompt", shade("") + shade("\x1b[2m› \x1b[22mhello") + shade("") + status, "", false},
		{"hint under the caret", rule + "❯ \x1b[7mT\x1b[0;2mry something\x1b[0m\r\n" + rule + status, "", true},
		{"text over two rows", rule + "❯ half a\r\n  prompt\r\n" + rule + status, "halfaprompt", true},
		{"text on the second row only", rule + "❯\r\n  more\r\n" + rule, "more", true},
		{"a question", rule + "Do you want to proceed?\r\n❯ 1. Yes\r\n  2. No\r\n" + rule, "", false},
		{"a question right under the line", rule + "❯ 1. Yes\r\n  2. No\r\n" + rule, "", false},
		{"antigravity, with background task strip", rule + ">\r\n" + rule + "  ● [14:14:46] echo test ... running\r\n" + rule + "-- INSERT -- esc to cancel · 1 task(s) · /tasks", "", true},
		{"antigravity, with background task strip and draft", rule + "> half typed\r\n" + rule + "  ● [14:14:46] echo test ... running\r\n" + rule + "-- INSERT -- esc to cancel · 1 task(s) · /tasks", "halftyped", true},
		{"no box", "$ ls\r\nfile\r\n", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			term := vt.New(60, 12)
			_, _ = term.Write([]byte(tc.screen))
			if box, found := readBox(term.Snapshot(nil)); box.text != tc.text || found != tc.found {
				t.Fatalf("got %q, %v", box.text, found)
			}
		})
	}
}

// TestFakeAgent is no test: other tests run it in a pane, as a tool that draws an input box.
func TestFakeAgent(t *testing.T) {
	if os.Getenv("FAKE_AGENT") == "" {
		t.Skip("runs only in a pane")
	}
	in, text, log := bufio.NewReader(os.Stdin), []rune{}, ""
	var last time.Time
	slow := true // like Codex, it takes an enter right after a text for a part of a paste
	for {
		rule := strings.Repeat("─", 40)
		_, _ = os.Stdout.WriteString("\x1b[H\x1b[2J" + log + "Do you want to go on?\r\n" + rule + "\r\n❯ " + string(text) + "\r\n" + rule + "\r\n")
		switch r, _, err := in.ReadRune(); {
		case err != nil:
			os.Exit(0)
		case r == '\r' && (time.Since(last) < 120*time.Millisecond || slow && len(text) > 0):
			slow = false
		case r == '\r':
			log, text = log+"["+string(text)+"]\r\n", nil
		case r == 0x15:
		case r == 0x7f:
			text = text[:max(0, len(text)-1)]
		default:
			text, last = append(text, r), time.Now()
		}
	}
}

func TestDraftIsTakenOutAndPutBack(t *testing.T) {
	m := New(nil)
	defer m.StopAll()
	if _, err := m.Spawn(SpawnOptions{ID: "p", Harness: "claude", Command: "stty raw -echo; FAKE_AGENT=1 exec " + os.Args[0] + " -test.run='^TestFakeAgent$'"}); err != nil {
		t.Fatal(err)
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for range 100 {
			if ok() {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		text, _ := m.SnapshotText("p")
		t.Fatalf("never %s:\n%s", what, text)
	}
	until("ready, although its answer ends with a question", func() bool { return m.Ready("p") })

	const draft = "half a prömpt, long enough to wrap at the end of the row of this pane, and more"
	for _, r := range draft {
		_ = m.Write("p", []byte(string(r)))
	}
	if _, exact := m.Draft("p"); exact {
		t.Fatal("the draft is taken while the user still types")
	}
	until("exact", func() bool { text, exact := m.Draft("p"); return exact && text == draft })
	if !m.ClearDraft("p", draft) {
		t.Fatal("the box was not cleared")
	}
	if sent, err := m.Deliver("p", "the message", true, false); !sent || err != nil {
		t.Fatalf("sent %v, %v", sent, err)
	}
	until("sent alone", func() bool { text, _ := m.SnapshotText("p"); return strings.Contains(text, "[the message]") })
	if !m.PutDraft("p", draft) {
		t.Fatal("the draft was not put back")
	}
	until("the same draft again", func() bool { text, exact := m.Draft("p"); return exact && text == draft })

	_ = m.Write("p", []byte("\x15")) // this tool does not know ctrl+u, so its text stays
	time.Sleep(lookPause)
	if m.BoxEmpty("p") {
		t.Fatal("the keys say empty, but the screen shows text")
	}
	_ = m.Write("p", []byte("\r"))
	until("empty after enter", func() bool { return m.BoxEmpty("p") })
	_ = m.Write("p", []byte("abc\x1b[D")) // now the caret is somewhere in the text
	time.Sleep(lookPause)
	if _, exact := m.Draft("p"); exact {
		t.Fatal("erasing from the middle would leave a part")
	}
}
