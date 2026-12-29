package dispatch

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/transcript/faketalk"
	"ofam.dev/mabuchii/internal/workers"
)

type summaryRig struct {
	*messageRig
	asked []workers.AgentSummaryRequest
	reply func() (string, error)
}

func newSummaryRig(t *testing.T) *summaryRig {
	r := &summaryRig{messageRig: newMessageRig(t)}
	r.reply = func() (string, error) {
		return `{"is_error":false,"total_cost_usd":0.002,"result":"{\"headline\":\"The export makes a zip\",\"tags\":[\"export\"]}"}`, nil
	}
	t.Cleanup(workers.SetSummaryAgentRunner(func(_ context.Context, req workers.AgentSummaryRequest) (workers.AgentSummaryResponse, error) {
		r.asked = append(r.asked, req)
		out, err := r.reply()
		return workers.AgentSummaryResponse{Stdout: out}, err
	}))
	r.set("setting", "summary.mode", "value", "agent")
	r.set("setting", "summary.harness", "value", "claude")
	return r
}

func (r *summaryRig) turn(id string, more map[string]any) domain.Record {
	r.t.Helper()
	props := agentTurn(map[string]any{"prompt": "Please do the export", "response": "It makes a zip.", "paneId": "p1", "status": "done"})
	for k, v := range more {
		props[k] = v
	}
	rec, err := r.st.Create(r.t.Context(), "turn", id, props)
	if err != nil {
		r.t.Fatal(err)
	}
	return rec
}

// after runs the summarizer until nothing waits, some time from now.
func (r *summaryRig) after(wait time.Duration) {
	ctx, now := store.Automatic(r.t.Context()), time.Now().Add(wait)
	for range 10 {
		if did, _ := r.courier.sums.Round(ctx, now); !did {
			return
		}
	}
}

// summary is the answer in the summary of a turn.
func (r *summaryRig) summary(id string) string {
	rec, _ := r.st.Get(r.t.Context(), domain.Ref{Kind: "turn", ID: id})
	return domain.SummaryAnswer(rec)
}

func TestEachTurnGetsOneSummaryOfItsPromptAndAnswer(t *testing.T) {
	r := newSummaryRig(t)
	home := filepath.Dir(r.st.Path())
	t.Setenv("HOME", home)
	talk := faketalk.New(t, home, "s1")
	talk.Ask("q1", "Please do the export", time.Now())
	talk.Answer("m1", "It makes a zip. "+strings.Repeat("More of it. ", 2000)+"THE END")
	// The record has the end of the answer off the screen, and the agent's file all of it.
	for ref, props := range map[domain.Ref]map[string]any{
		{Kind: "task", ID: "tk"}: {"title": "Export"},
		{Kind: "lane", ID: "ln"}: {"title": "Zip", "laneStatus": "running", "taskId": "tk"},
	} {
		if _, err := r.st.Create(t.Context(), ref.Kind, ref.ID, props); err != nil {
			t.Fatal(err)
		}
	}
	r.turn("whole", map[string]any{"taskId": "tk", "laneId": "ln", "response": "-- INSERT -- 60%", "captureSource": "vt", "transcriptPath": talk.Path(), "promptId": "q1"})
	r.turn("later", map[string]any{"response": "-- INSERT --", "captureSource": "vt", "textState": "screen"})
	r.turn("shell", map[string]any{"harness": "shell"})
	r.turn("old", nil)
	r.set("turn", "old", "createdAt", "2026-01-01T00:00:00Z")

	if r.after(0); len(r.asked) != 0 {
		t.Fatal("it did not wait for the turn to stay unchanged")
	}
	r.after(time.Minute)
	if len(r.asked) != 1 || r.summary("whole") != "The export makes a zip" {
		t.Fatalf("%d calls, summary %q", len(r.asked), r.summary("whole"))
	}
	got := r.asked[0]
	if !strings.Contains(got.Prompt, "Response:\nIt makes a zip.") || !strings.Contains(got.Prompt, "THE END") ||
		strings.Contains(got.Prompt, "INSERT") || strings.Contains(got.Prompt, "Worker") || len(got.Prompt) > 12000 {
		t.Errorf("the model got %d bytes: %.900s", len(got.Prompt), got.Prompt)
	}
	if got.System == "" || got.Model != "haiku" {
		t.Errorf("asked %q with the system text %q", got.Model, got.System)
	}
	for ref, want := range map[domain.Ref]bool{{Kind: "turn", ID: "whole"}: true, {Kind: "task", ID: "tk"}: false, {Kind: "lane", ID: "ln"}: false} {
		if rec, err := r.st.Get(t.Context(), ref); err != nil || rec.HasTag("export") != want {
			t.Errorf("%s has the tags %v (%v)", ref, rec.Tags(), err)
		}
	}

	// The real answer arrives, and somebody clears a summary: only the first makes a new one.
	r.set("turn", "whole", "summary", "")
	_, _ = r.st.Patch(t.Context(), domain.Ref{Kind: "turn", ID: "later"}, map[string]any{"response": "Done.", "captureSource": "hook", "textState": "whole"})
	r.after(time.Minute)
	if len(r.asked) != 2 || r.summary("later") == "" || r.summary("whole")+r.summary("shell")+r.summary("old") != "" {
		t.Errorf("%d calls; later %q, shell %q, old %q", len(r.asked), r.summary("later"), r.summary("shell"), r.summary("old"))
	}
}

func TestSummariesRestAndHaveALimit(t *testing.T) {
	r := newSummaryRig(t)
	good := r.reply
	r.turn("one", nil)
	r.reply = func() (string, error) { return "", errors.New("the login is gone") }
	r.after(time.Minute)
	r.after(2 * time.Minute)
	if len(r.asked) != 1 {
		t.Fatalf("%d calls while the model rests", len(r.asked))
	}
	r.reply = func() (string, error) { return "no JSON", nil }
	for i := range 6 {
		r.after(time.Duration(i+2) * 15 * time.Minute)
	}
	if len(r.asked) != 4 || r.summary("one") != "" {
		t.Fatalf("%d calls for a turn that fails, summary %q", len(r.asked), r.summary("one"))
	}

	r.reply = good
	r.courier.sums.ResetRest()
	r.turn("two", nil)
	r.turn("three", nil)
	r.set("setting", domain.SummariesPerHourSetting, "value", 5) // four were used
	if r.after(time.Minute); len(r.asked) != 5 || r.summary("two") == "" || r.summary("three") != "" {
		t.Errorf("%d calls with a limit of 5", len(r.asked))
	}
	// Without a model there is no limit, and no call.
	r.set("setting", "summary.mode", "value", "heuristic")
	r.turn("four", nil)
	if r.after(time.Minute); len(r.asked) != 5 || r.summary("four") != "It makes a zip." || r.summary("three") != "" {
		t.Errorf("%d calls, four: %q, three: %q", len(r.asked), r.summary("four"), r.summary("three"))
	}
	r.set("setting", "summary.auto_summarize", "value", false)
	r.turn("five", nil)
	if r.after(time.Minute); r.summary("five") != "" {
		t.Error("a summary while they are off")
	}
}
