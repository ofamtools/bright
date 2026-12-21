package keymap

import (
	"testing"

	"bright/internal/catalog"
	"bright/internal/domain"
)

func TestEmacsMinorModeBindingSwitching(t *testing.T) {
	cat := catalog.NewDefault()
	res := NewResolver(cat, nil)

	// Focused on a PR -> `r` triggers pr.review!
	prFacts := domain.Facts{
		Page:        "data",
		MajorMode:   "normal",
		MinorModes:  []string{"minor.pr"},
		FocusedKind: "pr",
		HasFocus:    true,
	}
	m2 := res.Feed("r", prFacts)
	if !m2.Matched || m2.Binding.Action != "pr.review" {
		t.Fatalf("expected pr.review for PR minor mode, got %+v", m2)
	}

	// Switch focus to a Slack message -> the EXACT SAME `r` triggers slack.reply!
	slackFacts := domain.Facts{
		Page:        "data",
		MajorMode:   "normal",
		MinorModes:  []string{"minor.slack_message"},
		FocusedKind: "slack_message",
		HasFocus:    true,
	}
	m3 := res.Feed("r", slackFacts)
	if !m3.Matched || m3.Binding.Action != "slack.reply" {
		t.Fatalf("expected slack.reply for Slack minor mode, got %+v", m3)
	}

	// Switch focus to a Video -> `x` triggers video.transcribe!
	vidFacts := domain.Facts{
		Page:        "data",
		MajorMode:   "normal",
		MinorModes:  []string{"minor.video"},
		FocusedKind: "video",
		HasFocus:    true,
	}
	m4 := res.Feed("x", vidFacts)
	if !m4.Matched || m4.Binding.Action != "video.transcribe" {
		t.Fatalf("expected video.transcribe for Video minor mode, got %+v", m4)
	}
}

func TestDecodeKeys(t *testing.T) {
	keys := DecodeKeys([]byte{0x01, 0x1b, '[', 'A', 'q', '\r'})
	want := []string{"ctrl+a", "up", "q", "enter"}
	if len(keys) != len(want) {
		t.Fatalf("want %v, got %+v", want, keys)
	}
	for i, w := range want {
		if keys[i].Name != w {
			t.Fatalf("idx %d: want %s, got %s", i, w, keys[i].Name)
		}
	}
}

func TestReloadPreservesPendingChord(t *testing.T) {
	cat := catalog.NewDefault()
	res := NewResolver(cat, nil)
	facts := domain.Facts{Page: "feed", MajorMode: "normal"}

	m1 := res.Feed("g", facts)
	if !m1.Pending || res.Pending() != "g" {
		t.Fatalf("expected pending chord g, got %+v", m1)
	}

	// Simulate a background store refresh (e.g., agent output / pipeline tick) calling Reload.
	res.Reload(cat, nil)
	if res.Pending() != "g" {
		t.Fatalf("Reload wiped in-progress chord! pending=%q", res.Pending())
	}

	m2 := res.Feed("t", facts)
	if !m2.Matched || m2.Binding.Action != "ui.theme.cycle" {
		t.Fatalf("expected g t to complete after Reload, got %+v", m2)
	}
}
