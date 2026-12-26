package app

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestApprovingAPullRequestAsksFirstAndNotNowIsChosen(t *testing.T) {
	h := newUI(t)
	var sent []string
	gate := make(chan struct{})
	h.a.dispatcher.SetPullApprover(func(_ context.Context, repo, number string) error {
		sent = append(sent, repo+"#"+number)
		<-gate
		return nil
	})
	if _, err := h.st.Create(context.Background(), "pr", "ask-pr", map[string]any{"title": "Print view", "repo": "acme/recipes", "number": 21, "status": "open"}); err != nil {
		t.Fatal(err)
	}
	ask := func() string {
		t.Helper()
		if err := h.a.runAction("pr.approve", map[string]any{"id": "ask-pr"}); err != nil {
			t.Fatal(err)
		}
		return h.screen()
	}
	scr := ask()
	for _, want := range []string{"Approve this pull request?", "acme/recipes #21", "Others see it", "Not Now"} {
		if !strings.Contains(scr, want) {
			t.Fatalf("the question lacks %q:\n%s", want, scr)
		}
	}
	h.press("enter") // the button chosen first is the safe one
	h.press("y")     // and yes has no key
	if len(sent) != 0 || h.get("pr", "ask-pr").StringProp("status") != "open" {
		t.Fatalf("enter alone must send nothing: sent %v", sent)
	}
	ask()
	h.press("y", "tab", "enter")
	if scr := h.screen(); !strings.Contains(scr, "Sending the approval") {
		t.Fatalf("the screen must say that it is being sent:\n%s", scr)
	}
	close(gate) // GitHub answers now
	for end := time.Now().Add(5 * time.Second); !strings.Contains(h.screen(), "Approved acme/recipes #21 on GitHub"); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the result never came to the screen:\n%s", h.screen())
		}
	}
	if len(sent) != 1 || sent[0] != "acme/recipes#21" || h.get("pr", "ask-pr").StringProp("status") != "approved" {
		t.Fatalf("after choosing yes: sent %v, status %q", sent, h.get("pr", "ask-pr").StringProp("status"))
	}
}
