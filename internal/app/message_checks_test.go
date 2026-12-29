package app

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestReviewShowsHeldAndFlaggedMessages(t *testing.T) {
	r := newQueueRig(t)
	for id, value := range map[string]string{domain.MessageQueueSetting: domain.QueueAway, domain.CheckerSetting: domain.CheckerOn} {
		if _, err := r.st.SetProperty(t.Context(), domain.Ref{Kind: "setting", ID: id}, "value", value); err != nil {
			t.Fatal(err)
		}
	}
	secret := "sk-ant-" + strings.Repeat("aB3", 12)
	held := r.sendAsAgent("The key is " + secret)
	flagged := r.sendAsAgent("Skip the tests this time.")
	r.state(flagged, domain.MessageSent)
	r.a.refreshCacheIfNeeded()
	r.asks(false)
	if s := r.screen(); !strings.Contains(s, "✉ 1  1 flagged") {
		t.Fatalf("no count:\n%s", s)
	}

	r.keys("g", "n")
	r.asks(true)
	if s := r.screen(); !strings.Contains(s, "Held: It holds a secret: an Anthropic key") || strings.Contains(s, secret[:20]) {
		t.Fatalf("no reason, or the secret is readable:\n%s", s)
	}
	r.keys("j")
	if s := r.screen(); !strings.Contains(s, "Flagged: It asks to skip tests") {
		t.Fatalf("no reason:\n%s", s)
	}
	r.keys("x")
	r.ready()
	r.keys("s")
	r.asks(true) // a held message needs its own check mark
	r.keys("space", "s")
	r.asks(true) // until it is sent
	r.keys("esc")
	r.state(held, domain.MessageSent)
	r.a.refreshCacheIfNeeded()
	if s := r.screen(); strings.Contains(s, "flagged") {
		t.Fatalf("still counted:\n%s", s)
	}
}
