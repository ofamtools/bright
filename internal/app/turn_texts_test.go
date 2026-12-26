package app

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bright/internal/domain"
	"bright/internal/store"
	"bright/internal/transcript/faketalk"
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
	if rec, _ := a.storedRecord(ref); rec.StringProp("response") != "answer. ctx 60%" || st.Epoch() != epoch {
		t.Errorf("the text was stored: %v", rec.Props)
	}
}

func TestTurnTextsHaveALimit(t *testing.T) {
	texts := newTurnTexts(nil, 100, func() {})
	for _, id := range []string{"a", "b"} {
		texts.keep(domain.Record{ID: id, Props: map[string]any{"response": strings.Repeat("x", 80)}}, time.Time{})
	}
	turn := func(id string) domain.Record {
		return domain.Record{ID: id, Kind: "turn", Props: map[string]any{"harness": "claude", "status": "done", "response": "stored"}}
	}
	got := texts.shown([]domain.Record{turn("a"), turn("b")})
	if len(got[0].StringProp("response")) != 80 || !strings.HasPrefix(got[1].StringProp("response"), "(Too many") || !strings.HasSuffix(got[1].StringProp("response"), "stored") {
		t.Errorf("%v", got)
	}
}
