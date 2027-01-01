package app

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/app/turncache"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/transcript/faketalk"
)

// Every page takes its turns from the same list, so this covers By pane, Feed and Tasks.
func TestPagesShowTheTextOfTheFileOnceItIsRead(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	st, err := store.Open(filepath.Join(home, "bright.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	talk := faketalk.New(t, home, "s1")
	talk.Ask("p1", "Please check the numbers", time.Now())
	talk.Answer("m1", "The whole answer.")
	ref := domain.Ref{Kind: "turn", ID: "t1"}
	if _, err := st.Create(context.Background(), "turn", ref.ID, map[string]any{"harness": "claude", "paneId": "p", "status": "done",
		"prompt": "iPlease check the numbers", "response": "answer. ctx 60%"}); err != nil {
		t.Fatal(err)
	}
	a := newTestAppWithStore(t, st)
	epoch := st.Epoch()
	shown := func() string {
		a.refreshCacheIfNeeded()
		s := newPageSnapshot(a)
		for turn := range s.Records("turn") {
			return turn.StringProp("prompt") + " / " + turn.StringProp("response")
		}
		return ""
	}
	if got := shown(); got != "iPlease check the numbers / answer. ctx 60%" {
		t.Errorf("at first: %q", got)
	}
	version := newPageSnapshot(a).Version()
	want := "Please check the numbers / The whole answer."
	for end := time.Now().Add(5 * time.Second); shown() != want; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("then: %q", shown())
		}
	}
	if len(a.dirtyCh) == 0 {
		t.Error("nothing asks for a redraw")
	}
	if one, _ := newPageSnapshot(a).Record(ref); one.StringProp("response") != "The whole answer." {
		t.Errorf("one record: %v", one.Props)
	}
	if newPageSnapshot(a).Version() == version {
		t.Error("pages that keep their rows do not see the change")
	}
	if rec, _ := a.lib.storedRecord(ref); rec.StringProp("response") != "answer. ctx 60%" || st.Epoch() != epoch {
		t.Errorf("the text was stored: %v", rec.Props)
	}
}

func TestTurnTextsHaveALimit(t *testing.T) {
	texts := turncache.New(nil, 100, func() {})
	for _, id := range []string{"a", "b"} {
		texts.Keep(domain.Record{ID: id, Props: map[string]any{"response": strings.Repeat("x", 80)}}, time.Time{})
	}
	turn := func(id string) domain.Record {
		return domain.Record{ID: id, Kind: "turn", Props: map[string]any{"harness": "claude", "status": "done", "response": "stored"}}
	}
	got := texts.Shown([]domain.Record{turn("a"), turn("b")})
	if len(got[0].StringProp("response")) != 80 || got[1].StringProp("response") != "stored" || !strings.HasPrefix(got[1].StringProp(domain.TextNoteProp), "Too many") {
		t.Errorf("%v", got)
	}
}

// Two parts were saved from the text in the record: one is elsewhere in the text of the file,
// and one is not in it.
func TestTopicPagesMarkPartsInTheTextOfTheFile(t *testing.T) {
	u := topicsHub(t)
	stored := "The footer is shorter. ctx 60%"
	parts := func(words string) domain.TopicLink {
		at := strings.Index(stored, words)
		return domain.TopicLink{By: domain.TopicByOwner, Parts: []domain.TopicPart{domain.NewTopicPart("response", stored, at, at+len(words))}}
	}
	u.add("turn", "turn-3", map[string]any{"paneId": "pane-b", "harness": "claude", "status": "done", "prompt": "And the footer?", "response": stored})
	for topic, link := range map[string]domain.TopicLink{"topi-footer": parts("The footer is shorter."), "topi-export": parts("ctx 60%")} {
		if _, err := u.st.Relate(t.Context(), domain.Ref{Kind: "turn", ID: "turn-3"}, domain.TopicEdge, domain.Ref{Kind: "topic", ID: topic}, link.Meta()); err != nil {
			t.Fatal(err)
		}
	}
	turn, _ := u.a.lib.storedRecord(domain.Ref{Kind: "turn", ID: "turn-3"})
	read := turn.Clone()
	read.Props["response"] = "FIRST words that only the file has.\n\nThe footer is shorter."
	u.a.turnTexts.Keep(read, turn.UpdatedAt)
	for _, tc := range []struct{ topic, mark string }{{"topi-footer", "▎The footer is shorter."}, {"topi-export", ""}} {
		rec, _ := u.a.lib.storedRecord(domain.Ref{Kind: "topic", ID: tc.topic})
		u.a.openHome(rec)
		got := u.screen()
		if !strings.Contains(got, "FIRST words") || strings.Contains(got, "ctx 60%") || !strings.Contains(got, tc.mark) || tc.mark == "" && strings.Contains(got, "▎") {
			t.Errorf("%s on Topics:\n%s", tc.topic, got)
		}
	}
	if err := u.a.runAction("ui.page.by_pane", nil); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if strings.Contains(u.screen(), "FIRST words") {
			return
		}
		u.press("j")
	}
	t.Errorf("By pane:\n%s", u.screen())
}

// Pages get the last reply as the answer. The owner opens the earlier ones, and the setting
// shows all of them joined, as before.
func TestPagesGetTheLastReplyAsTheAnswer(t *testing.T) {
	texts := turncache.New(nil, 100, func() {})
	response := domain.JoinAnswers("I start the build.", "Done: 3 files changed.")
	turn := domain.Record{ID: "a", Kind: "turn", Props: map[string]any{"status": "done", "captureSource": "hook", "response": response}}
	shown := func() domain.Record { return texts.Shown([]domain.Record{turn})[0] }
	if got := shown(); got.StringProp("response") != "Done: 3 files changed." || !strings.Contains(got.StringProp(domain.EarlierRepliesProp), "1 earlier reply") {
		t.Errorf("closed: %v", got.Props)
	}
	if !texts.ToggleReplies("a") || !strings.Contains(shown().StringProp("response"), "*Reply 1 of 2*\n\nI start the build.\n\n*Answer*\n\nDone") {
		t.Errorf("opened: %q", shown().StringProp("response"))
	}
	texts.ToggleReplies("a")
	texts.JoinAll(true, "")
	if got := shown(); got.StringProp("response") != response || got.StringProp(domain.EarlierRepliesProp) != "" {
		t.Errorf("the old way: %v", got.Props)
	}
}

// The harnesses in the setting keep all replies on the pages. An empty setting is a choice:
// then every harness shows only the answer.
func TestAnEmptyListOfHarnessesShowsOnlyTheAnswer(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	st, err := store.Open(filepath.Join(home, "bright.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	response := domain.JoinAnswers("I start the build.", "Done.")
	if _, err := st.Create(t.Context(), "turn", "t1", map[string]any{"harness": "antigravity", "paneId": "p", "status": "done",
		"captureSource": "hook", "prompt": "Build it", "response": response}); err != nil {
		t.Fatal(err)
	}
	a := newTestAppWithStore(t, st)
	shown := func() string {
		a.refreshCacheIfNeeded()
		for turn := range newPageSnapshot(a).Records("turn") {
			return turn.StringProp("response")
		}
		return ""
	}
	if got := shown(); got != response {
		t.Errorf("by default: %q", got)
	}
	if _, err := st.Upsert(t.Context(), "setting", domain.AllRepliesHarnessesSetting, map[string]any{"value": ""}); err != nil {
		t.Fatal(err)
	}
	if got := shown(); got != "Done." {
		t.Errorf("with an empty list: %q", got)
	}
}
