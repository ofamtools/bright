package app

import (
	"strings"
	"testing"
)

// The page of a turn shows its summary whole. A card that is told to show it has the prompt
// itself, so @summary gives only the answer.
func TestATurnsSummaryOnItsPageAndOnACard(t *testing.T) {
	u := newUI(t)
	u.a.ui.inspectorOpen = false
	turn, err := u.st.Create(t.Context(), "turn", "turn-q", map[string]any{
		"title": "A turn", "prompt": "is anything stuck?", "response": "Version 3 is in.", "status": "done",
		"textState": "whole", "promptSource": "hook", "captureSource": "hook",
		"summary": "is anything stuck?\n\nNo, two builds wait.\nVersion 3 is in.",
	})
	if err != nil {
		t.Fatal(err)
	}
	u.a.refreshCacheIfNeeded()
	u.a.openRecordShow(turn.Ref())
	var got []string
	for _, line := range strings.Split(u.screen(), "\n") {
		for _, want := range []string{"SUMMARY", "is anything stuck?", "No, two builds wait.", "Version 3 is in."} {
			if strings.Contains(line, want) {
				got = append(got, want)
			}
		}
		if strings.Contains(line, "PROPERTIES") {
			break
		}
	}
	if want := "SUMMARY|is anything stuck?|No, two builds wait.|Version 3 is in."; strings.Join(got, "|") != want {
		t.Errorf("the page of the turn says %q", got)
	}

	if _, err := u.a.dispatcher.Execute(t.Context(), "view.set", map[string]any{"view": "turn.feed", "slot": "answer", "text": "{@summary|@answer|@tail}"}); err != nil {
		t.Fatal(err)
	}
	u.a.refreshCacheIfNeeded()
	u.a.runAction("ui.page.goto", map[string]any{"page": "feed"})
	card := u.screen()
	if n := strings.Count(card, "is anything stuck?"); n != 1 || !strings.Contains(card, "No, two builds wait.") {
		t.Errorf("the question is there %d times:\n%s", n, card)
	}
}
