package workers

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/turntext"
	"ofam.dev/o-agentkit/agenttasks"
)

// AgentTaskExtractor records requests and follow-ups in the process holding the panes.
type AgentTaskExtractor struct {
	store *store.Store
	life  context.Context
	end   context.CancelFunc
	done  chan struct{}
	ask   AgentRunner
}

func NewAgentTaskExtractor(st *store.Store) *AgentTaskExtractor {
	life, end := context.WithCancel(store.Automatic(context.Background()))
	return &AgentTaskExtractor{store: st, life: life, end: end, done: make(chan struct{})}
}

// SetAsker replaces only the program, preserving AI accounting and staggering.
// Set it before Start.
func (e *AgentTaskExtractor) SetAsker(ask AgentRunner) { e.ask = ask }

// Start takes the next stagger slot after the courier's topic sorter and summarizer.
func (e *AgentTaskExtractor) Start() {
	go func() {
		defer close(e.done)
		spacing := helperSpacing(e.life, e.store)
		if waitForStart(e.life, spacing+spacing) != nil {
			return
		}
		for e.life.Err() == nil {
			_, _ = e.Round(e.life, time.Now())
			interval := staggerInterval(e.life, e.store, domain.AgentTasksIntervalSecSetting, 60)
			if interval <= 0 {
				interval = time.Minute
			}
			if waitForStart(e.life, interval) != nil {
				return
			}
		}
	}()
}

func (e *AgentTaskExtractor) Stop() { e.end(); <-e.done }

func agentTaskRequest(ctx context.Context, st *store.Store, input string) AgentSummaryRequest {
	req := TopicRequest(ctx, st, input)
	if h := strings.TrimSpace(st.SettingString(ctx, domain.AgentTasksHarnessSetting, "")); !AnyProgram(h) {
		req.Harness = h
	}
	if m := strings.TrimSpace(st.SettingString(ctx, domain.AgentTasksModelSetting, "")); m != "" {
		req.Model = m
	}
	req.Scope, req.System, req.Timeout = domain.AIAgentTasks, agenttasks.SystemPrompt(domain.AgentTaskStatuses()), LoadSummaryConfig(ctx, st).Timeout
	return req
}

// Round handles one batch, oldest first. As with Topics, activation time is
// persisted in the setting, so downtime does not move the start of the queue.
func (e *AgentTaskExtractor) Round(ctx context.Context, now time.Time) (int, error) {
	ctx = store.ByAgent(ctx)
	enabled, err := e.store.Get(ctx, domain.Ref{Kind: "setting", ID: domain.AgentTasksAutoExtractSetting})
	if err != nil || !enabled.BoolProp("value") || (e.ask == nil && NoExec()) {
		return 0, err
	}
	perHour, err := e.store.Get(ctx, domain.Ref{Kind: "setting", ID: domain.AgentTasksCallsPerHourSetting})
	if err != nil || perHour.IntProp("value") <= 0 {
		return 0, err
	}
	totals, err := e.store.AICallTotals(ctx, now.Add(-time.Hour))
	if err != nil || totals[domain.AIAgentTasks].Today >= perHour.IntProp("value") {
		return 0, err
	}
	batch, err := e.store.Get(ctx, domain.Ref{Kind: "setting", ID: domain.AgentTasksBatchMaxTurnsSetting})
	if err != nil || batch.IntProp("value") <= 0 {
		return 0, err
	}
	turns, err := e.waiting(ctx, enabled.UpdatedAt, now, batch.IntProp("value"))
	if err != nil || len(turns) == 0 {
		return 0, err
	}

	known, err := e.store.List(ctx, domain.Query{Kind: "agent_task", SortBy: "updatedAt", Desc: true})
	if err != nil {
		return 0, err
	}
	var tasks []agenttasks.ExistingTask
	size := 0
	for _, rec := range known {
		title, request := rec.Title(), rec.StringProp("request")
		tasks = append(tasks, agenttasks.ExistingTask{Title: title, Request: request})
		size += len(title) + len(request)
		if size >= aiLongest {
			break
		}
	}
	var exchanges []agenttasks.Exchange
	for _, turn := range turns {
		prompt, answer := domain.TurnTexts(turn)
		exchanges = append(exchanges, agenttasks.Exchange{Prompt: domain.HideLikelySecrets(prompt), Answer: domain.HideLikelySecrets(answer)})
	}
	// Keep the headless command within the same text budget as its AI log.
	input := agenttasks.Input(tasks, exchanges, domain.TurnSummaryTexts)
	for len(input) > aiLongest && (len(tasks) > 0 || len(exchanges) > 1) {
		if len(tasks) > 1 || len(exchanges) == 1 {
			tasks = tasks[:len(tasks)/2]
		} else {
			exchanges = exchanges[:len(exchanges)/2]
		}
		input = agenttasks.Input(tasks, exchanges, domain.TurnSummaryTexts)
	}
	turns = turns[:len(exchanges)]
	return len(turns), e.extract(ctx, now, input, turns, known[:len(tasks)], exchanges)
}

