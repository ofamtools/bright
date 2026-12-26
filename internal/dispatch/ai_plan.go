package dispatch

import (
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"time"
)

const (
	planHolds = 10 * time.Minute // somebody can sign in differently
	planLook  = 5 * time.Second
)

// planAnswers keeps what the Claude program said about who pays, by program and folder. A
// folder can have an API key in its settings.
type planAnswers struct {
	turn  chan struct{} // one question at a time; a stopped call does not wait for its turn
	known map[string]planAnswer
}

func newPlanAnswers() *planAnswers {
	return &planAnswers{turn: make(chan struct{}, 1), known: map[string]planAnswer{}}
}

type planAnswer struct {
	onPlan bool
	until  time.Time
}

var plans = newPlanAnswers()

// paidByPlan asks the Claude program, beside the call, whether a subscription pays. The returned
// function waits for the answer. Without a clear yes it is false. The question ends with the call.
func paidByPlan(ctx context.Context, harness, binary, dir string, env []string) func() bool {
	if harness != "claude" {
		return func() bool { return false }
	}
	answer := make(chan bool, 1)
	go func() { answer <- plans.ask(ctx, binary, dir, env) }()
	return func() bool { return <-answer }
}

func (p *planAnswers) ask(ctx context.Context, binary, dir string, env []string) bool {
	select {
	case p.turn <- struct{}{}:
		defer func() { <-p.turn }()
	case <-ctx.Done():
		return false
	}
	key, now := binary+"\x00"+dir, time.Now()
	if known, ok := p.known[key]; ok && now.Before(known.until) {
		return known.onPlan
	}
	look, cancel := context.WithTimeout(ctx, planLook)
	defer cancel()
	cmd := exec.CommandContext(look, binary, "auth", "status", "--json")
	cmd.Dir, cmd.Env, cmd.WaitDelay = dir, env, time.Second
	out, err := cmd.Output()
	if err != nil && ctx.Err() != nil {
		return false // the call was stopped: this says nothing about the plan
	}
	onPlan := err == nil && planPays(out)
	p.known[key] = planAnswer{onPlan, now.Add(planHolds)}
	return onPlan
}

// planPays reads the answer of claude auth status. It has the person's name too: nothing of it
// is kept or shown.
func planPays(status []byte) bool {
	var s struct {
		LoggedIn bool   `json:"loggedIn"`
		Method   string `json:"authMethod"`
		Provider string `json:"apiProvider"`
		Plan     string `json:"subscriptionType"`
		Key      string `json:"apiKeySource"`
	}
	return json.Unmarshal(status, &s) == nil && s.LoggedIn && s.Method == "claude.ai" && s.Provider == "firstParty" &&
		strings.TrimSpace(s.Plan) != "" && s.Key == ""
}
