package dispatch

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// says makes the model give a summary of these words with these tags.
func (r *summaryRig) says(headline string, tags ...string) {
	r.reply = func() (string, error) {
		return fmt.Sprintf(`{"result":"{\"headline\":\"%s\",\"tags\":[\"%s\"]}"}`, headline, strings.Join(tags, `\",\"`)), nil
	}
}

func (r *summaryRig) patch(id string, props map[string]any) {
	r.t.Helper()
	if _, err := r.st.Patch(r.t.Context(), domain.Ref{Kind: "turn", ID: id}, props); err != nil {
		r.t.Fatal(err)
	}
}

func TestSummaryWaitsForTheHelpersOfTheAgentAndNotForTheClock(t *testing.T) {
	r := newSummaryRig(t)
	r.turn("waits", map[string]any{"hookOpen": true})
	if r.after(100 * time.Hour); len(r.asked) != 0 {
		t.Fatal("a summary while helpers of the agent still run")
	}
	r.patch("waits", map[string]any{"hookOpen": false, "overBy": "agent"})
	if r.after(0); len(r.asked) != 1 || r.summary("waits") == "" {
		t.Errorf("%d calls after the agent said that nothing goes on", len(r.asked))
	}
}

func TestTheSameAnswerIsSummarizedOnce(t *testing.T) {
	r := newSummaryRig(t)
	r.turn("one", map[string]any{"sessionId": "s", "promptId": "a", "overBy": "next"})
	r.turn("two", map[string]any{"sessionId": "s", "promptId": "a", "overBy": "agent", "prompt": "And quickly please"})
	r.turn("else", map[string]any{"sessionId": "another", "overBy": "agent"})
	r.turn("with", map[string]any{"sessionId": "s", "overBy": "agent", "answeredWith": "one", "response": "Other words."})
	r.after(0)
	if len(r.asked) != 2 || r.summary("one") == "" || r.summary("else") == "" || r.summary("two")+r.summary("with") != "" {
		t.Errorf("%d calls; one %q, two %q, else %q, with %q", len(r.asked), r.summary("one"), r.summary("two"), r.summary("else"), r.summary("with"))
	}
}

func TestSummaryIsMadeAgainWhenTheTurnWentOn(t *testing.T) {
	r := newSummaryRig(t)
	r.says("It began", "export", "zip")
	r.turn("t", map[string]any{"overBy": "agent", "tags": []string{"mine"}})
	hand := r.turn("hand", map[string]any{"overBy": "agent", "sessionId": "x", "prompt": "By hand please"})
	r.after(0)
	r.patch("t", map[string]any{"starred": true}) // a change, but not of the answer
	if r.after(0); len(r.asked) != 2 {
		t.Fatalf("%d calls for two turns", len(r.asked))
	}
	goesOn := func(id string, n int) {
		rec, _ := r.st.Get(t.Context(), domain.Ref{Kind: "turn", ID: id})
		r.patch(id, map[string]any{"response": domain.JoinAnswers(rec.StringProp("response"), fmt.Sprintf("Part %d is in.", n))})
	}
	r.must(true, "turn.summarize", map[string]any{"id": hand.ID})
	byHand := r.summary("hand")
	goesOn("hand", 1)

	r.says("It is done", "zip", "ready")
	goesOn("t", 1)
	r.after(0)
	rec, _ := r.st.Get(t.Context(), domain.Ref{Kind: "turn", ID: "t"})
	if len(r.asked) != 3 || r.summary("t") != "It is done" || r.summary("hand") != byHand {
		t.Fatalf("%d calls, %q, by hand %q", len(r.asked), r.summary("t"), r.summary("hand"))
	}
	if last := r.asked[2].Prompt; !strings.Contains(last, "It makes a zip.") || !strings.Contains(last, "Part 1 is in.") {
		t.Errorf("not the whole answer: %s", last)
	}
	if !rec.HasTag("mine") || !rec.HasTag("zip") || !rec.HasTag("ready") || rec.HasTag("export") {
		t.Errorf("tags: %v", rec.Tags())
	}
	if call := lastCall(t, r.messageRig); !strings.HasSuffix(call.About, "made again: the turn went on") {
		t.Errorf("the Helpers page says %q", call.About)
	}
	for n := 2; n < 6; n++ {
		goesOn("t", n)
		r.after(0)
	}
	if len(r.asked) != 4 {
		t.Errorf("%d calls: one summary and two more are the limit", len(r.asked)-1)
	}
	r.patch("t", map[string]any{"summary": "My own words"})
	r.set("setting", domain.SummaryRemakesSetting, "value", 9)
	goesOn("t", 6)
	if r.after(0); r.summary("t") != "My own words" {
		t.Errorf("a summary written by hand became %q", r.summary("t"))
	}
}

func TestAnEqualAnswerToAnotherPromptGetsItsSummary(t *testing.T) {
	r := newSummaryRig(t)
	r.turn("one", map[string]any{"sessionId": "s", "promptId": "a", "overBy": "agent"})
	r.reply = func() (string, error) { return "no summary", nil }
	r.after(0) // this call fails
	r.says("Fine")
	r.turn("two", map[string]any{"sessionId": "s", "promptId": "b", "overBy": "agent"})
	r.turn("three", map[string]any{"sessionId": "s", "promptId": "c", "overBy": "agent"})
	r.turn("copy", map[string]any{"sessionId": "s", "promptId": "b", "overBy": "agent"})
	r.after(0)
	if len(r.asked) != 3 || r.summary("two") == "" || r.summary("three") == "" || r.summary("copy") != "" {
		t.Errorf("%d calls; two %q, three %q, copy %q", len(r.asked), r.summary("two"), r.summary("three"), r.summary("copy"))
	}
}

func TestATagThatWasTakenOffStaysOff(t *testing.T) {
	r := newSummaryRig(t)
	r.says("First", "export", "zip")
	r.turn("t", map[string]any{"overBy": "agent"})
	r.after(0)
	r.patch("t", map[string]any{"tags": []string{"zip"}})
	for n := 1; n < 3; n++ {
		r.patch("t", map[string]any{"response": fmt.Sprintf("Part %d is in.", n)})
		r.after(0)
	}
	rec, _ := r.st.Get(t.Context(), domain.Ref{Kind: "turn", ID: "t"})
	if len(r.asked) != 3 || rec.HasTag("export") || !rec.HasTag("zip") {
		t.Errorf("%d calls, tags %v", len(r.asked), rec.Tags())
	}
}
