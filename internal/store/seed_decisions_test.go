package store

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

// What was saved before there were decisions is put right once: the owner's questions get
// their kind, what agents asked moves to decision with everything it had, and text that was
// read off a screen stays.
func TestOldQuestionsAreFiledOnce(t *testing.T) {
	s, err := Open(t.TempDir() + "/t.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := t.Context()
	pane, _ := s.Create(ctx, "pane", "pane-1", map[string]any{"title": "claude"})
	// An older version saved everything as a question. The marks come later here, because
	// Create files a decision by itself now.
	add := func(id string, props map[string]any) domain.Record {
		rec, err := s.Create(ctx, "question", id, map[string]any{"title": id})
		if err != nil {
			t.Fatal(err)
		}
		db, _ := s.openDBLocked()
		for k, v := range props {
			if _, err := db.Exec(`UPDATE records SET props_json=json_set(props_json, '$.'||?, ?) WHERE id=?`, k, v, id); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := s.Relate(ctx, pane.Ref(), "captured", rec.Ref(), nil); err != nil {
			t.Fatal(err)
		}
		return rec
	}
	mine := add("ques-mine", map[string]any{"questionKind": "for_me", "direction": "from_user", "status": "answered"})
	asked := add("ques-asked", map[string]any{"questionKind": "for_me", "direction": "from_agent", "status": "open", "starred": true, "groupId": "g1"})
	read := add("qst-0a1b2c3d", map[string]any{"direction": "from_agent", "status": "open"})
	for range 2 {
		if err := seedDecisions(ctx, s); err != nil {
			t.Fatal(err)
		}
	}

	if got, _ := s.Get(ctx, mine.Ref()); got.StringProp("questionKind") != "my_question" || !got.UpdatedAt.Equal(mine.UpdatedAt) {
		t.Errorf("the owner's question became %v at %v", got.Props, got.UpdatedAt)
	}
	if got, _ := s.Get(ctx, read.Ref()); got.Kind != "question" || domain.NeedsAnswer(got) {
		t.Errorf("the text read off the screen became %s", got.Ref())
	}
	want := domain.Ref{Kind: "decision", ID: "ques-asked"}
	for _, ref := range []domain.Ref{want, asked.Ref()} { // the old name still works
		got, err := s.Get(ctx, ref)
		if err != nil || got.Ref() != want || !got.BoolProp("starred") || got.StringProp("groupId") != "g1" || !got.UpdatedAt.Equal(asked.UpdatedAt) {
			t.Errorf("%s gives %v, %v", ref, got, err)
		}
		rels, _ := s.Related(ctx, ref, "captured")
		if len(rels) != 1 || rels[0].To != want {
			t.Errorf("the links of %s are %v", ref, rels)
		}
	}
	if changes, _ := s.RecordHistory(ctx, want, 10); len(changes) != 2 {
		t.Errorf("the history must have the creation and one move, got %d changes", len(changes))
	}
	if left, _ := s.List(ctx, domain.Query{Kind: "question"}); len(left) != 2 {
		t.Errorf("%d questions left, want 2", len(left))
	}

	// Undo goes to the last thing the user did, and does not bring a second record back.
	if _, err := s.SetProperty(ByUser(ctx), asked.Ref(), "status", "answered"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Undo(ctx); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get(ctx, want); got.StringProp("status") != "open" {
		t.Errorf("undo left the status at %q", got.StringProp("status"))
	}
	if left, _ := s.List(ctx, domain.Query{Kind: "question"}); len(left) != 2 {
		t.Errorf("undo left %d questions, want 2", len(left))
	}
}
