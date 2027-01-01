package dispatch

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"

	"ofam.dev/mabuchii/internal/actionhistory"
	"ofam.dev/mabuchii/internal/actionhistory/mark"
	"ofam.dev/mabuchii/internal/callerpane"
	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/ciwatch"
	"ofam.dev/mabuchii/internal/coordination"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/gittrack"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/release"
	"ofam.dev/mabuchii/internal/scheduler"
	"ofam.dev/mabuchii/internal/signals"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/workqueue"
	"ofam.dev/o-hostkit/audio"
	"ofam.dev/o-hostkit/sysmon"
)

// Result is the immutable structured response returned by every catalog action.
type Result struct {
	ActionID string `json:"actionId"`
	Message  string `json:"message"`
	// Data is what people run the action for: a list, a text, a record to read. They see it.
	Data any `json:"data,omitempty"`
	// Done is what the action made, changed or opened. The message says that to people. Programs
	// get it as data, so Execute copies it there.
	Done     any            `json:"-"`
	UIEffect string         `json:"uiEffect,omitempty"`
	Meta     map[string]any `json:"meta,omitempty"`
	Warnings []string       `json:"warnings,omitempty"`
}

// Answer is what people see of the result. An action that sets Done has no answer, whatever it
// did: its message says it.
func (r Result) Answer() (any, bool) { return r.Data, r.Done == nil && r.Data != nil }

// told gives programs what was done as data.
func (r Result) told() Result {
	if r.Done != nil {
		r.Data = r.Done
	}
	return r
}

// UIEffectHandler optionally handles UI-layer actions when running inside the TUI.
type UIEffectHandler func(actionID string, args map[string]any) (Result, bool, error)

// Dispatcher is the single unified execution gateway for all 5 surfaces
// (Keybindings, Command Palette, Help/Config, CLI, and MCP).
// Strictly encapsulated: zero exported fields.
type Dispatcher struct {
	mu            sync.RWMutex
	store         *store.Store
	catalog       *catalog.Catalog
	mux           mux.Backend
	pipeline      pipeline.Runner
	scheduler     *scheduler.Engine
	signals       *signals.Extractor
	subagents     SubagentLister // the daemon's list; nil in a process without one
	git           *gittrack.Reconciler
	graphs        *gittrack.Graphs
	where         *coordination.Whereabouts
	uiHook        UIEffectHandler
	focusProvider func() any
	owner         func() bool
	pullApprover  PullApprover
	pullsOut      map[string]bool          // approvals on their way to GitHub, by record
	sendInFlight  map[string]chan struct{} // serializes concurrent sends sharing (paneId, idempotencyKey)
	system        systemDesk
	audio         *audio.Service
	registers     *domain.RegisterBank
	book          *release.Book
	workQueues    *workqueue.Runner
	ciWatcher     *ciwatch.Watcher
	webInfo       func() (url, token string)
}

// Registers returns the shared Vim-style register bank used by TUI, CLI, and MCP.
func (d *Dispatcher) Registers() *domain.RegisterBank { return d.registers }

// SetScheduler attaches the recurring schedule/loop/pomodoro engine to the dispatcher.
func (d *Dispatcher) SetScheduler(sched *scheduler.Engine) {
	d.mu.Lock()
	d.scheduler = sched
	d.mu.Unlock()
	if sched != nil {
		sched.SetInvoker(func(ctx context.Context, actionID string, args map[string]any) (any, error) {
			res, err := d.Execute(ctx, actionID, args)
			if err != nil {
				return nil, err
			}
			return res.Data, nil
		})
	}
}

