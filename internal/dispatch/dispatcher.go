package dispatch

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"bright/internal/catalog"
	"bright/internal/domain"
	"bright/internal/mux"
	"bright/internal/pipeline"
	"bright/internal/scheduler"
	"bright/internal/store"
)

// Result is the immutable structured response returned by every catalog action.
type Result struct {
	ActionID string         `json:"actionId"`
	Message  string         `json:"message"`
	Data     any            `json:"data,omitempty"`
	UIEffect string         `json:"uiEffect,omitempty"`
	Meta     map[string]any `json:"meta,omitempty"`
}

// UIEffectHandler optionally handles UI-layer actions when running inside the TUI.
type UIEffectHandler func(actionID string, args map[string]any) (Result, bool, error)

// Dispatcher is the single unified execution gateway for all 5 surfaces
// (Keybindings, Command Palette, Help/Config, CLI, and MCP).
// Strictly encapsulated: zero exported fields.
type Dispatcher struct {
	mu        sync.RWMutex
	store     *store.Store
	catalog   *catalog.Catalog
	mux       *mux.Multiplexer
	pipeline  *pipeline.Engine
	scheduler *scheduler.Engine
	uiHook    UIEffectHandler
}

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
func New(st *store.Store, cat *catalog.Catalog, m *mux.Multiplexer, pipe *pipeline.Engine) *Dispatcher {
	d := &Dispatcher{
		store:    st,
		catalog:  cat,
		mux:      m,
		pipeline: pipe,
	}
	if pipe != nil {
		pipe.SetInvoker(func(ctx context.Context, actionID string, args map[string]any) (any, error) {
			res, err := d.Execute(ctx, actionID, args)
			if err != nil {
				return nil, err
			}
			return res.Data, nil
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

// Catalog returns the catalog backing this dispatcher.
func (d *Dispatcher) Catalog() *catalog.Catalog {
	return d.catalog
}

// Execute validates and executes any registered catalog action by ID.
func (d *Dispatcher) Execute(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	spec, ok := d.catalog.Get(actionID)
	if !ok {
		return Result{}, fmt.Errorf("unknown action %q", actionID)
	}
	if args == nil {
		args = map[string]any{}
	}
	// Apply defaults from ParamSpecs.
	merged := make(map[string]any, len(args)+len(spec.Params))
	for _, p := range spec.Params {
		if p.Default != nil {
			merged[p.Name] = p.Default
		}
	}
	for k, v := range args {
		if v != nil && v != "" {
			merged[k] = v
		}
	}

	// Declarative data-driven compositions execute through this exact same Execute gateway.
	if len(spec.Composes) > 0 {
		var stepResults []Result
		for _, step := range spec.Composes {
			stepArgs := make(map[string]any, len(step.Args)+len(merged))
			for k, v := range merged {
				stepArgs[k] = v
			}
			for k, v := range step.Args {
				stepArgs[k] = v
			}
			res, err := d.Execute(ctx, step.Action, stepArgs)
			if err != nil {
				return Result{}, fmt.Errorf("%s -> %s: %w", actionID, step.Action, err)
			}
			stepResults = append(stepResults, res)
		}
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("Executed %s (%d steps)", spec.Title, len(stepResults)),
			Data:     stepResults,
		}, nil
	}

	// UI actions route through the active TUI hook when attached.
	if strings.HasPrefix(actionID, "ui.") || strings.HasPrefix(actionID, "feed.") || actionID == "artifacts.browse" || actionID == "pane.attach" || actionID == "pane.cycle_layout" || actionID == "pane.zoom" || actionID == "turn.toggle_expand" || actionID == "turn.open_pane" {
		d.mu.RLock()
		hook := d.uiHook
		d.mu.RUnlock()
		if hook != nil {
			if res, handled, err := hook(actionID, merged); handled || err != nil {
				res.ActionID = actionID
				return res, err
			}
		}
		return d.handleUIHeadless(ctx, actionID, merged)
	}

	return d.dispatchBuiltin(ctx, actionID, merged)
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
	v, ok := args[key]
	if !ok || v == nil {
		return map[string]any{}
	}
	switch t := v.(type) {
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
