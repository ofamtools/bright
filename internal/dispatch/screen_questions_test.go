package dispatch_test

import (
	"testing"

	"bright/internal/domain"
)

// With collecting from the screen off, as it is at first, what is asked through an action is
// saved as before.
func TestAskedQuestionsDoNotNeedScreenCollecting(t *testing.T) {
	f := newPromptFixture(t, false)
	if rec, err := f.st.Get(t.Context(), domain.Ref{Kind: "setting", ID: domain.ScreenQuestionsSetting}); err != nil || rec.BoolProp("value") {
		t.Fatalf("the setting is not off at first: %v %v", rec.Props, err)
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