// New constructs a Dispatcher wiring store, catalog, multiplexer, and pipeline engine.
func New(st *store.Store, cat *catalog.Catalog, m mux.Backend, pipe pipeline.Runner) *Dispatcher {
	if lm, ok := m.(*mux.Multiplexer); ok && lm == nil {
		m = nil
	}
	if pe, ok := pipe.(*pipeline.Engine); ok && pe == nil {
		pipe = nil
	}
	d := &Dispatcher{
		store:     st,
		catalog:   cat,
		mux:       m,
		pipeline:  pipe,
		signals:   signals.NewExtractor(st),
		git:       gittrack.NewReconciler(st),
		graphs:    gittrack.NewGraphs(st, nil),
		where:     coordination.NewWhereabouts(),
		registers: domain.NewRegisterBank(),
		book:      release.NewBook(st),
	}
	if m != nil {
		d.book.SetPaneCloser(m.Close)
	}
	if st != nil {
		st.GuardWrites("view", d.checkView)
	}
	d.guardStarts()
	d.UseMachine(sysmon.Host{})
	if eng, ok := pipe.(*pipeline.Engine); ok && eng != nil {
		eng.SetStepObserver(d.book.StepPassed)
		eng.SetInvoker(func(ctx context.Context, actionID string, args map[string]any) (any, error) {
			res, err := d.Execute(ctx, actionID, args)
			return res.Data, err // what came of it also when it failed
		})
	}
	return d
}

// SetUIHandler attaches the TUI effect handler for interactive UI actions.
func (d *Dispatcher) SetUIHandler(fn UIEffectHandler) {
	d.mu.Lock()
	d.uiHook = fn
	d.mu.Unlock()
}

// SetSignals attaches a shared signal extractor (e.g. from daemon.Server or app.App)
// so prompt scanning shares seen/recent state across hooks, PTY scans, and dispatch actions.
func (d *Dispatcher) SetSignals(ext *signals.Extractor) {
	d.mu.Lock()
	d.signals = ext
	d.mu.Unlock()
	if ext != nil {
		ext.SetTransitionHook(d.AfterExternalTransition)
	}
}

func (d *Dispatcher) scanUserPrompt(ctx context.Context, paneID, taskID, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	d.mu.RLock()
	ext := d.signals
	d.mu.RUnlock()
	if ext == nil {
		return
	}
	ext.ScanUserPrompt(store.Capturing(ctx), strings.TrimSpace(paneID), strings.TrimSpace(taskID), text)
}

// SetFocusProvider attaches an optional callback returning the currently focused
// record or focus context map for typed $focus variable substitution.
func (d *Dispatcher) SetFocusProvider(fn func() any) {
	d.mu.Lock()
	d.focusProvider = fn
	d.mu.Unlock()
}

// SetWebInfo attaches a live local Web UI URL and auth token provider (e.g. from
// daemon.Server, app.App, or standalone `mabu web serve`) so dispatch always knows
// the active Web server port and token even when d.mux is a local *mux.Multiplexer.
func (d *Dispatcher) SetWebInfo(fn func() (url, token string)) {
	d.mu.Lock()
	d.webInfo = fn
	d.mu.Unlock()
}

// Catalog returns the catalog backing this dispatcher.
func (d *Dispatcher) Catalog() *catalog.Catalog { return d.catalog }

// Execute validates and executes any registered catalog action or live dynamic verb record by ID.
func (d *Dispatcher) Execute(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	res, err := d.execute(ctx, actionID, args)
	return res.told(), err
}

func (d *Dispatcher) execute(ctx context.Context, actionID string, args map[string]any) (res Result, err error) {
	spec, ok := d.catalog.Get(actionID)
	var dynSteps []pipeline.StepSpec
	isDynamic := false
	if !ok {
		dynSpec, steps, _, found := d.lookupDynamicVerb(ctx, actionID)
		if !found {
			return Result{}, fmt.Errorf("unknown action %q", actionID)
		}
		spec = dynSpec
		dynSteps = steps
		isDynamic = true
	}
	actionID = spec.ID // the old ID of a renamed action calls it under its new one
	if spec.NotBuilt { // before the names in args are looked up
		return Result{}, domain.NotBuilt(actionID)
	}
	if args == nil {
		args = map[string]any{}
	}
	var fromPane *callerpane.Scope
	userHand := !store.IsByAgent(ctx) && (d.ownersHand(ctx) || (store.IsByUser(ctx) && domain.Origin(ctx) == ""))
	if userHand {
		ctx = store.ByUser(ctx)
	} else {
		ctx = store.ByAgent(ctx)
		paneID, known := callerpane.Of(ctx)
		if !known {
			paneID = d.currentStorePaneID(ctx)
		}
		ctx, fromPane = callerpane.In(ctx, paneID)
	}
	ctx = withStartGate(ctx, d.store)
	// Apply defaults from ParamSpecs.
	merged := make(map[string]any, len(args)+len(spec.Params))
	for _, p := range spec.Params {
		if p.Default != nil {
			merged[p.Name] = p.Default
		}
	}
	for k, v := range args {
		if v != nil && (v != "" || spec.KeepsEmpty(k)) {
			merged[k] = v
		}
	}

	gone, err := d.resolveRefParams(ctx, spec, merged)
	if err != nil {
		return Result{}, err
	}
	defer actionhistory.Track(ctx, d.store, actionID, merged, userHand, &res.Message, &err)()
	res, err = d.perform(ctx, spec, dynSteps, isDynamic, merged)
	artifacts, created := fromPane.CloseAll()
	if err == nil {
		d.linkCallerPaneOutputs(ctx, fromPane.PaneID(), boolArg(merged, withoutProject, false), artifacts, created, &res)
		if len(gone) > 0 {
			res.Message += ", without what is not there any more: " + strings.Join(gone, ", ")
		}
	}
	return res, err
}

