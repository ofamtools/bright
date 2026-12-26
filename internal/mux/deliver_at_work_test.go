package mux

import (
	"bufio"
	"os"
	"strings"
	"testing"
	"time"
)

// TestFakeAgentAtWork is no test: the next one runs it in a pane. Its box gives way to a question as
// soon as there is text in it, if FAKE_AT_WORK says so.
func TestFakeAgentAtWork(t *testing.T) {
	asks := os.Getenv("FAKE_AT_WORK") == "asks"
	if !asks && os.Getenv("FAKE_AT_WORK") == "" {
		t.Skip("runs only in a pane")
	}
	in, text, log := bufio.NewReader(os.Stdin), "", ""
	for {
		rule := strings.Repeat("─", 40) + "\r\n"
		screen := rule + "❯ " + text + "\r\n" + rule
		if asks && text != "" {
			screen = "Run it?\r\n❯ 1. Yes\r\n  2. No\r\n"
		}
		_, _ = os.Stdout.WriteString("\x1b[H\x1b[2J" + log + screen)
		r, _, err := in.ReadRune()
		if err != nil {
			os.Exit(0)
		}
		if r == '\r' {
			log, text = log+"["+text+"]\r\n", ""
		} else {
			text += string(r)
		}
	}
}

func TestATextForAnAgentAtWorkNeverAnswersItsQuestion(t *testing.T) {
	m := New(nil)
	defer m.StopAll()
	for _, kind := range []string{"keeps", "asks"} {
		if _, err := m.Spawn(SpawnOptions{ID: kind, Harness: "claude", Command: "stty raw -echo; FAKE_AT_WORK=" + kind + " exec " + os.Args[0] + " -test.run='^TestFakeAgentAtWork$'"}); err != nil {
			t.Fatal(err)
		}
		sess, err := m.session(kind)
		if err != nil {
			t.Fatal(err)
		}
		if sent, _ := m.DeliverAtWork(kind, "too early"); sent {
			t.Fatal("it was typed before there was a box")
		}
		for end := time.Now().Add(5 * time.Second); !sess.takesText(); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("no box")
			}
		}
		sent, err := m.DeliverAtWork(kind, "how is it going")
		screen, _ := m.SnapshotText(kind)
		if keeps := kind == "keeps"; sent != keeps || (err == nil) != keeps || strings.Contains(screen, "[how is it going]") != keeps || strings.Contains(screen, "[") != keeps {
			t.Errorf("%s: sent %v, %v:\n%s", kind, sent, err, screen)
		}
	}
}
