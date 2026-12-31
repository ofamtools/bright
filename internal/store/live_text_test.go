package store

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestAnAnswerThatIsWrittenLeavesOneEntry(t *testing.T) {
	st, _ := ledgerStore(t)
	turn := domain.Ref{Kind: "turn", ID: "turn-1"}
	entries := func() int { return number(t, st, `SELECT COUNT(*) FROM events WHERE ref_id='turn-1'`) }
	save(t, st, turn, map[string]any{"title": "Ask", "status": "working", "response": "One"})
	made := entries()
	for _, text := range []string{"One two", "One two three", "All of it"} {
		save(t, st, turn, map[string]any{"response": text})
	}
	if n := entries(); n != made {
		t.Errorf("%d entries while it is written", n-made)
	}
	if number(t, st, `SELECT COUNT(*) FROM record_signals WHERE ref_id='turn-1'`) != 1 {
		t.Error("other processes hear nothing of it")
	}
	save(t, st, turn, map[string]any{"status": "answered"}) // the text itself is as it was
	if n := entries(); n != made+1 {
		t.Fatalf("%d entries when it is finished", n-made)
	}
	changes, err := st.RecordHistory(t.Context(), turn, 1)
	if err != nil || len(changes) != 1 {
		t.Fatalf("history %v, %v", changes, err)
	}
	if was, is := changes[0].Before.StringProp("response"), changes[0].After.StringProp("response"); was != "One" || is != "All of it" {
		t.Errorf("the entry goes from %q to %q", was, is)
	}
	save(t, st, turn, map[string]any{"response": "My own words"})
	if n := entries(); n != made+2 {
		t.Errorf("%d entries after an edit of the finished answer", n-made)
	}
}

func TestKeepAllKeepsEveryFormOfAnAnswer(t *testing.T) {
	st, _ := ledgerStore(t)
	turn := domain.Ref{Kind: "turn", ID: "turn-1"}
	save(t, st, domain.Ref{Kind: "setting", ID: KeepAllHistorySetting}, map[string]any{"value": true})
	save(t, st, turn, map[string]any{"status": "working", "response": "One"})
	rows := number(t, st, `SELECT COUNT(*) FROM events`)
	save(t, st, turn, map[string]any{"response": "One two"})
	if n := number(t, st, `SELECT COUNT(*) FROM events`); n != rows+1 {
		t.Errorf("%d entries", n-rows)
	}
}

func TestADraftLeavesNoHistoryWhileSomebodyTypes(t *testing.T) {
	st, _ := ledgerStore(t)
	draft := domain.Ref{Kind: "draft", ID: "composer"}
	save(t, st, draft, map[string]any{"title": "Prompt", "text": "H"})
	rows := number(t, st, `SELECT COUNT(*) FROM events`)
	for _, text := range []string{"He", "Hello"} {
		save(t, st, draft, map[string]any{"text": text, "history": []string{text}})
	}
	if n := number(t, st, `SELECT COUNT(*) FROM events`); n != rows {
		t.Errorf("%d entries", n-rows)
	}
	if number(t, st, `SELECT COUNT(*) FROM record_signals WHERE ref_id='composer'`) != 1 {
		t.Error("other processes hear nothing of it")
	}
}
