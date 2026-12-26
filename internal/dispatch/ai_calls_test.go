package dispatch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"bright/internal/checker"
	"bright/internal/domain"
	"bright/internal/store"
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
	req := AgentSummaryRequest{Harness: "claude", Model: "haiku", Prompt: "Read this: " + secret, Timeout: time.Minute}
	answers := func(resp AgentSummaryResponse, err error) AgentRunner {
		return func(context.Context, AgentSummaryRequest) (AgentSummaryResponse, error) { return resp, err }
	}
	good := AgentSummaryResponse{Stdout: `{"result":"yes","total_cost_usd":0.02,"usage":{"input_tokens":10,"cache_creation_input_tokens":200,"cache_read_input_tokens":3000,"output_tokens":50}}`, Harness: "claude", OnPlan: true}
	bad := errors.New("not usable")
	for name, tc := range map[string]struct {
		run    AgentRunner
		read   error
		secret bool
		state  string
		err    string
	}{
		"done":     {run: answers(good, nil), state: domain.AIDone},
		"unusable": {run: answers(good, nil), read: bad, state: domain.AIFailed, err: "not usable"},
		"failed":   {run: answers(AgentSummaryResponse{ExitCode: 1}, errors.New("exit 1: "+secret)), state: domain.AIFailed, err: "exit 1"},
		"late":     {run: answers(AgentSummaryResponse{}, context.DeadlineExceeded), state: domain.AIFailed, err: "in time"},
		"message":  {run: answers(AgentSummaryResponse{Stdout: "about the budget", ExitCode: 2}, errors.New("the budget")), secret: true, state: domain.AIFailed, err: "with an error (2)"},
	} {
		t.Run(name, func(t *testing.T) {
			_, _ = askAI(t.Context(), r.st, tc.run, req, aiCall{kind: domain.AITopics, about: "a turn", secret: tc.secret,
				read: func(AgentSummaryResponse) (string, error) { return "one thing", tc.read }})
			call := lastCall(t, r)
			if call.State != tc.state || !strings.Contains(call.Error, tc.err) || call.StartedBy != "Bright" || call.EndedAt.IsZero() || (call.Result != "") != (tc.state == domain.AIDone) {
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
	_, _ = askAI(t.Context(), r.st, answers(good, nil), req, aiCall{kind: domain.AITopics})
	if call := lastCall(t, r); call.Question+call.Answer != "" || call.State != domain.AIDone {
		t.Errorf("0 days keeps no texts: %+v", call)
	}
}

// waits is a model that never answers.
func waits(ctx context.Context, _ AgentSummaryRequest) (AgentSummaryResponse, error) {
	<-ctx.Done()
	return AgentSummaryResponse{}, ctx.Err()
}

func TestStopAnAICall(t *testing.T) {
	r := newMessageRig(t)
	done := make(chan error, 1)
	go func() {
		_, err := askAI(t.Context(), r.st, waits, AgentSummaryRequest{}, aiCall{kind: domain.AITopics})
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
	if err := <-done; !errors.Is(err, errAIStopped) {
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

func TestCallsThatBrightNeverFinished(t *testing.T) {
	r := newMessageRig(t)
	ctx, quit := context.WithCancel(t.Context())
	quit()
	_, _ = askAI(ctx, r.st, waits, AgentSummaryRequest{}, aiCall{kind: domain.AISummary})
	if call := lastCall(t, r); call.State != domain.AIUnfinished || call.Error != aiLost {
		t.Errorf("Bright quit: %+v", call)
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
	t.Cleanup(SetSummaryAgentRunner(func(context.Context, AgentSummaryRequest) (AgentSummaryResponse, error) {
		return AgentSummaryResponse{Stdout: `{"result":"hold"}`}, nil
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

	_, _ = r.d.askForTopics(t.Context(), "Private words", r.courier.topics.call(t.Context(), []domain.Record{turn}, func(string) (string, error) { return "sorted a turn", nil }))
	if call := lastCall(t, r); call.Kind != domain.AITopics || call.About != "a turn in “Worker”" || call.Result != "sorted a turn" {
		t.Errorf("%+v", call)
	}
	_, _, _, _ = r.courier.sums.ask(t.Context(), LoadSummaryConfig(t.Context(), r.st), newSummaryJob(turn, turn, scopeData{paneID: "p1"}, store.SummaryCall{}, time.Now()), nil)
	if call := lastCall(t, r); call.Kind != domain.AITurnSummary || call.About != "a turn in “Worker”" || call.Refs[0] != turn.Ref() {
		t.Errorf("%+v", call)
	}
	r.set("setting", "summary.mode", "value", domain.SummaryModeAgent)
	r.must(true, "summary.refresh", map[string]any{"scope": "pane", "targetId": "p1"})
	if call := lastCall(t, r); call.Kind != domain.AISummary || call.About != "the pane “Worker”" || call.StartedBy == "Bright" {
		t.Errorf("%+v", call)
	}
}

func TestStoppedTopicsAreNotTriedAgain(t *testing.T) {
	r := newTopicRig(t)
	asked := 0
	r.sorter.ask = func(context.Context, string, aiCall) (string, error) { asked++; return "", errAIStopped }
	turn := r.turn("The export makes a zip.", nil)
	_ = r.sorter.sort(t.Context(), []domain.Record{turn})
	left, err := r.st.TurnsToSort(t.Context(), time.Now().Add(-time.Hour), time.Now().Add(time.Hour), 10)
	if err != nil || len(left) != 0 || asked != 1 {
		t.Errorf("%d turns wait again, asked %d times, %v", len(left), asked, err)
	}
}

func TestOnlyAPlanIsCalledAPlan(t *testing.T) {
	for status, want := range map[string]bool{
		`{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","subscriptionType":"max"}`:                                  true,
		`{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","subscriptionType":null}`:                                   false,
		`{"loggedIn":true,"authMethod":"api_key","apiProvider":"firstParty","apiKeySource":"ANTHROPIC_API_KEY","subscriptionType":"max"}`: false,
		`{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"bedrock","subscriptionType":"max"}`:                                     false,
		`not JSON`: false,
	} {
		if got := planPays([]byte(status)); got != want {
			t.Errorf("%s: %v", status, got)
		}
	}
	price := 0.004
	if got := (domain.AICall{Price: &price}).PriceText(); got != "price: $0.004" {
		t.Error(got)
	}
}

// The program is asked once for a while, with the same environment as the call.
func TestWhoPaysIsAskedOnce(t *testing.T) {
	dir := t.TempDir()
	program := filepath.Join(dir, "claude")
	script := `#!/bin/sh
echo x >> asked
[ -n "$ANTHROPIC_API_KEY" ] && echo '{"loggedIn":true,"authMethod":"api_key"}' && exit
echo '{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","subscriptionType":"max"}'
`
	if err := os.WriteFile(program, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if !paidByPlan(t.Context(), "claude", program, dir, []string{"PATH=/bin:/usr/bin"})() {
			t.Error("a plan pays")
		}
	}
	if asked, _ := os.ReadFile(filepath.Join(dir, "asked")); string(asked) != "x\n" {
		t.Errorf("asked %q", asked)
	}
	fresh := newPlanAnswers()
	if fresh.ask(t.Context(), program, dir, []string{"PATH=/bin:/usr/bin", "ANTHROPIC_API_KEY=k"}) || paidByPlan(t.Context(), "codex", program, dir, nil)() {
		t.Error("no plan is known to pay")
	}
}

func TestAStoppedCallDoesNotWaitForWhoPays(t *testing.T) {
	dir := t.TempDir()
	program := filepath.Join(dir, "claude")
	write := func(script string) {
		if err := os.WriteFile(program, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write("exec sleep 30\n")
	answers, env := newPlanAnswers(), []string{"PATH=/bin:/usr/bin"}
	stopped, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	start, done := time.Now(), make(chan bool, 2)
	for range 2 { // one asks, the other waits for its turn
		go func() { done <- answers.ask(stopped, program, dir, env) }()
	}
	if <-done || <-done || time.Since(start) > planLook/2 {
		t.Errorf("a stopped call waited %s", time.Since(start))
	}
	write(`echo '{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","subscriptionType":"max"}'`)
	if !answers.ask(t.Context(), program, dir, env) {
		t.Error("an answer that was cut off must not be kept")
	}
}
