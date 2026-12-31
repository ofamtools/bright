package workers

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

const (
	aiStopLook = 300 * time.Millisecond // how often a call that runs looks whether it should stop
	AIGrace    = 10 * time.Second       // for a program that does not end at once
	aiLongest  = 64 << 10               // bytes that are kept of each text
	AITidyEach = time.Hour
	AILost     = "Mabuchii was closed before the answer came"
	OwnerName  = "You"
)

// ErrAIStopped is a call that somebody stopped on the Helpers page.
var ErrAIStopped = errors.New("you stopped it")

// AICall says what a question to a model is for, and reads what came back.
type AICall struct {
	Kind, About string
	Refs        []domain.Ref
	// Secret is a question with the text of a message. Nothing of it is written down.
	Secret bool
	// Read gives the outcome in a few words, or why the answer cannot be used.
	Read func(AgentSummaryResponse) (string, error)
}

// AskAI is the only way in which Mabuchii asks a model by itself. Each call is written down before
// it starts and after it ends, and can be stopped in between. One that cannot be written down is
// not made, and neither is one that is off limits here. The error is about the call; what Read
// says about the answer is only written down.
func AskAI(ctx context.Context, st *store.Store, run AgentRunner, req AgentSummaryRequest, call AICall) (AgentSummaryResponse, error) {
	ctx = WithStartGate(ctx, st)
	keep := context.WithoutCancel(ctx)
	req, err := req.Allowed(keep, st)
	if err != nil {
		return AgentSummaryResponse{}, err
	}
	// Wait before recording the start so queue time doesn't consume the
	// program timeout. A caller's own deadline (e.g. message delivery) still applies.
	finish, err := helperStarts.Start(ctx, helperSpacing(keep, st), staggerInterval(keep, st, "helpers.stagger_overlap_sec", 45))
	if err != nil {
		return AgentSummaryResponse{}, err
	}
	defer finish()
	by := AskedBy(ctx)
	rec := domain.AICall{
		Kind: call.Kind, About: domain.HideLikelySecrets(call.About), Refs: call.Refs, StartedBy: by.Name, ByPane: by.Pane,
		Harness: req.Harness, Model: req.Model, StartedAt: time.Now(), PID: os.Getpid(), TextState: domain.AITextNever,
	}
	rec.Deadline = rec.StartedAt.Add(cmp.Or(max(0, req.Timeout), defaultSummaryTimeout))
	if !call.Secret && AITextDays(keep, st) > 0 {
		rec.TextState, rec.Rules, rec.Question = domain.AITextKept, aiText(req.System), aiText(req.Prompt)
	}
	id, err := st.BeginAICall(keep, rec)
	if err != nil {
		return AgentSummaryResponse{}, fmt.Errorf("the call could not be written down: %w", err)
	}
	rec.ID = id

	runCtx, end := context.WithCancelCause(ctx)
	go stopWhenAsked(runCtx, st, id, end)
	resp, err := resolveSummaryAgentRunner(run)(runCtx, req)
	if err != nil && errors.Is(context.Cause(runCtx), ErrAIStopped) {
		err = ErrAIStopped
	}
	end(nil)

	rec.EndedAt, rec.State = time.Now(), domain.AIDone
	rec.Harness, rec.Model = cmp.Or(resp.Harness, rec.Harness), cmp.Or(resp.Model, rec.Model)
	rec.TokensIn, rec.TokensOut, rec.Price = aiUse(resp.Stdout)
	rec.OnPlan = resp.OnPlan
	if rec.TextState == domain.AITextKept {
		rec.Answer = aiText(resp.Stdout)
	}
	why := err
	if err == nil && call.Read != nil {
		if rec.Result, why = call.Read(resp); why != nil {
			rec.Result = ""
		}
	}
	switch {
	case why == nil:
	case errors.Is(why, ErrAIStopped):
		rec.State = domain.AIStopped
	case errors.Is(ctx.Err(), context.Canceled):
		rec.State, rec.Error = domain.AIUnfinished, AILost
	default:
		rec.State, rec.Error = domain.AIFailed, aiProblem(why, resp, call.Secret)
	}
	_ = st.EndAICall(keep, rec) // without it the call shows as never finished; the answer is still good
	return resp, err
}

