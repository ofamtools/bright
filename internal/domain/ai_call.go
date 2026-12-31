package domain

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// The settings of the Helpers page and of what Mabuchii keeps about its own AI calls.
const (
	HelpersPageSetting = "ui.helpers_page"
	AITextDaysSetting  = "helpers.keep_text_days"
)

// The kinds of AI calls. A helper is one that a pipeline starts.
const (
	AITurnSummary  = "turn_summary"
	AISummary      = "summary"
	AITopics       = "topics"
	AIAgentTasks   = "agent_tasks"
	AIMessageCheck = "message_check"
	AIHelper       = "helper"
)

// AIKinds are the calls that Mabuchii makes itself, in the order to show them.
func AIKinds() []string {
	return []string{AITurnSummary, AISummary, AITopics, AIMessageCheck, AIAgentTasks}
}

// AIKindName is what people call a kind.
func AIKindName(kind string) string {
	switch kind {
	case AITurnSummary:
		return "Turn summaries"
	case AISummary:
		return "Summaries"
	case AITopics:
		return "Topics"
	case AIAgentTasks:
		return "Agent tasks"
	case AIMessageCheck:
		return "Message check"
	}
	return "Helper"
}

// How a call goes or went. AIUnfinished means that Mabuchii ended before the answer came.
const (
	AIRunning    = "running"
	AIDone       = "done"
	AIFailed     = "failed"
	AIStopped    = "stopped"
	AIUnfinished = "unfinished"
)

// What happened to the texts of a call.
const (
	AITextKept    = "kept"
	AITextRemoved = "removed"  // it was older than the setting says
	AITextNever   = "not kept" // by the setting, or because it is the text of a message
)

// AICall is one question that Mabuchii asked a model by itself. It stays; its texts are removed
// after some days.
type AICall struct {
	ID        int64     `json:"id"`
	Kind      string    `json:"kind"`
	About     string    `json:"about"` // what it is for, in words, without any text of it
	Refs      []Ref     `json:"refs,omitempty"`
	StartedBy string    `json:"startedBy"`
	ByPane    string    `json:"startedByPane,omitempty"`
	Harness   string    `json:"harness"`
	Model     string    `json:"model"`
	StartedAt time.Time `json:"startedAt"`
	EndedAt   time.Time `json:"endedAt,omitzero"`
	Deadline  time.Time `json:"deadline"` // then Mabuchii stops waiting
	State     string    `json:"state"`
	StopAsked bool      `json:"stopAsked,omitempty"`
	// The Claude program tells the next three. Price is what the call would cost at API prices;
	// OnPlan means that a subscription pays, so that price is not billed.
	TokensIn  int      `json:"tokensIn,omitempty"` // with those from its cache
	TokensOut int      `json:"tokensOut,omitempty"`
	Price     *float64 `json:"apiPriceDollars,omitempty"`
	OnPlan    bool     `json:"onPlan,omitempty"`
	Result    string   `json:"result,omitempty"` // what came out, in a few words
	Error     string   `json:"error,omitempty"`
	TextState string   `json:"textState"`
	Rules     string   `json:"rules,omitempty"`
	Question  string   `json:"question,omitempty"`
	Answer    string   `json:"answer,omitempty"`
	PID       int      `json:"-"` // the Mabuchii that waits for the answer

	// Only for a helper of a pipeline.
	Name  string `json:"name,omitempty"`
	RunID string `json:"runId,omitempty"`
	Run   string `json:"run,omitempty"` // the title of the run
	Size  string `json:"size,omitempty"`
	Nth   int    `json:"nth,omitempty"`
	Most  int    `json:"most,omitempty"` // how many helpers the run may use
}

// Title is the short name of a call.
func (c AICall) Title() string {
	if c.Name != "" {
		return c.Name
	}
	return AIKindName(c.Kind)
}

// Tokens is all that the model read and wrote.
func (c AICall) Tokens() int { return c.TokensIn + c.TokensOut }

// PriceText is what the call costs, in words, or "" when nobody told. Only a call that is known
// to run on a subscription says so.
func (c AICall) PriceText() string {
	switch {
	case c.Price == nil:
		return ""
	case c.OnPlan:
		return fmt.Sprintf("would cost $%.3f at API prices · runs on your plan", *c.Price)
	}
	return fmt.Sprintf("price: $%.3f", *c.Price)
}

// TokenCount is a number of tokens in a few characters, such as 14k.
func TokenCount(n int) string {
	switch {
	case n < 1000:
		return strconv.Itoa(n)
	case n < 9950:
		return strings.Replace(fmt.Sprintf("%.1fk", float64(n)/1000), ".0k", "k", 1)
	case n < 999_500:
		return fmt.Sprintf("%.0fk", float64(n)/1000)
	}
	return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
}

// Took is how long a call ran, or runs until now. It is 0 when nobody knows.
func (c AICall) Took(now time.Time) time.Duration {
	switch {
	case c.State == AIRunning:
		return max(0, now.Sub(c.StartedAt))
	case c.EndedAt.IsZero():
		return 0
	}
	return c.EndedAt.Sub(c.StartedAt)
}

// AnswerText is what the model said, without the envelope that the Claude program puts around it.
func (c AICall) AnswerText() string {
	var envelope struct {
		Result *string `json:"result"`
	}
	if json.Unmarshal([]byte(c.Answer), &envelope) == nil && envelope.Result != nil {
		return strings.TrimSpace(*envelope.Result)
	}
	return strings.TrimSpace(c.Answer)
}

// AIKindState is one kind of call that Mabuchii makes: whether it is on, and what it did today.
type AIKindState struct {
	Kind     string   `json:"kind"`
	On       bool     `json:"on"`
	Note     string   `json:"note"`              // when it runs
	Blocked  string   `json:"blocked,omitempty"` // why it does nothing although it is on: what is off limits
	Asks     string   `json:"asks,omitempty"`    // the program and the model that it would ask now
	Settings []string `json:"settings"`          // the titles of the settings that turn it on or off or choose the program
	Today    int      `json:"today"`
	Tokens   int      `json:"tokensToday"`
}

// AIOverview is what the Helpers page shows.
type AIOverview struct {
	Calls    []AICall      `json:"calls"` // those that run first, then the last started first
	Kinds    []AIKindState `json:"kinds"`
	Running  int           `json:"running"`
	Today    int           `json:"today"`
	Tokens   int           `json:"tokensToday"`
	TextDays int           `json:"textDays"`
}

// Kind is one of the kinds.
func (o AIOverview) Kind(kind string) AIKindState {
	for _, k := range o.Kinds {
		if k.Kind == kind {
			return k
		}
	}
	return AIKindState{Kind: kind}
}