func (d *Dispatcher) dispatchHistory(ctx context.Context, id string, args map[string]any) (Result, error) {
	if id == "history.mark" {
		msg, entry, err := mark.Record(ctx, d.store, args, cmp.Or(actionhistory.SurfaceFromContext(ctx), "cli"))
		return Result{ActionID: id, Message: msg, Data: entry}, err
	}
	wrap := func(id, m string, v, x any) Result { return Result{ActionID: id, Message: m, Data: v, Done: x} }
	return actionhistory.Handle(ctx, d.store, d.catalog, id, args, d.execute, wrap)
}

func (d *Dispatcher) callerPaneID(ctx context.Context, args map[string]any) string {
	return callerpane.Resolve(ctx, strArg(args, "paneId"), d.ownersHand(ctx), d.currentStorePaneID)
}

func (d *Dispatcher) linkCallerPaneOutputs(ctx context.Context, callerID string, noProject bool, artifacts, created []domain.Record, res *Result) {
	for _, rec := range artifacts {
		d.relatePaneArtifact(ctx, cmp.Or(rec.StringProp("paneId"), callerID), rec.Ref())
	}
	if callerID == "" || noProject || d.store == nil {
		return
	}
	paneRef := domain.Ref{Kind: "pane", ID: callerID}
	for _, rec := range created {
		if rels, err := d.store.Related(ctx, rec.Ref(), EdgeInProject); !isProjectAssignableKind(rec.Kind) || (err == nil && len(rels) > 0) {
			continue
		}
		if len(d.applyInheritedProjects(ctx, rec, nil, paneRef)) > 0 {
			if doneRec, ok := res.Done.(domain.Record); ok && doneRec.Ref() == rec.Ref() {
				if fresh, gerr := d.store.Get(ctx, rec.Ref()); gerr == nil {
					res.Done = fresh
				}
			}
		}
	}
}

// perform runs an action whose parameters are complete and looked up.
func (d *Dispatcher) perform(ctx context.Context, spec catalog.ActionSpec, dynSteps []pipeline.StepSpec, isDynamic bool, merged map[string]any) (Result, error) {
	actionID := spec.ID
	// Live dynamic kind="verb" records execute through the unified pipeline step runner.
	if isDynamic {
		return d.executeSteps(ctx, spec.ID, spec.Title, spec, dynSteps, merged, false)
	}

	// Declarative catalog compositions execute through the exact same unified step runner.
	if len(spec.Composes) > 0 {
		return d.executeSteps(ctx, actionID, spec.Title, spec, compositionToStepSpecs(spec.Composes), merged, true)
	}

	if spec.Surface == catalog.BackendOnly {
		return d.dispatchBuiltin(ctx, actionID, merged)
	}
	if res, handled, err := d.askWindow(ctx, actionID, merged); handled || err != nil {
		return res, err
	}
	switch spec.Surface {
	case catalog.WindowWithBackendFallback:
		return d.dispatchBuiltin(ctx, actionID, merged)
	default: // catalog.WindowOnly
		return d.handleUIHeadless(ctx, actionID, merged)
	}
}