func stopWhenAsked(ctx context.Context, st *store.Store, id int64, end context.CancelCauseFunc) {
	tick := time.NewTicker(aiStopLook)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if st.AICallShouldStop(ctx, id) {
				end(ErrAIStopped)
				return
			}
		}
	}
}

// aiProblem is why a call failed. What a program says about a message could quote it.
func aiProblem(err error, resp AgentSummaryResponse, secret bool) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "The model did not answer in time"
	case secret && resp.ExitCode != 0:
		return fmt.Sprintf("The program ended with an error (%d)", resp.ExitCode)
	case secret:
		return "The model gave no usable answer"
	}
	return domain.HideLikelySecrets(truncate(strings.TrimSpace(err.Error()), 600))
}

func truncate(text string, most int) string {
	if len(text) <= most {
		return text
	}
	return strings.ToValidUTF8(text[:most], "") + "…"
}

// aiText is a text as it is kept: without what looks like a secret, and not without end.
func aiText(text string) string {
	text = domain.HideLikelySecrets(text)
	if len(text) <= aiLongest {
		return text
	}
	return fmt.Sprintf("%s\n\n[%d more bytes were not kept]", strings.ToValidUTF8(text[:aiLongest], ""), len(text)-aiLongest)
}

// aiUse is what the Claude program tells of the use: tokens, and their price for somebody
// without a subscription. Others do not tell.
func aiUse(output string) (in, out int, price *float64) {
	var envelope struct {
		Price *float64 `json:"total_cost_usd"`
		Usage struct {
			In      int `json:"input_tokens"`
			ToCache int `json:"cache_creation_input_tokens"`
			Cached  int `json:"cache_read_input_tokens"`
			Out     int `json:"output_tokens"`
		} `json:"usage"`
	}
	_ = json.Unmarshal([]byte(output), &envelope)
	u := envelope.Usage
	return u.In + u.ToCache + u.Cached, u.Out, envelope.Price
}

// AITextDays returns the retention window in days for stored AI call texts.
func AITextDays(ctx context.Context, st *store.Store) int {
	rec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: domain.AITextDaysSetting})
	if err != nil {
		return 30
	}
	return max(0, rec.IntProp("value"))
}

// TidyAICalls removes the texts that are older than the setting says, and closes the calls whose
// Mabuchii is gone.
func TidyAICalls(ctx context.Context, st *store.Store, now time.Time) error {
	return errors.Join(st.EndLostAICalls(ctx, now.Add(-AIGrace), AILost), st.ForgetAITexts(ctx, now.AddDate(0, 0, -AITextDays(ctx, st))))
}

type askerKey struct{}

// Asker identifies who initiated a helper AI call.
type Asker struct{ Name, Pane string }

// WithAsker names who wants the AI calls that are made with this context.
func WithAsker(ctx context.Context, name, pane string) context.Context {
	return context.WithValue(ctx, askerKey{}, Asker{Name: name, Pane: pane})
}

// AskedBy is Mabuchii itself for a call that nobody asked for.
func AskedBy(ctx context.Context) Asker {
	if by, ok := ctx.Value(askerKey{}).(Asker); ok {
		return by
	}
	return Asker{Name: cmp.Or(domain.Origin(ctx), "Mabuchii")}
}

// InPane names something in a pane by the title of that pane, not by its text.
func InPane(ctx context.Context, st *store.Store, what, paneID string) string {
	if pane, err := st.Get(ctx, domain.Ref{Kind: "pane", ID: paneID}); err == nil && pane.Title() != "" {
		return fmt.Sprintf("%s in “%s”", what, pane.Title())
	}
	return what
}
