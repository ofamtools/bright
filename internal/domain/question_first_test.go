package domain

import (
	"strings"
	"testing"
)

func askedTurn(prompt, response string) Record {
	return Record{Kind: "turn", ID: "t", Props: map[string]any{"prompt": prompt, "response": response, "harness": "claude",
		"textState": TextWhole, "promptSource": FromHook, "captureSource": FromTranscript}}
}

func TestTheQuestionIsWhatTheOwnerWrote(t *testing.T) {
	long := "Why is it slow? " + strings.Repeat("log line ", 200) + "And who made it so?"
	for prompt, want := range map[string]string{
		"is anything stuck?":                                        "is anything stuck?",
		"First this.\n\n\n  Then that?\n":                           "First this.\nThen that?",
		"[From Worker] can you look?":                               "can you look?",
		"@/tmp/bright/attachments/a-shot.txt what is this?":         "what is this?",
		"/tmp/My\\ shot.png '/tmp/b.JPG'\n[Image #2] what is this?": "what is this?",
		"/tmp/work/notes.md\nis this right?":                        "is this right?",
		"/tmp/work/notes.md is wrong, isn't it?":                    "/tmp/work/notes.md is wrong, isn't it?",
		"/review the branch":                                        "/review the branch",
		"/tmp/only.png":                                             "/tmp/only.png",
		"":                                                          "",
	} {
		if got := TurnQuestion(askedTurn(prompt, "x")); got != want {
			t.Errorf("%q: %q", prompt, got)
		}
	}
	got := TurnQuestion(askedTurn(long, "x"))
	if len([]rune(got)) > questionLength+3 || !strings.HasPrefix(got, "Why is it slow? log") || !strings.HasSuffix(got, "line And who made it so?") {
		t.Errorf("a long prompt: %q", got)
	}
}

func TestASummaryGivesTheQuestionThenTheWholeAnswer(t *testing.T) {
	long := strings.Repeat("Nothing is stuck, two builds wait for a slot. ", 6) + "END"
	turn := askedTurn("is anything stuck?", JoinAnswers("No.\nTwo builds wait.", "Version 3 is in."))
	made := QuestionFirstSummary(turn, AgentSummaryOutput{Headline: long, Summary: "Version 3 is in."})
	if want := "is anything stuck?\n\n" + long + "\nVersion 3 is in."; made != want {
		t.Errorf("%q", made)
	}
	if got := QuestionFirstWithoutModel(turn); got != "is anything stuck?\n\nNo.\nTwo builds wait.\nVersion 3 is in." {
		t.Errorf("without a model: %q", got)
	}
	if got := QuestionFirstSummary(askedTurn("", "x"), AgentSummaryOutput{Headline: "No."}); got != "No." {
		t.Errorf("no prompt: %q", got)
	}
	// A place with one line, and the report of a pane, tell the answer.
	turn.Props["summary"] = made
	if got := InLine(turn, "summary", made); got != long+" Version 3 is in." || turnSays(turn)[0] != long {
		t.Errorf("in one line: %q", got)
	}
	turn.Props["summary"] = "My words.\n\nIn two parts."
	if got := SummaryAnswer(turn); got != "My words.\n\nIn two parts." {
		t.Errorf("a summary without the question became %q", got)
	}
	if got := FormatAgentTurnSummary(AgentSummaryOutput{Headline: long}); got != long {
		t.Errorf("cut before it is saved: %q", got)
	}
}

func TestTheModelGetsTheFirstReplyOfALongTurn(t *testing.T) {
	response := "It is the tax lookup." + strings.Repeat(" More.", 900)
	for range 9 {
		response = JoinAnswers(response, strings.Repeat("Still at work. ", 90)+"!")
	}
	got := RenderTurnSummaryContext(askedTurn("why?", JoinAnswers(response, "Version 3 is in.")))
	if !strings.Contains(got, "It is the tax lookup.") || !strings.HasSuffix(got, "Version 3 is in.") || len(got) > summaryAnswerLength+200 {
		t.Errorf("%d bytes: %.200s", len(got), got)
	}
}