// Resolve static targets first so dynamic targets use canonical noun kinds. It gives back what
// was left out because it is gone and the action can do without it.
func (d *Dispatcher) resolveRefParams(ctx context.Context, spec catalog.ActionSpec, args map[string]any) (gone []string, err error) {
	for _, dynamic := range []bool{false, true} {
		for _, p := range spec.Params {
			if (p.TargetKindFrom != "") != dynamic {
				continue
			}
			kind := p.TargetKind
			if dynamic {
				kind = strArg(args, p.TargetKindFrom)
			}
			if kind == "" {
				continue
			}
			query := strArg(args, p.Name)
			if query == "" {
				continue
			}
			id, err := d.resolveTargetRef(ctx, kind, query, p.AllowNew)
			if err != nil {
				if p.AllowNew && errors.Is(err, store.ErrNotFound) {
					continue
				}
				if p.MayBeGone && errors.Is(err, store.ErrNotFound) {
					gone, args[p.Name] = append(gone, "the "+kind+" "+query), ""
					continue
				}
				return nil, fmt.Errorf("resolve --%s (%s %q): %w", p.Name, kind, query, err)
			}
			args[p.Name] = id
		}
	}
	return gone, nil
}

func (d *Dispatcher) resolveTargetRef(ctx context.Context, kind, query string, allowNew bool) (string, error) {
	if kind == "action" {
		q := strings.TrimPrefix(strings.TrimSpace(query), "action:")
		specs := d.AllActionSpecs(ctx)
		for _, sp := range specs {
			if sp.ID == q {
				return sp.ID, nil
			}
		}
		rows := make([]domain.Record, 0, len(specs))
		for _, sp := range specs {
			rows = append(rows, domain.Record{
				Kind: "action",
				ID:   sp.ID,
				Props: map[string]any{
					"title":       cmp.Or(strings.TrimSpace(sp.Title), sp.ID),
					"shortLabel":  sp.ShortLabel,
					"description": sp.Description,
				},
			})
		}
		rec, err := store.ResolveCandidates("action", "title", q, rows)
		return rec.ID, err
	}
	if kind == "mode" {
		q := strings.TrimPrefix(strings.TrimSpace(query), "mode:")
		switch strings.ToLower(q) {
		case "normal", "insert", "terminal", "picker", "live", "global":
			return strings.ToLower(q), nil
		}
	}
	if kind == "noun" {
		// A kind can already have records without having a schema.
		rows, err := d.store.List(ctx, domain.Query{Kind: query, Limit: 1})
		if err != nil {
			return "", err
		}
		if len(rows) > 0 {
			return query, nil
		}
	}
	if kind == "change" {
		id := strings.TrimPrefix(query, "change:")
		if _, err := d.store.Get(ctx, domain.Ref{Kind: "change", ID: id}); errors.Is(err, store.ErrNotFound) && store.IsRunningChangeID(id) {
			return id, nil
		}
	}
	live := kind == "pane" && d.mux != nil
	if !live && !allowNew {
		rec, err := d.store.ResolveRef(ctx, kind, query)
		return rec.ID, d.store.NotAnother(ctx, domain.Ref{Kind: kind, ID: strings.TrimPrefix(query, kind+":")}, rec, err)
	}
	if live {
		if _, ok := d.mux.Get(query); ok {
			return query, nil
		}
	}
	// The record of a pane that was closed is archived, and its ID still means it.
	if rec, err := d.store.Get(ctx, domain.Ref{Kind: kind, ID: strings.TrimPrefix(query, kind+":")}); !errors.Is(err, store.ErrNotFound) {
		return rec.ID, err
	}
	rows, err := d.store.List(ctx, domain.Query{Kind: kind})
	if err != nil {
		return "", err
	}
	if live {
		seen := map[string]bool{}
		for _, row := range rows {
			seen[row.ID] = true
		}
		for _, pane := range d.mux.List() {
			if !seen[pane.ID] {
				rows = append(rows, domain.Record{Kind: kind, ID: pane.ID, Props: map[string]any{"title": pane.Title}})
			}
		}
	}
	label := d.store.LabelPropForKind(ctx, kind)
	if allowNew {
		// A new name must never bind to text buried in unrelated properties, and a new ID to
		// nothing that is only similar.
		enough := domain.ScoreLabelFuzzy
		if domain.NamesID(kind, query, rows) {
			enough = domain.ScoreExactLabel
		}
		rows = slices.DeleteFunc(rows, func(row domain.Record) bool {
			score, _ := domain.MatchRecord(row, label, query)
			return score < enough
		})
	}
	rec, err := store.ResolveCandidates(kind, label, query, rows)
	return rec.ID, err
}

