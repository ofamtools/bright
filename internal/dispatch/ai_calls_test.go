package dispatch

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/workers"
	"ofam.dev/o-agentkit/checker"
)

func lastCall(t *testing.T, r *messageRig) domain.AICall {
	t.Helper()
	calls, err := r.st.AICalls(t.Context(), 1)
	if err != nil || len(calls) == 0 {
		t.Fatal("no call was written down", err)
	}
	call, err := r.d.AICall(t.Context(), calls[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	return call
}

func TestAskAIWritesDownEachCall(t *testing.T) {
	const secret = "password=hunter2hunter2"
	r := newMessageRig(t)
	req := workers.AgentSummaryRequest{Harness: "claude", Model: "haiku", Prompt: "Read this: " + secret, Timeout: time.Minute}
	answers := func(resp workers.AgentSummaryResponse, err error) workers.AgentRunner {
		return func(context.Context, workers.AgentSummaryRequest) (workers.AgentSummaryResponse, error) {
			return resp, err
		}
	}
	good := workers.AgentSummaryResponse{Stdout: `{"result":"yes","total_cost_usd":0.02,"usage":{"input_tokens":10,"cache_creation_input_tokens":200,"cache_read_input_tokens":3000,"output_tokens":50}}`, Harness: "claude", OnPlan: true}
	bad := errors.New("not usable")
	for name, tc := range map[string]struct {
		run    workers.AgentRunner
		read   error
		secret bool
		state  string
		err    string
	}{
		"done":     {run: answers(good, nil), state: domain.AIDone},
		"unusable": {run: answers(good, nil), read: bad, state: domain.AIFailed, err: "not usable"},
		"failed":   {run: answers(workers.AgentSummaryResponse{ExitCode: 1}, errors.New("exit 1: "+secret)), state: domain.AIFailed, err: "exit 1"},
		"late":     {run: answers(workers.AgentSummaryResponse{}, context.DeadlineExceeded), state: domain.AIFailed, err: "in time"},
		"message":  {run: answers(workers.AgentSummaryResponse{Stdout: "about the budget", ExitCode: 2}, errors.New("the budget")), secret: true, state: domain.AIFailed, err: "with an error (2)"},
	} {
		t.Run(name, func(t *testing.T) {
			_, _ = workers.AskAI(t.Context(), r.st, tc.run, req, workers.AICall{Kind: domain.AITopics, About: "a turn", Secret: tc.secret,
				Read: func(workers.AgentSummaryResponse) (string, error) { return "one thing", tc.read }})
			call := lastCall(t, r)
			if call.State != tc.state || !strings.Contains(call.Error, tc.err) || call.StartedBy != "Mabuchii" || call.EndedAt.IsZero() || (call.Result != "") != (tc.state == domain.AIDone) {
				t.Errorf("%+v", call)
			}
			if tc.state == domain.AIDone && (call.AnswerText() != "yes" || call.TokensIn != 3210 || call.TokensOut != 50 || call.PriceText() != "would cost $0.020 at API prices · runs on your plan" || call.Result != "one thing") {
				t.Errorf("%+v", call)
			}
			texts := call.Rules + call.Question + call.Answer + call.Error
			if strings.Contains(texts, "hunter2") {
				t.Errorf("a secret is kept: %s", texts)
			}
			if tc.secret && (call.Question+call.Answer != "" || strings.Contains(texts, "budget") || call.TextState != domain.AITextNever) {
				t.Errorf("the text of a message is kept: %+v", call)
			}
		})
	}
	r.set("setting", domain.AITextDaysSetting, "value", 0)
	_, _ = workers.AskAI(t.Context(), r.st, answers(good, nil), req, workers.AICall{Kind: domain.AITopics})
	if call := lastCall(t, r); call.Question+call.Answer != "" || call.State != domain.AIDone {
		t.Errorf("0 days keeps no texts: %+v", call)
	}
}

// waits is a model that never answers.
func waits(ctx context.Context, _ workers.AgentSummaryRequest) (workers.AgentSummaryResponse, error) {
	<-ctx.Done()
	return workers.AgentSummaryResponse{}, ctx.Err()
}

func TestStopAnAICall(t *testing.T) {
	r := newMessageRig(t)
	done := make(chan error, 1)
	go func() {
		_, err := workers.AskAI(t.Context(), r.st, waits, workers.AgentSummaryRequest{}, workers.AICall{Kind: domain.AITopics})
		done <- err
	}()
	var id int64
	for range 500 {
		if view, _ := r.d.AIOverview(t.Context(), 5); view.Running == 1 {
			id = view.Calls[0].ID
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	r.must(true, "helper.stop", map[string]any{"number": id})
	if err := <-done; !errors.Is(err, workers.ErrAIStopped) {
		t.Fatal(err)
	}
	if call := lastCall(t, r); call.State != domain.AIStopped {
		t.Errorf("%+v", call)
	}
	if res := r.must(true, "helper.stop", map[string]any{"number": id}); !strings.Contains(res.Message, "not run any more") {
		t.Error(res.Message)
	}
}

func TestAgentCannotStopTheCheckOfAMessage(t *testing.T) {
	r := newMessageRig(t)
	now := time.Now()
	id, err := r.st.BeginAICall(t.Context(), domain.AICall{Kind: domain.AIMessageCheck, StartedAt: now, Deadline: now.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.run(t.Context(), false, "helper.stop", map[string]any{"number": id}); err == nil || r.st.AICallShouldStop(t.Context(), id) {
		t.Error("an agent stopped the check", err)
	}
	r.must(true, "helper.stop", map[string]any{"number": id})
	if !r.st.AICallShouldStop(t.Context(), id) {
		t.Error("the owner can stop it")
	}
}

func TestCallsThatMabuchiiNeverFinished(t *testing.T) {
	r := newMessageRig(t)
	ctx, quit := context.WithCancel(t.Context())
	quit()
	_, _ = workers.AskAI(ctx, r.st, waits, workers.AgentSummaryRequest{}, workers.AICall{Kind: domain.AISummary})
	if call := lastCall(t, r); call.State != domain.AIUnfinished || call.Error != workers.AILost {
		t.Errorf("Mabuchii quit: %+v", call)
	}
	now := time.Now()
	for name, c := range map[string]domain.AICall{
		"the process is gone": {PID: 1 << 30, Deadline: now.Add(time.Hour)},
		"it ran too long":     {Deadline: now.Add(-time.Minute)},
	} {
		c.Kind, c.StartedAt = domain.AISummary, now
		if _, err := r.st.BeginAICall(t.Context(), c); err != nil {
			t.Fatal(err)
		}
		if call := lastCall(t, r); call.State != domain.AIUnfinished {
			t.Errorf("%s: %+v", name, call)
		}
	}
}

// Each of the four ways to ask a model writes its call down, and says what it was for.
func TestEveryKindIsWrittenDown(t *testing.T) {
	r := newMessageRig(t)
	t.Cleanup(workers.SetSummaryAgentRunner(func(context.Context, workers.AgentSummaryRequest) (workers.AgentSummaryResponse, error) {
		return workers.AgentSummaryResponse{Stdout: `{"result":"hold"}`}, nil
	}))
	turn, err := r.st.Create(t.Context(), "turn", "", map[string]any{"prompt": "Private words", "response": "Done.", "paneId": "p1", "status": "answered"})
	if err != nil {
		t.Fatal(err)
	}
	message, _ := r.st.Create(t.Context(), "message", "", map[string]any{"title": "Private words", "from": "Sender", "paneId": "p1"})

	if verdict := r.d.askClaude(t.Context(), "Private words", message); verdict != checker.Hold {
		t.Errorf("the verdict is %q", verdict)
	}
	check := lastCall(t, r)
	if check.Result != "held it" || check.Kind != domain.AIMessageCheck || check.About != "a message from “Sender” to “Worker”" || check.Question != "" {
		t.Errorf("%+v", check)
	}
	if shown := r.must(false, "helper.show", map[string]any{"number": check.ID}).Data.(domain.AICall); shown.Result != "only for the owner" {
		t.Errorf("an agent reads the verdict: %+v", shown)
	}

	_, _ = workers.AskForTopics(t.Context(), r.st, "Private words", r.courier.topics.CallForTurns(t.Context(), []domain.Record{turn}, func(string) (string, error) { return "sorted a turn", nil }))
	if call := lastCall(t, r); call.Kind != domain.AITopics || call.About != "a turn in “Worker”" || call.Result != "sorted a turn" {
		t.Errorf("%+v", call)
	}
	_, _, _, _ = r.courier.sums.AskTurn(t.Context(), workers.LoadSummaryConfig(t.Context(), r.st), turn, "p1", nil)
	if call := lastCall(t, r); call.Kind != domain.AITurnSummary || call.About != "a turn in “Worker”" || call.Refs[0] != turn.Ref() {
		t.Errorf("%+v", call)
	}
	r.set("setting", "summary.mode", "value", domain.SummaryModeAgent)
	r.must(true, "summary.refresh", map[string]any{"scope": "pane", "targetId": "p1"})
	if call := lastCall(t, r); call.Kind != domain.AISummary || call.About != "the pane “Worker”" || call.StartedBy == "Mabuchii" {
		t.Errorf("%+v", call)
	}
}

func TestStoppedTopicsAreNotTriedAgain(t *testing.T) {
	r := newTopicRig(t)
	asked := 0
	r.sorter.SetAsker(func(context.Context, string, workers.AICall) (string, error) {
		asked++
		return "", workers.ErrAIStopped
	})
	turn := r.turn("The export makes a zip.", nil)
	_ = r.sorter.SortTurns(t.Context(), []domain.Record{turn})
	left, err := r.st.TurnsToSort(t.Context(), time.Now().Add(-time.Hour), time.Now().Add(time.Hour), 10)
	if err != nil || len(left) != 0 || asked != 1 {
		t.Errorf("%d turns wait again, asked %d times, %v", len(left), asked, err)
	}
}
