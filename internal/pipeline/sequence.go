package pipeline

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"bright/internal/domain"
)

// DefaultMaxCallDepth bounds nested composed-verb and pipeline invocation depth
// to guarantee termination even when distinct verbs chain deeply.
const DefaultMaxCallDepth = 16

var (
	// ErrCycleDetected is returned when a composed verb or pipeline recursively invokes
	// an ancestor already active on the current execution call stack.
	ErrCycleDetected = errors.New("cycle detected in step execution")
	// ErrMaxCallDepth is returned when nested step execution exceeds MaxDepth.
	ErrMaxCallDepth = errors.New("maximum step call depth exceeded")
)

type callStackKey struct{}

type callStack struct {
	frames   []string
	maxDepth int
}

// EnterCall pushes frameID onto the execution call stack in ctx, returning
// ErrCycleDetected if frameID is already active or ErrMaxCallDepth if depth
// exceeds maxDepth (defaulting to DefaultMaxCallDepth when <= 0).
func EnterCall(ctx context.Context, frameID string, maxDepth int) (context.Context, error) {
	frameID = strings.TrimSpace(frameID)
	if frameID == "" {
		return ctx, nil
	}
	var prev callStack
	if existing, ok := ctx.Value(callStackKey{}).(callStack); ok {
		prev = existing
	}
	limit := prev.maxDepth
	if maxDepth > 0 && (limit == 0 || maxDepth < limit) {
		limit = maxDepth
	}
	if limit <= 0 {
		limit = DefaultMaxCallDepth
	}
	if slices.Contains(prev.frames, frameID) {
		chain := append(append([]string(nil), prev.frames...), frameID)
		return ctx, fmt.Errorf("%w: %s", ErrCycleDetected, strings.Join(chain, " -> "))
	}
	if len(prev.frames) >= limit {
		chain := append(append([]string(nil), prev.frames...), frameID)
		return ctx, fmt.Errorf("%w (%d): %s", ErrMaxCallDepth, limit, strings.Join(chain, " -> "))
	}
	next := callStack{
		frames:   append(append([]string(nil), prev.frames...), frameID),
		maxDepth: limit,
	}
	return context.WithValue(ctx, callStackKey{}, next), nil
}

// CallDepth returns the current nested composed-verb / pipeline call depth in ctx.
func CallDepth(ctx context.Context) int {
	if st, ok := ctx.Value(callStackKey{}).(callStack); ok {
		return len(st.frames)
	}
	return 0
}

// CallFrames returns a copy of the active call stack frames in ctx.
func CallFrames(ctx context.Context) []string {
	if st, ok := ctx.Value(callStackKey{}).(callStack); ok {
		return append([]string(nil), st.frames...)
	}
	return nil
}

// StepOutcome captures both the typed structured data (propagated into $last)
// and text output of a single executed step in a unified sequence.
type StepOutcome struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	Action     string `json:"action,omitempty"`
	Status     string `json:"status"` // passed, failed, cancelled
	Data       any    `json:"data,omitempty"`
	Output     string `json:"output,omitempty"`
	DurationMs int64  `json:"durationMs"`
}

// SequenceResult summarizes the outcome of running a step sequence.
type SequenceResult struct {
	CallerID string        `json:"callerId,omitempty"`
	Status   string        `json:"status"` // passed, failed, cancelled
	Steps    []StepOutcome `json:"steps"`
	Last     any           `json:"last,omitempty"`
	Output   string        `json:"output,omitempty"`
}

// StepExecFunc executes one already-expanded step and returns (structuredData, textOutput, error).
// When nil in SequenceOptions, RunSequence executes record/action, shell, and gate steps natively.
type StepExecFunc func(ctx context.Context, index int, step StepSpec, scope Scope) (data any, output string, err error)

// SequenceOptions configures unified sequential step execution for both composed verbs
// and multi-step pipelines.
type SequenceOptions struct {
	CallerID   string
	MaxDepth   int
	Scope      Scope
	Cwd        string
	Env        []string
	Invoker    ActionInvoker
	ExecStep   StepExecFunc
	MayStart   startGate // asked before a shell step starts; without it none does
	BeforeStep func(ctx context.Context, index int, step StepSpec, scope *Scope)
	AfterStep  func(ctx context.Context, index int, step StepSpec, outcome StepOutcome, err error)
}

