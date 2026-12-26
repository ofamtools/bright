package dispatch

import (
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const (
	planHolds = 10 * time.Minute // somebody can sign in differently
	planLook  = 5 * time.Second
)

// planAnswers keeps what the Claude program said about who pays, by program and folder. A
// folder can have an API key in its settings.
type planAnswers struct {
	mu    sync.Mutex
	known map[string]planAnswer
}

type planAnswer struct {
	onPlan bool
	until  time.Time
}

var plans = &planAnswers{known: map[string]planAnswer{}}

// paidByPlan asks the Claude program, beside the call, whether a subscription pays. The returned
// function waits for the answer. Without a clear yes it is false.
func paidByPlan(harness, binary, dir string, env []string) func() bool {
	if harness != "claude" {
		return func() bool { return false }
	}
	answer := make(chan bool, 1)
	go func() { answer <- plans.ask(binary, dir, env) }()
	return func() bool { return <-answer }
}

func (p *planAnswers) ask(binary, dir string, env []string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	key, now := binary+"\x00"+dir, time.Now()
	if known, ok := p.known[key]; ok && now.Before(known.until) {
		return known.onPlan
	}
	ctx, cancel := context.WithTimeout(context.Background(), planLook)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "auth", "status", "--json")
	cmd.Dir, cmd.Env, cmd.WaitDelay = dir, env, time.Second
	out, err := cmd.Output()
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