func (e *AgentTaskExtractor) waiting(ctx context.Context, since, now time.Time, limit int) ([]domain.Record, error) {
	rows, err := e.store.List(ctx, domain.Query{Kind: "turn", SortBy: "createdAt", Conditions: []domain.QueryCondition{
		{Field: "agentTaskCheckedAt", Op: domain.QueryOpEmpty},
		// Query dates are compared to whole seconds. Check the exact boundary below.
		{Field: "createdAt", Op: domain.QueryOpGt, Value: since.Add(-time.Second).UTC().Format(time.RFC3339)},
	}})
	if err != nil {
		return nil, err
	}
	ownerOnly := e.store.SettingBool(ctx, domain.AgentTasksOwnerTurnsOnlySetting, true)
	quiet := TurnQuiet(ctx, e.store)
	panes := map[string]domain.Record{}
	paneOf := func(id string) domain.Record {
		if id == "" {
			return domain.Record{}
		}
		if rec, ok := panes[id]; ok {
			return rec
		}
		rec, _ := e.store.Get(ctx, domain.Ref{Kind: "pane", ID: id})
		panes[id] = rec
		return rec
	}
	var ready []domain.Record
	for _, turn := range rows {
		if turn.CreatedAt.Before(since) || domain.IsShellHarness(turn.StringProp("harness")) || domain.CompletedCommand(turn) != "" || !domain.TurnIsOver(turn, now, quiet) {
			continue
		}
		if ownerOnly && !isOwnerInitiatedTurn(turn, paneOf(turn.StringProp("paneId"))) {
			continue
		}
		ready = append(ready, turn)
		if len(ready) == limit {
			break
		}
	}
	var out []domain.Record
	for _, turn := range turntext.ReadAll(ctx, e.store, ready) {
		text := domain.SaidText(turn)
		if text == "" || strings.EqualFold(text, "ok") {
			if err := e.claim(ctx, turn, now); err != nil {
				return nil, err
			}
			continue
		}
		out = append(out, turn)
	}
	return out, nil
}

func isOwnerInitiatedTurn(turn, pane domain.Record) bool {
	if by := strings.TrimSpace(turn.StringProp("initiatedBy")); by != "" {
		return by == domain.TurnInitiatedByOwner
	}
	return !domain.IsLegacyAutomatedTurn(turn, pane)
}

// Claim at the point of invocation, after the start gate and stagger wait.
// CheckedAt is latest-only. Preserve the time of the actual turn activity.
func (e *AgentTaskExtractor) claim(ctx context.Context, turn domain.Record, now time.Time) error {
	patch := map[string]any{"agentTaskCheckedAt": now.UTC().Format(time.RFC3339Nano), "updatedAt": turn.UpdatedAt}
	_, err := e.store.PatchIf(ctx, turn.Ref(), patch, func(current domain.Record) error {
		if current.Epoch != turn.Epoch || current.StringProp("agentTaskCheckedAt") != "" {
			return errors.New("turn changed before agent task extraction")
		}
		return nil
	})
	return err
}

// If a later turn changed while we waited, no model ran. Only unwind
// markers still owned by this attempt, preserving concurrent changes.
func (e *AgentTaskExtractor) release(ctx context.Context, turns []domain.Record, now time.Time) error {
	var errs error
	for _, turn := range turns {
		_, err := e.store.PatchIf(ctx, turn.Ref(), map[string]any{"agentTaskCheckedAt": nil}, func(current domain.Record) error {
			if current.StringProp("agentTaskCheckedAt") != now.UTC().Format(time.RFC3339Nano) {
				return errors.New("agent task claim changed")
			}
			return nil
		})
		errs = errors.Join(errs, err)
	}
	return errs
}

