package domain

import (
	"strings"
	"testing"
	"time"
)

// The last reply is the answer; the earlier ones are counted, and open with their times.
func TestTheLastReplyIsTheAnswer(t *testing.T) {
	response := JoinAnswers(JoinAnswers("I start the build.", "The build runs."), "Done: 3 files changed.")
	if got := Replies(response); len(got) != 3 || LastReply(response) != "Done: 3 files changed." {
		t.Fatalf("replies %q, last %q", got, LastReply(response))
	}
	at := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)
	turn := Record{ID: "t", Kind: "turn", Props: map[string]any{"response": response}}
	for i := range 3 {
		turn.Props[ReplyTimesProp] = AddReplyTime(turn, at.Add(time.Duration(i)*time.Minute))
	}
	closed := WithLastReply(turn)
	if closed.StringProp("response") != "Done: 3 files changed." || !strings.Contains(closed.StringProp(EarlierRepliesProp), "2 earlier replies") {
		t.Errorf("closed: %v", closed.Props)
	}
	opened := WithEarlierReplies(turn)
	open := opened.StringProp("response")
	second := "*Reply 2 of 3 · " + at.Add(time.Minute).Local().Format("15:04") + "*\n\nThe build runs."
	last := "*Answer · " + at.Add(2*time.Minute).Local().Format("15:04") + "*\n\nDone: 3 files changed."
	if !strings.Contains(open, second) || !strings.HasSuffix(open, last) || strings.Contains(open, "Continued") || AnswerOf(opened) != "Done: 3 files changed." {
		t.Errorf("open: %q", open)
	}
	if closed.StringProp(EarlierShortProp) != "+2 earlier" {
		t.Errorf("a short answer says %q", closed.StringProp(EarlierShortProp))
	}
	if turn.StringProp("response") != response {
		t.Error("the record was changed")
	}
	one := Record{Props: map[string]any{"response": "Only this."}}
	if got := WithLastReply(one); got.StringProp(EarlierRepliesProp) != "" || got.StringProp("response") != "Only this." {
		t.Errorf("one reply: %v", got.Props)
	}
}
