package dispatch_test

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

// With collecting from the screen off, what is asked through an action is saved as before.
func TestAskedQuestionsDoNotNeedScreenCollecting(t *testing.T) {
	f := newPromptFixture(t, false)
	if _, err := f.st.Patch(t.Context(), domain.Ref{Kind: "setting", ID: domain.ScreenQuestionsSetting}, map[string]any{"value": false}); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"question.ask", "decision.ask"} {
		res, err := f.disp.Execute(t.Context(), action, map[string]any{"title": "Ship it today?", "choices": []any{"Today", "Monday"}})
		if err != nil {
			t.Fatalf("%s: %v", action, err)
		}
		if rec, ok := res.Data.(domain.Record); !ok || rec.Title() != "Ship it today?" || rec.StringProp("status") != "open" {
			t.Errorf("%s saved %v", action, res.Data)
		}
	}
}