func (e *AgentTaskExtractor) extract(ctx context.Context, now time.Time, input string, turns, known []domain.Record, exchanges []agenttasks.Exchange) error {
	call := AICall{Kind: domain.AIAgentTasks, About: turnsWord(len(turns))}
	for _, turn := range turns {
		call.Refs = append(call.Refs, turn.Ref())
	}
	run := func(ctx context.Context, req AgentSummaryRequest) (AgentSummaryResponse, error) {
		if !e.store.SettingBool(ctx, domain.AgentTasksAutoExtractSetting, false) {
			return AgentSummaryResponse{}, ErrAIStopped
		}
		for i, turn := range turns {
			if err := e.claim(ctx, turn, now); err != nil {
				return AgentSummaryResponse{}, errors.Join(err, e.release(context.WithoutCancel(ctx), turns[:i], now))
			}
		}
		return resolveSummaryAgentRunner(e.ask)(ctx, req)
	}
	var readErr error
	call.Read = func(resp AgentSummaryResponse) (string, error) {
		reply, err := agenttasks.ParseReply(resp.Stdout, domain.AgentTaskStatuses())
		if err == nil {
			err = e.apply(ctx, turns, known, exchanges, reply)
		}
		readErr = err
		return fmt.Sprintf("%d updates", len(reply.Tasks)), err
	}
	_, err := AskAI(ctx, e.store, run, agentTaskRequest(ctx, e.store, input), call)
	return errors.Join(err, readErr)
}

func (e *AgentTaskExtractor) apply(ctx context.Context, turns, known []domain.Record, exchanges []agenttasks.Exchange, reply agenttasks.Reply) error {
	for _, task := range reply.Tasks {
		if task.Exchange > len(turns) || task.N > len(known) {
			return errors.New("unknown exchange or agent task")
		}
		ex := exchanges[task.Exchange-1]
		if !strings.Contains(ex.Prompt, task.Highlight) && !strings.Contains(ex.Answer, task.Highlight) {
			return errors.New("agent task highlight does not match the exchange")
		}
	}
	made := map[string]domain.Ref{}
	for _, task := range reply.Tasks {
		ref := made[task.Group]
		if task.N > 0 {
			ref = known[task.N-1].Ref()
		}
		i := task.Exchange - 1
		rec, err := e.record(ctx, ref, turns[i], exchanges[i], task)
		if err != nil {
			return err
		}
		if task.N == 0 {
			made[task.Group] = rec.Ref()
		}
		if _, err = e.store.Relate(ctx, rec.Ref(), "from_turn", turns[i].Ref(), nil); err != nil {
			return err
		}
	}
	return nil
}

func (e *AgentTaskExtractor) record(ctx context.Context, ref domain.Ref, turn domain.Record, ex agenttasks.Exchange, task agenttasks.Task) (domain.Record, error) {
	var rec domain.Record
	if !ref.IsZero() {
		current, err := e.store.Get(ctx, ref)
		if err != nil {
			return domain.Record{}, err
		}
		rec = current
	}
	at, paneID := turn.CreatedAt.UTC().Format(time.RFC3339Nano), turn.StringProp("paneId")
	evidence := domain.NewAgentTaskEvidence(turn.ID, paneID, at, ex.Prompt, ex.Answer, task.Highlight)
	update := domain.AgentTaskUpdate{TurnID: turn.ID, PaneID: paneID, At: at, Status: domain.AgentTaskStatus(task.Status), Summary: task.Update}
	props := domain.MergeAgentTaskUpdate(rec, task.Request, evidence, update)
	if props == nil {
		return rec, nil
	}
	props["unread"] = turn.BoolProp("unread")
	if props["lastTurnId"] == turn.ID {
		pane, _ := e.store.Get(ctx, domain.Ref{Kind: "pane", ID: paneID})
		taskID := cmp.Or(turn.StringProp("taskId"), pane.StringProp("taskId"))
		laneID := cmp.Or(turn.StringProp("laneId"), pane.StringProp("laneId"))
		projectID, _ := ProjectForRefs(ctx, e.store, turn.Ref(), pane.Ref(), domain.Ref{Kind: "task", ID: taskID}, domain.Ref{Kind: "lane", ID: laneID})
		for key, id := range map[string]string{"paneId": paneID, "taskId": taskID, "laneId": laneID, "projectId": projectID} {
			if id != "" {
				props[key] = id
			}
		}
	}
	if ref.IsZero() {
		props["title"] = task.Title
		return e.store.Create(ctx, "agent_task", "", props)
	}
	return e.store.Patch(ctx, ref, props)
}