// Resolve references in property updates and creation using the same schema.
func (d *Dispatcher) resolveProperties(ctx context.Context, kind string, props map[string]any, parseScalar bool) error {
	noun, err := d.store.Get(ctx, domain.Ref{Kind: "noun", ID: kind})
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	schema := d.store.NounSchema(ctx, noun)
	for name, value := range props {
		typed, target, err := typedValue(schema, name, value, parseScalar)
		if err != nil {
			return err
		}
		if target != "" {
			query := domain.FormatValue(value)
			id, err := d.resolveTargetRef(ctx, target, query, false)
			if err != nil {
				return fmt.Errorf("resolve %s (%s %q): %w", name, target, query, err)
			}
			typed = id
		}
		props[name] = typed
	}
	return nil
}

// typedValue is a text as the type of its property wants it. target is the noun of the record that
// it names, when it names one; then the value is still what the caller wrote.
func typedValue(schema domain.NounSchema, name string, value any, parseScalar bool) (typed any, target string, err error) {
	query, ok := value.(string)
	if !ok || query == "" {
		return value, "", nil
	}
	prop, ok := schema.PropertySpec(name)
	switch {
	case prop.Type == domain.PropInt:
		n, err := strconv.Atoi(strings.TrimSpace(query))
		if err != nil {
			return nil, "", fmt.Errorf("%s requires an integer: %w", name, err)
		}
		return n, "", nil
	case ok && prop.Type == domain.PropRef && prop.TargetKind != "":
		return value, prop.TargetKind, nil
	case parseScalar && (!ok || prop.Type == domain.PropBool || prop.Type == domain.PropJSON):
		return parseTypedValue(query), "", nil
	}
	return value, "", nil
}

func strArg(args map[string]any, key string) string {
	v, ok := args[key]
	if !ok || v == nil {
		return ""
	}
	return strings.TrimSpace(domain.FormatValue(v))
}

func boolArg(args map[string]any, key string, def bool) bool {
	v, ok := args[key]
	if !ok || v == nil {
		return def
	}
	switch t := v.(type) {
	case bool:
		return t
	case string:
		s := strings.ToLower(strings.TrimSpace(t))
		if s == "true" || s == "1" || s == "yes" {
			return true
		}
		if s == "false" || s == "0" || s == "no" {
			return false
		}
	}
	return def
}

func intArg(args map[string]any, key string) int {
	v, ok := args[key]
	if !ok || v == nil {
		return 0
	}
	switch t := v.(type) {
	case int:
		return t
	case int64:
		return int(t)
	case float64:
		return int(t)
	case string:
		var n int
		_, _ = fmt.Sscanf(t, "%d", &n)
		return n
	}
	return 0
}

func jsonMapArg(args map[string]any, key string) map[string]any {
	switch t := args[key].(type) {
	case map[string]any:
		return t
	case string:
		out := map[string]any{}
		if strings.TrimSpace(t) != "" {
			_ = json.Unmarshal([]byte(t), &out)
		}
		return out
	}
	return map[string]any{}
}

// envArg is the env argument of an action as KEY=VALUE, sorted.
func envArg(args map[string]any) []string {
	vars := jsonMapArg(args, "env")
	var out []string
	for _, k := range slices.Sorted(maps.Keys(vars)) {
		if k != "" && !strings.ContainsAny(k, "=\x00") {
			out = append(out, k+"="+domain.FormatValue(vars[k]))
		}
	}
	return out
}

func parseTypedValue(raw string) any {
	s := strings.TrimSpace(raw)
	if s == "true" {
		return true
	}
	if s == "false" {
		return false
	}
	if (strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}")) || (strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]")) {
		var parsed any
		if err := json.Unmarshal([]byte(s), &parsed); err == nil {
			return parsed
		}
	}
	return raw
}
