package domain

import "testing"

func TestThreadDigestTellsWhatHappened(t *testing.T) {
	turn := func(prompt, answer, source string) Record {
		return Record{Kind: "turn", Props: map[string]any{"prompt": prompt, "response": answer, "captureSource": source}}
	}
	newest := turn("ship it", "## Done\n\n```\ngo build\n```\n- **Shipped** as `v2`. The tag is pushed.", FromHook)
	screen := turn("is it green?", "-- INSERT -- ? for shortcuts", FromScreen)
	oldest := turn("fix the login. It fails since Monday", "──────\n│ a box │\nThe token expired!", FromTranscript)

	if got := ThreadDigest([]Record{newest}, 4); got != "" {
		t.Errorf("one turn needs no digest, got %q", got)
	}
	want := "- **fix the login.** — The token expired!\n- **is it green?**\n- **ship it** — Shipped as v2."
	if got := ThreadDigest([]Record{newest, screen, oldest}, 4); got != want {
		t.Errorf("digest:\n%s\nwant:\n%s", got, want)
	}
	if got := ThreadDigest([]Record{newest, screen, oldest}, 1); got != "- **ship it** — Shipped as v2." {
		t.Errorf("the last turn only: %q", got)
	}
}
