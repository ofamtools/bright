package store

import (
	"testing"

	"bright/internal/domain"
)

func TestOwnerQuestionsAreRepairedOnce(t *testing.T) {
	s, err := Open(t.TempDir() + "/t.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := t.Context()
	add := func(id, direction string) domain.Record {
		rec, err := s.Create(ctx, "question", id, map[string]any{"title": id, "questionKind": "for_me", "direction": direction, "status": "answered"})
		if err != nil {
			t.Fatal(err)
		}
		return rec
	}
	mine, agents := add("ques-mine", "from_user"), add("ques-agent", "from_agent")
	for range 2 {
		if err := repairOwnerQuestions(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := s.Get(ctx, mine.Ref())
	if got.StringProp("questionKind") != "my_question" || !got.UpdatedAt.Equal(mine.UpdatedAt) {
		t.Errorf("the owner's question became %v at %v", got.Props, got.UpdatedAt)
	}
	if got, _ := s.Get(ctx, agents.Ref()); got.StringProp("questionKind") != "for_me" {
		t.Errorf("the agent's question changed: %v", got.Props)
	}
	if changes, _ := s.RecordHistory(ctx, mine.Ref(), 10); len(changes) != 2 {
		t.Errorf("one repair must be in the history, got %d changes", len(changes))
	}
}
