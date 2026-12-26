package dispatch

import (
	"cmp"
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/mux"
	"bright/internal/store"
)

// blockedRest is how long a helper waits before it looks again whether its model is still off
// limits.
const blockedRest = 20 * time.Second

type (
	startGateKey struct{}
	startGate    struct{ rules *store.Store }
)

// withStartGate lets what runs with the context start programs, as far as the list of what is
// off limits allows it.
func withStartGate(ctx context.Context, rules *store.Store) context.Context {
	return context.WithValue(ctx, startGateKey{}, startGate{rules})
}

// mayStart is asked right before a program starts. Without a gate nothing starts, so a new way
// to start one cannot get around the list.
func mayStart(ctx context.Context, start domain.ProgramStart) error {
	gate, ok := ctx.Value(startGateKey{}).(startGate)
	if !ok {
		return errors.New("nothing was started: nobody asked whether this program is off limits")
	}
	return gate.mayStart(ctx, start)
}

func (g startGate) mayStart(ctx context.Context, start domain.ProgramStart) error {
	if g.rules == nil {
		return nil // without a store there is no list
	}
	return g.rules.MayStart(ctx, start)
}

// guardStarts puts the list in front of the panes. A pane that a daemon starts is checked there.
func (d *Dispatcher) guardStarts() {
	if panes, ok := d.mux.(*mux.Multiplexer); ok && d.store != nil {
		panes.SetStartRules(d.store.StartRules())
	}
}

func autoHarnesses() []string { return []string{"claude", "codex", "gemini"} }

// allowed is the request as it may be made. For auto it takes the first installed program that
// is not off limits; another one than asked for it never takes.
func (r AgentSummaryRequest) allowed(ctx context.Context, st *store.Store) (AgentSummaryRequest, error) {
	list, err := st.OffLimits(ctx)
	if err != nil {
		return r, err
	}
	prepare := func(r AgentSummaryRequest) AgentSummaryRequest {
		if r.Scope == domain.SummaryScopeTurn {
			return r.withoutTools()
		}
		return r
	}
	if name := strings.ToLower(strings.TrimSpace(r.Harness)); list.Empty() || name != "" && name != "auto" {
		r = prepare(r)
		return r, list.Check(r.start())
	}
	var blocked error
	for _, name := range autoHarnesses() {
		if _, err := exec.LookPath(name); err != nil {
			continue
		}
		try := r
		try.Harness, try.Binary = name, cmp.Or(r.Binary, name)
		try = prepare(try)
		if err := list.Check(try.start()); err != nil {
			blocked = cmp.Or(blocked, err)
			continue
		}
		return try, nil
	}
	return r, blocked
}

func (r AgentSummaryRequest) start() domain.ProgramStart {
	return domain.ProgramStart{Harness: r.Harness, Binary: r.Binary, Model: r.Model}
}

// modelNotKnown is a warning for a pane when the list is about models and nobody can tell which
// one the program takes.
func (d *Dispatcher) modelNotKnown(ctx context.Context, harness, command string) []string {
	list, err := d.store.OffLimits(ctx)
	if err != nil || list.Empty() {
		return nil
	}
	start := domain.ProgramStart{Text: command}
	if strings.TrimSpace(command) == "" {
		h := mux.BuiltinHarness(harness)
		if rec, err := d.store.Get(ctx, domain.Ref{Kind: "harness", ID: harness}); err == nil {
			h = mux.HarnessFromRecord(rec)
		}
		bin, args := h.BuildCommand("", "")
		start = domain.ProgramStart{Harness: harness, Binary: bin, Args: args, Model: h.Model}
	}
	if note := list.NotKnown(start); note != "" {
		return []string{note}
	}
	return nil
}

// blockedChoice warns when a setting names a default program that is off limits, or puts it
// there.
func (d *Dispatcher) blockedChoice(ctx context.Context, setting domain.Record) []string {
	if setting.ID != domain.DefaultHarnessSetting && setting.ID != domain.OffLimitsSetting {
		return nil
	}
	list, err := d.store.OffLimits(ctx)
	if err != nil || list.Empty() {
		return nil
	}
	if why := d.defaultBlocked(ctx, list); why != "" {
		return []string{why}
	}
	return nil
}

// defaultBlocked says that the default program is off limits, or "".
func (d *Dispatcher) defaultBlocked(ctx context.Context, list domain.OffLimits) string {
	rec, err := d.store.Get(ctx, domain.Ref{Kind: "harness", ID: d.store.DefaultHarness(ctx)})
	if err != nil {
		return ""
	}
	entry := list.BlockedBy(rec)
	if entry == "" {
		return ""
	}
	return rec.Title() + " is the default program, but it is off limits by “" + entry + "”. What uses the default does not start until you change one of the two."
}

// helperBlocked is why a kind of call is not made although it is on.
func (d *Dispatcher) helperBlocked(ctx context.Context, k *domain.AIKindState, cfg SummaryConfig) string {
	if !k.On {
		return ""
	}
	req := AgentSummaryRequest{Harness: cfg.Harness, Model: cfg.Model, WriteMode: domain.SummaryWriteJSON}
	switch k.Kind {
	case domain.AITurnSummary:
		req.Scope = domain.SummaryScopeTurn
	case domain.AITopics:
		req = d.topicRequest(ctx, "")
	case domain.AIMessageCheck:
		req = d.judgeRequest(ctx, "")
	}
	if _, err := req.allowed(ctx, d.store); err != nil {
		return err.Error()
	}
	return ""
}
