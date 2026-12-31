package dispatch

import (
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// again asks for a new summary, and gives the answer or the reason against it.
func (r *summaryRig) again(id string) string {
	r.t.Helper()
	res, err := r.d.Execute(r.t.Context(), "turn.summarize_again", map[string]any{"id": id})
	if err != nil {
		return err.Error()
	}
	return res.Message
}

// asInOldTimes makes a turn whose summary is from before Mabuchii kept its text and its tags.
func (r *summaryRig) asInOldTimes(id string, tags ...string) {
	r.t.Helper()
	r.says("Old", tags...)
	r.turn(id, map[string]any{"overBy": "agent", "sessionId": id, "tags": []string{"mine"}})
	r.after(0)
	db, err := sql.Open("sqlite", r.st.Path())
	if err != nil {
		r.t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`UPDATE summary_calls SET summary='', tags='[]', answer='', session='' WHERE turn_id=?`, id); err != nil {
		r.t.Fatal(err)
	}
}

func (r *summaryRig) tags(id string) string {
	rec, _ := r.st.Get(r.t.Context(), domain.Ref{Kind: "turn", ID: id})
	return strings.Join(rec.Tags(), " ")
}

func TestAnOldSummaryIsMadeAgainWhenAsked(t *testing.T) {
	r := newSummaryRig(t)
	r.asInOldTimes("t", "export", "zip", "slow")
	r.patch("t", map[string]any{"tags": []string{"zip", "slow"}}) // “export” and “mine” were taken off
	if r.after(0); len(r.asked) != 1 {
		t.Fatalf("%d calls before anybody asked", len(r.asked))
	}
	if said := r.again("t"); !strings.Contains(said, "makes this summary again") || r.summary("t") != "Old" {
		t.Fatalf("it said %q, summary %q", said, r.summary("t"))
	}
	r.says("New", "export", "zip", "mine", "fresh")
	r.after(0)
	if len(r.asked) != 2 || r.summary("t") != "New" || r.tags("t") != "fresh zip" {
		t.Fatalf("%d calls, summary %q, tags %q", len(r.asked), r.summary("t"), r.tags("t"))
	}
	if call := lastCall(t, r.messageRig); !strings.Contains(call.About, "made again: asked for by ") || call.StartedBy == "Mabuchii" {
		t.Errorf("the Helpers page says %q, by %q", call.About, call.StartedBy)
	}

	// The agent goes on: Mabuchii makes the next ones by itself, and a tag that was taken off stays off.
	for _, words := range []string{"More", "Most"} {
		r.says(words, "export", "mine", "fresh")
		r.patch("t", map[string]any{"response": words + " of it is in."})
		if r.after(0); r.summary("t") != words || r.tags("t") != "fresh" {
			t.Errorf("after the turn went on: %q with the tags %q", r.summary("t"), r.tags("t"))
		}
	}
}

func TestASummaryIsNotMadeAgain(t *testing.T) {
	r := newSummaryRig(t)
	r.asInOldTimes("edited", "zip")
	r.asInOldTimes("late", "zip")
	r.patch("edited", map[string]any{"summary": "My own words"})
	r.turn("works", map[string]any{"overBy": "agent", "hookOpen": true})
	r.turn("silent", map[string]any{"overBy": "agent", "response": ""})
	r.again("late")
	r.patch("late", map[string]any{"summary": "Mine too"}) // after it was asked for
	for id, want := range map[string]string{"edited": "by hand", "works": "still at work", "silent": "no finished answer"} {
		if said := r.again(id); !strings.Contains(said, want) {
			t.Errorf("%s: %q", id, said)
		}
	}
	r.set("setting", domain.OffLimitsSetting, "value", "claude")
	r.asInOldTimes("blocked")
	if said := r.again("blocked"); !strings.Contains(said, "Off limits") {
		t.Errorf("a program that is off limits: %q", said)
	}
	r.set("setting", domain.OffLimitsSetting, "value", "")
	r.set("setting", "summary.auto_summarize", "value", false)
	before := len(r.asked)
	if r.after(0); len(r.asked) != before || r.summary("edited") != "My own words" || r.summary("late") != "Mine too" {
		t.Errorf("%d calls, %q and %q", len(r.asked)-before, r.summary("edited"), r.summary("late"))
	}
}

func TestAskedSummariesWaitForTheLimitAndKeepTheOldText(t *testing.T) {
	r := newSummaryRig(t)
	r.asInOldTimes("one", "zip")
	r.asInOldTimes("two", "zip")
	r.set("setting", "summary.auto_summarize", "value", false) // what was asked for is made anyway
	r.set("setting", domain.SummariesPerHourSetting, "value", 2)
	first, second := r.again("one"), r.again("two")
	if !strings.Contains(first, "The 2 calls of this hour are used, so it goes on at ") || !strings.Contains(second, "One other goes first") {
		t.Errorf("it said %q and %q", first, second)
	}
	if said := r.again("one"); !strings.Contains(said, "in the line already") {
		t.Errorf("asked twice: %q", said)
	}
	if r.after(0); len(r.asked) != 2 {
		t.Fatalf("%d calls with a limit of 2", len(r.asked))
	}
	// A model that has a problem of its own does not use up the tries.
	r.reply = func() (string, error) { return "", errors.New("the login is gone") }
	r.after(61 * time.Minute)
	r.reply = func() (string, error) { return "no JSON", nil }
	for _, wait := range []time.Duration{3 * time.Hour, 5 * time.Hour, 7 * time.Hour, 9 * time.Hour} {
		r.after(wait)
	}
	if len(r.asked) != 9 || r.summary("one") != "Old" || r.tags("one") != "mine zip" {
		t.Errorf("%d calls: one without a login and three for each of two turns; summary %q, tags %q", len(r.asked)-2, r.summary("one"), r.tags("one"))
	}
}

func TestAnOldSummaryComesBackFromTheHistory(t *testing.T) {
	r := newSummaryRig(t)
	r.asInOldTimes("t", "zip")
	r.again("t")
	r.says("New", "zip")
	r.after(0)
	ref := domain.Ref{Kind: "turn", ID: "t"}
	steps, err := r.st.RecordHistory(t.Context(), ref, 30)
	if err != nil {
		t.Fatal(err)
	}
	cur, err := r.st.Get(t.Context(), ref)
	if err != nil {
		t.Fatal(err)
	}
	answerOf := func(rec domain.Record) string {
		if rec.StringProp("prompt") == "" {
			rec = rec.Clone()
			rec.Props["prompt"] = cur.Props["prompt"]
		}
		return domain.SummaryAnswer(rec)
	}
	undid := false
	for _, step := range steps {
		if answerOf(step.After) == "New" && answerOf(step.Before) == "Old" {
			if _, err := r.st.UndoFieldChange(t.Context(), ref, step.Seq, "summary"); err != nil {
				t.Fatal(err)
			}
			undid = true
		}
	}
	if !undid {
		t.Fatalf("did not find Old -> New summary change in history: %+v", steps)
	}
	r.patch("t", map[string]any{"response": "It went on."})
	if r.after(0); r.summary("t") != "Old" {
		t.Fatalf("Mabuchii replaced what was taken back by %q", r.summary("t"))
	}
	r.again("t") // it is still a text of Mabuchii, so asking for a new one is fine
	if r.after(0); r.summary("t") != "New" {
		t.Errorf("after it was asked for once more: %q", r.summary("t"))
	}
}

func TestATurnMarkedAsReadOffTheScreenIsWholeWhenAHookGaveItsTexts(t *testing.T) {
	r := newSummaryRig(t)
	r.set("setting", "feed.summary_debounce_sec", "value", 3600) // what a hook gave does not wait for it
	for _, status := range []string{"answered", "working"} {
		r.asInOldTimes(status)
		r.patch(status, map[string]any{"textState": "screen", "status": status})
		if said := r.again(status); !strings.Contains(said, "makes this summary again") {
			t.Errorf("%s: %q", status, said)
		}
		r.says("New")
		if r.after(0); r.summary(status) != "New" {
			t.Errorf("%s: it was accepted, and the summary is %q", status, r.summary(status))
		}
	}
	r.asInOldTimes("screen")
	r.patch("screen", map[string]any{"textState": "screen", "status": "answered", "captureSource": "vt"})
	r.set("setting", "feed.summary_debounce_sec", "value", 0)
	if said := r.again("screen"); !strings.Contains(said, "no finished answer") {
		t.Errorf("a text off the screen: %q", said)
	}
	if r.after(0); r.summary("screen") != "Old" {
		t.Errorf("a text off the screen has the summary %q", r.summary("screen"))
	}
}
