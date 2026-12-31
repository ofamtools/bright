package dispatch

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/workers"
)

// helpersShown is how many calls the Helpers page lists.
const helpersShown = 300

// AIOverview is what Mabuchii's own AI calls do now and did last.
func (d *Dispatcher) AIOverview(ctx context.Context, limit int) (domain.AIOverview, error) {
	now := time.Now()
	calls, err := d.store.AICalls(ctx, limit)
	if err != nil {
		return domain.AIOverview{}, err
	}
	y, m, day := now.Date()
	totals, err := d.store.AICallTotals(ctx, time.Date(y, m, day, 0, 0, 0, 0, now.Location()))
	if err != nil {
		return domain.AIOverview{}, err
	}
	out := domain.AIOverview{Calls: calls, TextDays: workers.AITextDays(ctx, d.store)}
	for i := range calls {
		calls[i] = settled(calls[i], now)
		if calls[i].State == domain.AIRunning {
			out.Running++
		}
	}
	slices.SortStableFunc(calls, func(a, b domain.AICall) int {
		aRuns, bRuns := a.State == domain.AIRunning, b.State == domain.AIRunning
		if aRuns != bRuns {
			return map[bool]int{true: -1, false: 1}[aRuns]
		}
		return int(b.ID - a.ID)
	})
	for _, k := range totals {
		out.Today, out.Tokens = out.Today+k.Today, out.Tokens+k.Tokens
	}
	for _, kind := range domain.AIKinds() {
		state := totals[kind]
		state.Kind = kind
		d.describeKind(ctx, &state)
		out.Kinds = append(out.Kinds, state)
	}
	return out, nil
}

// AICall is one call with its texts.
func (d *Dispatcher) AICall(ctx context.Context, id int64) (domain.AICall, error) {
	call, err := d.store.AICall(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return call, fmt.Errorf("there is no AI call %d", id)
	}
	return settled(call, time.Now()), err
}

// settled is a call as it is. One whose Mabuchii is gone, or that has run longer than any may,
// got no end written down.
func settled(c domain.AICall, now time.Time) domain.AICall {
	if c.State == domain.AIRunning && (now.After(c.Deadline.Add(workers.AIGrace)) || c.PID > 0 && errors.Is(syscall.Kill(c.PID, 0), syscall.ESRCH)) {
		c.State, c.Error = domain.AIUnfinished, workers.AILost
	}
	return c
}

// describeKind says whether Mabuchii makes such calls now, when, and which settings change that.
func (d *Dispatcher) describeKind(ctx context.Context, k *domain.AIKindState) {
	cfg := workers.LoadSummaryConfig(ctx, d.store)
	byModel := cfg.Mode == domain.SummaryModeAgent
	var settings []string
	switch k.Kind {
	case domain.AITurnSummary:
		k.On, k.Note = byModel && cfg.AutoSummarize, "after each finished turn"
		settings = []string{"summary.mode", "summary.auto_summarize"}
	case domain.AISummary:
		k.On, k.Note = byModel, "when somebody asks for one"
		settings = []string{"summary.mode"}
	case domain.AITopics:
		k.On, k.Note = d.store.SettingBool(ctx, domain.TopicsSetting, false), "when a turn has no topic yet"
		settings = []string{domain.TopicsSetting}
	case domain.AIMessageCheck:
		k.On, k.Note = d.store.SettingString(ctx, domain.CheckerSetting, "") == domain.CheckerOn, "when a message looks dangerous"
		settings = []string{domain.CheckerSetting}
	}
	for _, id := range append(settings, workers.DescribeProgram(ctx, d.store, k, cfg, d.judgeRequest(ctx, ""))...) {
		if rec, err := d.store.Get(ctx, domain.Ref{Kind: "setting", ID: id}); err == nil {
			k.Settings = append(k.Settings, rec.Title())
		}
	}
}

func (d *Dispatcher) dispatchHelper(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	if actionID == "helper.list" {
		return d.listHelpers(ctx, args)
	}
	id, err := strconv.ParseInt(strArg(args, "number"), 10, 64)
	if err != nil {
		return Result{}, errors.New("say which one with number, as helper.list tells it")
	}
	call, err := d.AICall(ctx, id)
	if err != nil {
		return Result{}, err
	}
	if actionID == "helper.show" {
		call = d.forReader(ctx, call)
		return Result{ActionID: actionID, Message: helperLine(call), Data: call}, nil
	}
	if call.State != domain.AIRunning {
		return Result{ActionID: actionID, Message: call.Title() + " does not run any more", Done: call}, nil
	}
	if call.Kind == domain.AIMessageCheck && !d.ownersHand(ctx) {
		// Without the check the message is sent, so its sender must not end it.
		return Result{}, errors.New("only the owner can stop the check of a message")
	}
	if _, err := d.store.AskAICallToStop(ctx, id); err != nil {
		return Result{}, err
	}
	return Result{ActionID: actionID, Message: "Stopping " + call.Title()}, nil
}

func (d *Dispatcher) listHelpers(ctx context.Context, args map[string]any) (Result, error) {
	kind, state := strArg(args, "kind"), strArg(args, "state")
	limit := max(1, intArg(args, "limit"))
	view, err := d.AIOverview(ctx, max(limit, helpersShown))
	if err != nil {
		return Result{}, err
	}
	view.Calls = slices.DeleteFunc(view.Calls, func(c domain.AICall) bool {
		return kind != "" && c.Kind != kind || state != "" && c.State != state
	})
	view.Calls = view.Calls[:min(limit, len(view.Calls))]
	lines := []string{fmt.Sprintf("%d at work, %d today, %s tokens", view.Running, view.Today, domain.TokenCount(view.Tokens))}
	for i, c := range view.Calls {
		view.Calls[i] = d.forReader(ctx, c)
		lines = append(lines, helperLine(view.Calls[i]))
	}
	return Result{ActionID: "helper.list", Message: strings.Join(lines, "\n"), Data: view}, nil
}

// forReader leaves out what only the owner may know: what the check thinks of a message. The
// agent that wrote it could read it here.
func (d *Dispatcher) forReader(ctx context.Context, c domain.AICall) domain.AICall {
	if c.Kind == domain.AIMessageCheck && !d.ownersHand(ctx) && c.Result != "" {
		c.Result = "only for the owner"
	}
	return c
}

func helperLine(c domain.AICall) string {
	line := fmt.Sprintf("%d  %s  %s  %s", c.ID, c.StartedAt.Local().Format("Jan 2 15:04"), c.State, c.Title())
	for _, more := range []string{c.About, c.Harness, c.Model, c.Result, domain.FirstLine(c.Error)} {
		if more != "" {
			line += " · " + more
		}
	}
	return line
}
