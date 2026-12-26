package app

import (
	"context"
	"strings"
	"testing"
)

func TestApprovingAPullRequestAsksFirstAndNotNowIsChosen(t *testing.T) {
	h := newUI(t)
	var sent []string
	h.a.dispatcher.SetPullApprover(func(_ context.Context, repo, number string) error {
		sent = append(sent, repo+"#"+number)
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
	if len(sent) != 1 || sent[0] != "acme/recipes#21" || h.get("pr", "ask-pr").StringProp("status") != "approved" {
		t.Fatalf("after choosing yes: sent %v, status %q", sent, h.get("pr", "ask-pr").StringProp("status"))
	}
}