// RunSequence is the single unified step runner shared by composed verbs and pipelines.
// It enforces cycle & call-depth guards, performs typed $args/$task/$last/$record/$focus
// expansion before each step, executes steps strictly serially, and threads $last forward.
func RunSequence(ctx context.Context, steps []StepSpec, opts SequenceOptions) (SequenceResult, error) {
	res := SequenceResult{
		CallerID: opts.CallerID,
		Status:   "passed",
		Steps:    make([]StepOutcome, 0, len(steps)),
	}
	var err error
	if opts.CallerID != "" {
		ctx, err = EnterCall(ctx, opts.CallerID, opts.MaxDepth)
		if err != nil {
			res.Status = "failed"
			return res, err
		}
	}

	scope := opts.Scope
	scope.Args = cloneScopeArgs(opts.Scope.Args)

	for i, raw := range steps {
		if ctx.Err() != nil {
			res.Status = "cancelled"
			return res, ctx.Err()
		}

		step := normalizeStepSpec(raw, i)
		if opts.BeforeStep != nil {
			opts.BeforeStep(ctx, i, step, &scope)
		}
		if ctx.Err() != nil {
			res.Status = "cancelled"
			return res, ctx.Err()
		}

		expanded := ExpandStep(step, scope)
		started := time.Now()

		var data any
		var out string
		var stepErr error
		if opts.ExecStep != nil {
			data, out, stepErr = opts.ExecStep(ctx, i, expanded, scope)
		} else {
			data, out, stepErr = executeDefaultStep(ctx, expanded, scope, opts)
		}

		outcome := StepOutcome{
			ID:         step.ID,
			Name:       step.Name,
			Kind:       step.Kind,
			Action:     expanded.Action,
			Status:     "passed",
			Data:       data,
			Output:     out,
			DurationMs: time.Since(started).Milliseconds(),
		}
		if ctx.Err() != nil {
			outcome.Status = "cancelled"
			res.Steps = append(res.Steps, outcome)
			if opts.AfterStep != nil {
				opts.AfterStep(ctx, i, expanded, outcome, ctx.Err())
			}
			res.Status = "cancelled"
			return res, ctx.Err()
		}
		stepErr = afterOthers(i, stepErr)
		if stepErr != nil {
			outcome.Status = "failed"
			if outcome.Output == "" {
				outcome.Output = stepErr.Error()
			}
			res.Steps = append(res.Steps, outcome)
			if opts.AfterStep != nil {
				opts.AfterStep(ctx, i, expanded, outcome, stepErr)
			}
			res.Status = "failed"
			if opts.CallerID != "" {
				return res, fmt.Errorf("%s -> %s: %w", opts.CallerID, stepLabel(step), stepErr)
			}
			return res, fmt.Errorf("step %d (%s): %w", i+1, stepLabel(step), stepErr)
		}

		res.Steps = append(res.Steps, outcome)
		if opts.AfterStep != nil {
			opts.AfterStep(ctx, i, expanded, outcome, nil)
		}

		if data != nil {
			scope.Last = data
		} else {
			scope.Last = out
		}
		scope.LastOutput = out
		res.Last = scope.Last
		res.Output = out
	}
	return res, nil
}

func normalizeStepSpec(step StepSpec, idx int) StepSpec {
	if strings.TrimSpace(step.Kind) == "" {
		switch {
		case strings.TrimSpace(step.Action) != "":
			step.Kind = "record"
		case strings.TrimSpace(step.Command) != "":
			step.Kind = "shell"
		case strings.TrimSpace(step.Expect) != "":
			step.Kind = "gate"
		case strings.TrimSpace(step.Prompt) != "":
			step.Kind = "agent"
		default:
			step.Kind = "record"
		}
	}
	if strings.TrimSpace(step.ID) == "" {
		step.ID = fmt.Sprintf("step-%d", idx+1)
	}
	if strings.TrimSpace(step.Name) == "" {
		step.Name = cmp.Or(step.Action, step.Command, step.Kind, step.ID)
	}
	return step
}

func stepLabel(step StepSpec) string {
	return cmp.Or(step.Action, step.Name, step.ID, step.Kind)
}

func executeDefaultStep(ctx context.Context, step StepSpec, scope Scope, opts SequenceOptions) (any, string, error) {
	switch strings.ToLower(strings.TrimSpace(step.Kind)) {
	case "record", "action", "verb":
		if opts.Invoker == nil {
			return nil, "", fmt.Errorf("no action invoker wired for %s step %q", step.Kind, step.Action)
		}
		if strings.TrimSpace(step.Action) == "" {
			return nil, "", fmt.Errorf("step %q requires an action id", step.Name)
		}
		data, err := opts.Invoker(ctx, step.Action, step.Args)
		if err != nil {
			return nil, "", err
		}
		return data, stringifyStepData(data), nil

	case "shell":
		cwd := domain.ResolveCwd(opts.Cwd)
		if err := domain.CheckCwd(cwd); err != nil {
			return nil, "", err
		}
		if err := opts.MayStart.mayStart(ctx, domain.ProgramStart{Text: step.Command}); err != nil {
			return nil, "", err
		}
		cmd := exec.CommandContext(ctx, "sh", "-c", step.Command)
		cmd.Dir = cwd
		if len(opts.Env) > 0 {
			cmd.Env = append(os.Environ(), opts.Env...)
		}
		var buf bytes.Buffer
		cmd.Stdout = &buf
		cmd.Stderr = &buf
		err := cmd.Run()
		out := strings.TrimSpace(buf.String())
		return out, out, err

	case "gate":
		want := strings.TrimSpace(step.Expect)
		if want == "" {
			return "gate passed", "gate passed", nil
		}
		if !strings.Contains(strings.ToLower(scope.LastOutput), strings.ToLower(want)) {
			return scope.LastOutput, scope.LastOutput, fmt.Errorf("gate failed: expected %q in prior output", want)
		}
		msg := fmt.Sprintf("gate matched %q", want)
		return msg, msg, nil

	default:
		return nil, "", fmt.Errorf("unknown step kind %q", step.Kind)
	}
}

func stringifyStepData(data any) string {
	if data == nil {
		return ""
	}
	if s, ok := data.(string); ok {
		return s
	}
	b, err := json.Marshal(data)
	if err != nil {
		return fmt.Sprint(data)
	}
	return string(b)
}
