package dispatch

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestASummaryBeginsWithTheQuestionUnlessThatIsOff(t *testing.T) {
	r := newSummaryRig(t)
	stored := func(id string) string {
		rec, _ := r.st.Get(t.Context(), domain.Ref{Kind: "turn", ID: id})
		return rec.StringProp("summary")
	}
	r.reply = func() (string, error) {
		return `{"headline":"No, two builds wait.","summary":"Version 3 is in."}`, nil
	}
	several := domain.JoinAnswers("No, two builds wait for a slot.", "Version 3 is in.")
	r.turn("on", map[string]any{"overBy": "agent", "prompt": "is anything stuck?", "response": several})
	r.after(0)
	if got := stored("on"); got != "is anything stuck?\n\nNo, two builds wait.\nVersion 3 is in." {
		t.Fatalf("on: %q", got)
	}
	if ask := r.asked[0].Prompt; !strings.Contains(ask, "two builds wait for a slot") || !strings.Contains(ask, "write only the answer") {
		t.Errorf("the model got %s", ask)
	}
	// Mabuchii knows it as its own, so it makes it again when somebody asks.
	if mine, err := r.st.MabuchiiWrote(t.Context(), "on", stored("on")); err != nil || !mine {
		t.Errorf("not known as written by Mabuchii (%v)", err)
	}

	r.set("setting", domain.QuestionFirstSetting, "value", false)
	r.turn("off", map[string]any{"overBy": "agent", "prompt": "is it done?", "response": "Yes."})
	r.after(0)
	if got := stored("off"); got != "No, two builds wait.\nVersion 3 is in." {
		t.Errorf("off: %q", got)
	}
	if ask := r.asked[1].Prompt; strings.Contains(ask, "write only the answer") {
		t.Errorf("the model got %s", ask)
	}
}
