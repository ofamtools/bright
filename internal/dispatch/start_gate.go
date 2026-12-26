package dispatch

import (
	"cmp"
	"context"
	"errors"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/mux"
	"bright/internal/setup"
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
		if trust := setup.InstalledTrust(d.store); trust != nil {
			panes.SetBeforeStart(trust.BeforeStart)
		}
	}
}

// modelNotKnown is a warning for a pane when the list is about models and nobody can tell which
// one the program takes.
func (d *Dispatcher) modelNotKnown(ctx context.Context, harness, model, command string) []string {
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
		if domain.NamesModel(model) {
			args = nil // it takes the place of the one in the arguments
		}
		start = domain.ProgramStart{Harness: harness, Binary: bin, Args: args, Model: cmp.Or(model, h.Model)}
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
	var out []string
	if why := d.defaultBlocked(ctx, list); why != "" {
		out = append(out, why)
	}
	if setting.ID == domain.OffLimitsSetting {
		if unknown := unknownEntries(list); unknown != "" {
			out = append(out, unknown)
		}
	}
	return out
}

// unknownEntries says which entries block nothing that Bright has a record of: a name that is
// misspelled, or a program that is gone.
func unknownEntries(list domain.OffLimits) string {
	var out []string
	for _, e := range list.Entries() {
		if !list.Knows(e) {
			out = append(out, "“"+e+"”")
		}
	}
	if len(out) == 0 {
		return ""
	}
	return "Nothing here has the name " + strings.Join(out, " or ") + " yet. What Bright knows: " + strings.Join(list.Known(), ", ") + "."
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
