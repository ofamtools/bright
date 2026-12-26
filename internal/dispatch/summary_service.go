package dispatch

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"bright/internal/domain"
	"bright/internal/store"
	"bright/internal/turntext"
)

const defaultSummaryTimeout = 45 * time.Second

// SummaryConfig captures runtime summarization settings read from store settings.
type SummaryConfig struct {
	Mode, Harness, Model, WriteMode string
	Timeout                         time.Duration
	AutoTag                         bool
	AutoSummarize                   bool
}

// AgentSummaryRequest describes one headless summarization CLI invocation.
type AgentSummaryRequest struct {
	Scope, ReportID, Harness, Binary, Model, WriteMode, Prompt, Cwd string
	TargetRef                                                       domain.Ref
	Timeout                                                         time.Duration
	System                                                          string // if set, the harness only answers, without tools
}

// AgentSummaryResponse captures raw output from a headless summarization CLI invocation.
type AgentSummaryResponse struct {
	Stdout, Stderr, Harness, Model string
	ExitCode                       int
	Duration                       time.Duration
}

// AgentRunner invokes a headless AI CLI (or deterministic test double) to produce a summary.
type AgentRunner func(ctx context.Context, req AgentSummaryRequest) (AgentSummaryResponse, error)

// SummaryRequest configures a multi-level summarization run across turn, pane, task, or project scope.
type SummaryRequest struct {
	Scope, TargetID, Mode, Harness, Model, WriteMode, PromptID string
	TailLines                                                  []string
	Timeout                                                    time.Duration
	SkipIfEmpty                                                bool
	Runner                                                     AgentRunner
}

// SummaryRunResult reports the outcome and persisted summary_report record for one run.
type SummaryRunResult struct {
	Report                                         domain.Record
	Output                                         domain.AgentSummaryOutput
	Status, Mode, Harness, Model, WriteMode, Error string
	PromptID                                       string
	DurationMs                                     int64
	Fallback, Skipped                              bool
}

var (
	summaryRunnerMu       sync.RWMutex
	summaryRunnerOverride AgentRunner
)

// SetSummaryAgentRunner installs a process-wide AgentRunner override (for tests) and returns a restore func.
func SetSummaryAgentRunner(fn AgentRunner) func() {
	summaryRunnerMu.Lock()
	prev := summaryRunnerOverride
	summaryRunnerOverride = fn
	summaryRunnerMu.Unlock()
	return func() {
		summaryRunnerMu.Lock()
		summaryRunnerOverride = prev
		summaryRunnerMu.Unlock()
	}
}

func resolveSummaryAgentRunner(override AgentRunner) AgentRunner {
	if override != nil {
		return override
	}
	summaryRunnerMu.RLock()
	fn := summaryRunnerOverride
	summaryRunnerMu.RUnlock()
	if fn != nil {
		return fn
	}
	return ExecSummaryAgent
}

func listKind(ctx context.Context, st *store.Store, kind string) []domain.Record {
	rows, _ := st.List(ctx, domain.Query{Kind: kind})
	return rows
}

func listByPane(ctx context.Context, st *store.Store, kind, paneID string) []domain.Record {
	rows, _ := st.List(ctx, domain.Query{Kind: kind, Filters: map[string]string{"paneId": paneID}})
	return rows
}

func settingString(ctx context.Context, st *store.Store, id string) (string, bool) {
	rec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: id})
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(rec.StringProp("value")), true
}

// LoadSummaryConfig reads summary.* settings from the store with safe defaults.
func LoadSummaryConfig(ctx context.Context, st *store.Store) SummaryConfig {
	cfg := SummaryConfig{
		Mode: domain.SummaryModeHeuristic, Harness: "auto",
		WriteMode: domain.SummaryWriteJSON, Timeout: defaultSummaryTimeout,
		AutoTag: true, AutoSummarize: true,
	}
	if st == nil {
		return cfg
	}
	if v, ok := settingString(ctx, st, "summary.mode"); ok {
		if m := domain.NormalizeSummaryMode(v); m != "" {
			cfg.Mode = m
		}
	}
	if v, ok := settingString(ctx, st, "summary.harness"); ok && v != "" {
		cfg.Harness = v
	} else if defH, ok := settingString(ctx, st, "agent.default_harness"); ok && defH != "" {
		cfg.Harness = defH
	}
	if v, ok := settingString(ctx, st, "summary.model"); ok {
		cfg.Model = v
	}
	if v, ok := settingString(ctx, st, "summary.write_mode"); ok {
		cfg.WriteMode = domain.NormalizeSummaryWriteMode(v)
	}
	if rec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: "summary.timeout_sec"}); err == nil {
		if sec := rec.IntProp("value"); sec > 0 {
			cfg.Timeout = time.Duration(sec) * time.Second
		} else if parsed, perr := strconv.Atoi(strings.TrimSpace(rec.StringProp("value"))); perr == nil && parsed > 0 {
			cfg.Timeout = time.Duration(parsed) * time.Second
		}
	}
	cfg.AutoTag = settingBool(ctx, st, "summary.auto_tag", true)
	cfg.AutoSummarize = settingBool(ctx, st, "summary.auto_summarize", true)
	return cfg
}

// ExecSummaryAgent is the default production AgentRunner that runs the configured headless CLI
// under a strict context timeout and captures structured stdout/stderr.
func ExecSummaryAgent(ctx context.Context, req AgentSummaryRequest) (AgentSummaryResponse, error) {
	if os.Getenv("BRIGHT_NO_EXEC") == "1" {
		return AgentSummaryResponse{Harness: req.Harness, Model: req.Model}, errors.New("headless summary agent disabled (BRIGHT_NO_EXEC=1)")
	}
	if testing.Testing() && os.Getenv("BRIGHT_TEST_EXEC_SUMMARY") != "1" {
		return AgentSummaryResponse{Harness: req.Harness, Model: req.Model}, errors.New("headless summary agent disabled during go test (set BRIGHT_TEST_EXEC_SUMMARY=1 to enable)")
	}
	harness, binary := strings.ToLower(strings.TrimSpace(req.Harness)), strings.TrimSpace(req.Binary)
	if harness == "" || harness == "auto" {
		for _, cand := range []string{"claude", "codex", "gemini"} {
			if _, err := exec.LookPath(cand); err == nil {
				harness = cand
				binary = cmp.Or(binary, cand)
				break
			}
		}
		if harness == "" || harness == "auto" {
			return AgentSummaryResponse{Harness: "auto", Model: req.Model}, errors.New("no supported summary harness binary found (tried claude, codex, gemini)")
		}
	}
	bin, args := domain.BuildHeadlessSummaryCommand(harness, binary, req.Model, req.WriteMode, req.Prompt)
	if req.System != "" {
		var err error
		if bin, args, err = domain.BuildHeadlessJudgeCommand(harness, binary, req.Model, req.System, req.Prompt); err != nil {
			return AgentSummaryResponse{Harness: harness, Model: req.Model}, err
		}
	}
	resolvedBin, err := exec.LookPath(bin)
	if err != nil {
		return AgentSummaryResponse{Harness: harness, Model: req.Model}, fmt.Errorf("summary harness binary %q not found: %w", bin, err)
	}
	timeout := req.Timeout
	if timeout <= 0 {
		timeout = defaultSummaryTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, resolvedBin, args...)
	if strings.TrimSpace(req.Cwd) != "" {
		cmd.Dir = req.Cwd
	}
	cmd.Env = append(os.Environ(),
		"BRIGHT_SUMMARY_REPORT_ID="+req.ReportID,
		"BRIGHT_SUMMARY_SCOPE="+req.Scope,
		"BRIGHT_SUMMARY_TARGET="+req.TargetRef.String(),
		"BRIGHT_SUMMARY_WRITE_MODE="+req.WriteMode,
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = time.Second // a child that keeps the output open must not hang us

	start := time.Now()
	runErr := cmd.Run()
	resp := AgentSummaryResponse{
		Stdout: stdout.String(), Stderr: stderr.String(),
		Harness: harness, Model: req.Model, Duration: time.Since(start),
	}
	if runErr != nil {
		var exitErr *exec.ExitError
		resp.ExitCode = -1
		if errors.As(runErr, &exitErr) {
			resp.ExitCode = exitErr.ExitCode()
		}
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return resp, fmt.Errorf("summary agent %s timed out after %s: %w", harness, timeout, context.DeadlineExceeded)
		}
		return resp, fmt.Errorf("summary agent %s failed (exit %d): %s", harness, resp.ExitCode, cmp.Or(strings.TrimSpace(resp.Stderr), runErr.Error()))
	}
	return resp, nil
}

// IsSummaryIgnored checks whether a sourceKind or specific kind:id is marked "don't care".
// (Implementation lives in summary_outgoing.go to keep summary_service.go concise.)

// projectForRefs resolves the primary project ID and title attached to any of the candidate refs.
func projectForRefs(ctx context.Context, st *store.Store, refs ...domain.Ref) (string, string) {
	lookup := func(pid string) (string, string) {
		if proj, err := st.Get(ctx, domain.Ref{Kind: "project", ID: pid}); err == nil {
			return proj.ID, proj.Title()
		}
		return pid, pid
	}
	for _, ref := range refs {
		if ref.IsZero() {
			continue
		}
		if rec, err := st.Get(ctx, ref); err == nil {
			if rec.Kind == "project" {
				return rec.ID, rec.Title()
			}
			if pid := strings.TrimSpace(rec.StringProp("projectId")); pid != "" {
				return lookup(pid)
			}
		}
		for _, edge := range []string{"in_project", "projectId"} {
			rels, _ := st.Related(ctx, ref, edge)
			for _, rel := range rels {
				if rel.To.Kind == "project" {
					return lookup(rel.To.ID)
				}
				if rel.From.Kind == "project" {
					return lookup(rel.From.ID)
				}
			}
		}
	}
	return "", ""
}

func resolveSummaryPrompt(ctx context.Context, st *store.Store, scope string, targetRef domain.Ref, projID, explicitID string) domain.SavedSummaryPrompt {
	if st == nil {
		return domain.SavedSummaryPrompt{}
	}
	if id := strings.TrimSpace(explicitID); id != "" {
		if rec, err := st.Get(ctx, domain.Ref{Kind: "prompt", ID: id}); err == nil {
			return domain.ExtractSummaryPrompt(rec)
		}
	}
	for _, owner := range []domain.Ref{targetRef, {Kind: "project", ID: projID}} {
		if owner.IsZero() {
			continue
		}
		rels, _ := st.Related(ctx, owner, "summary_prompt")
		var relatedPrompts []domain.Record
		for _, rel := range rels {
			other := rel.To
			if other == owner {
				other = rel.From
			}
			if other.Kind == "prompt" {
				if rec, err := st.Get(ctx, other); err == nil {
					relatedPrompts = append(relatedPrompts, rec)
				}
			}
		}
		if p, ok := domain.SelectRelatedSummaryPrompt(scope, relatedPrompts); ok {
			return p
		}
	}
	if p, ok := domain.SelectSummaryPrompt(scope, projID, listKind(ctx, st, "prompt")); ok {
		return p
	}
	return domain.SavedSummaryPrompt{}
}

type scopeData struct {
	targetRef                                                    domain.Ref
	targetTitle, paneID, taskID, laneID, projectID, cwd, turnSum string
	heuristic                                                    domain.PaneSummaryOutput
	contextText                                                  string
	runningSvcs                                                  []domain.Record
	empty                                                        bool
}

func collectSummaryScope(ctx context.Context, st *store.Store, scope, targetID string, tailLines []string) (scopeData, error) {
	switch scope {
	case domain.SummaryScopeTurn:
		tr, err := st.Get(ctx, domain.Ref{Kind: "turn", ID: targetID})
		if err != nil {
			return scopeData{}, err
		}
		tr = turntext.Whole(ctx, st, tr)
		paneID, taskID, laneID := tr.StringProp("paneId"), tr.StringProp("taskId"), tr.StringProp("laneId")
		paneTitle, taskTitle, cwd := "", "", ""
		if paneID != "" {
			if p, perr := st.Get(ctx, domain.Ref{Kind: "pane", ID: paneID}); perr == nil {
				paneTitle, cwd = p.Title(), p.StringProp("cwd")
				taskID = cmp.Or(taskID, p.StringProp("taskId"))
				laneID = cmp.Or(laneID, p.StringProp("laneId"))
			}
		}
		if taskID != "" {
			if tk, terr := st.Get(ctx, domain.Ref{Kind: "task", ID: taskID}); terr == nil {
				taskTitle, cwd = tk.Title(), cmp.Or(cwd, tk.StringProp("cwd"))
				laneID = cmp.Or(laneID, tk.StringProp("laneId"))
			}
		}
		projID, projTitle := projectForRefs(ctx, st, tr.Ref(), domain.Ref{Kind: "pane", ID: paneID}, domain.Ref{Kind: "task", ID: taskID})
		in := domain.TurnSummaryInput{Turn: tr, PaneTitle: paneTitle, TaskTitle: taskTitle, ProjectTitle: projTitle, FallbackTail: tailLines}
		return scopeData{
			targetRef: tr.Ref(), targetTitle: cmp.Or(tr.Title(), tr.ID),
			paneID: paneID, taskID: taskID, laneID: laneID, projectID: projID, cwd: cwd,
			heuristic: domain.BuildTurnSummaryReport(in), turnSum: domain.BuildTurnSummary(tr, tailLines),
			contextText: domain.RenderTurnSummaryContext(in),
		}, nil

	case domain.SummaryScopePane:
		paneRec, err := st.Get(ctx, domain.Ref{Kind: "pane", ID: targetID})
		if err != nil {
			paneRec = domain.Record{ID: targetID, Kind: "pane", Props: map[string]any{"title": targetID, "runStatus": "idle"}}
		}
		in, empty := domain.AssemblePaneSummaryInput(paneRec, "", "",
			listByPane(ctx, st, "turn", targetID), listByPane(ctx, st, "document", targetID),
			listByPane(ctx, st, "link", targetID), listByPane(ctx, st, "service", targetID))
		taskID := paneRec.StringProp("taskId")
		if taskID == "" && len(in.Turns) > 0 {
			taskID = in.Turns[0].StringProp("taskId")
		}
		if taskID != "" {
			if tk, terr := st.Get(ctx, domain.Ref{Kind: "task", ID: taskID}); terr == nil {
				in.TaskTitle = tk.Title()
			}
		}
		projID, projTitle := projectForRefs(ctx, st, paneRec.Ref(), domain.Ref{Kind: "task", ID: taskID})
		in.ProjectTitle = projTitle
		return scopeData{
			targetRef: paneRec.Ref(), targetTitle: cmp.Or(paneRec.Title(), targetID),
			paneID: targetID, taskID: taskID, laneID: paneRec.StringProp("laneId"), projectID: projID, cwd: paneRec.StringProp("cwd"),
			heuristic: domain.BuildPaneSummaryReport(in), contextText: domain.RenderPaneSummaryContext(in),
			runningSvcs: in.RunningServices, empty: empty,
		}, nil

	case domain.SummaryScopeTask:
		tk, err := st.Get(ctx, domain.Ref{Kind: "task", ID: targetID})
		if err != nil {
			return scopeData{}, err
		}
		projID, projTitle := projectForRefs(ctx, st, tk.Ref())
		in := domain.AssembleTaskSummaryInput(tk, projTitle,
			listKind(ctx, st, "task"), listKind(ctx, st, "pane"), listKind(ctx, st, "turn"),
			append(listKind(ctx, st, "question"), listKind(ctx, st, "decision")...), listKind(ctx, st, "document"), listKind(ctx, st, "link"), listKind(ctx, st, "service"))
		return scopeData{
			targetRef: tk.Ref(), targetTitle: cmp.Or(tk.Title(), tk.ID),
			taskID: tk.ID, projectID: projID, cwd: tk.StringProp("cwd"),
			heuristic: domain.BuildTaskSummaryReport(in), contextText: domain.RenderTaskSummaryContext(in),
			runningSvcs: in.RunningServices,
		}, nil

	case domain.SummaryScopeLane:
		return collectLaneScope(ctx, st, targetID)

	case domain.SummaryScopeProject:
		proj, err := st.Get(ctx, domain.Ref{Kind: "project", ID: targetID})
		if err != nil {
			return scopeData{}, err
		}
		in := domain.AssembleProjectSummaryInput(proj,
			listKind(ctx, st, "task"), listKind(ctx, st, "pane"), listKind(ctx, st, "turn"),
			listKind(ctx, st, "document"), listKind(ctx, st, "link"), listKind(ctx, st, "service"))
		return scopeData{
			targetRef: proj.Ref(), targetTitle: cmp.Or(proj.Title(), proj.ID),
			projectID: proj.ID, cwd: proj.StringProp("cwd"),
			heuristic: domain.BuildProjectSummaryReport(in), contextText: domain.RenderProjectSummaryContext(in),
			runningSvcs: in.RunningServices,
		}, nil

	default:
		return scopeData{}, fmt.Errorf("unsupported summary scope %q (expected turn, pane, task, lane, or project)", scope)
	}
}

func upsertUnreadSummaryReport(ctx context.Context, st *store.Store, sourceKind, sourceID string, props map[string]any) (domain.Record, error) {
	for _, r := range listKind(ctx, st, "summary_report") {
		if r.StringProp("sourceKind") == sourceKind && r.StringProp("sourceId") == sourceID && !r.BoolProp("read") {
			props["updatedCount"] = r.IntProp("updatedCount") + 1
			return st.Patch(ctx, r.Ref(), props)
		}
	}
	props["updatedCount"] = 1
	return st.Create(ctx, "summary_report", "", props)
}

func wireSummaryRelations(ctx context.Context, st *store.Store, reportRef domain.Ref, sd scopeData, promptID string) {
	_, _ = st.Relate(ctx, reportRef, "summarizes", sd.targetRef, nil)
	if sd.taskID != "" && sd.targetRef.Kind != "task" {
		_, _ = st.Relate(ctx, reportRef, "about", domain.Ref{Kind: "task", ID: sd.taskID}, nil)
	}
	if sd.laneID != "" && sd.targetRef.Kind != "lane" {
		_, _ = st.Relate(ctx, reportRef, "about", domain.Ref{Kind: "lane", ID: sd.laneID}, nil)
	}
	if sd.projectID != "" && sd.targetRef.Kind != "project" {
		_, _ = st.Relate(ctx, reportRef, "in_project", domain.Ref{Kind: "project", ID: sd.projectID}, nil)
	}
	if promptID != "" {
		_, _ = st.Relate(ctx, reportRef, "uses_prompt", domain.Ref{Kind: "prompt", ID: promptID}, nil)
	}
	for _, tid := range sd.heuristic.TurnIDs {
		_, _ = st.Relate(ctx, reportRef, "includes_turn", domain.Ref{Kind: "turn", ID: tid}, nil)
	}
	for _, svc := range sd.runningSvcs {
		_, _ = st.Relate(ctx, reportRef, "tracks_service", svc.Ref(), nil)
	}
}

// Summarize executes multi-level summarization (turn/pane/task/project) with lifecycle tracking
// (queued -> running -> done | failed), saved prompt resolution, headless CLI agent invocation,
// MCP or JSON write modes, and graceful heuristic fallback on failure.
func Summarize(ctx context.Context, st *store.Store, req SummaryRequest) (SummaryRunResult, error) {
	if st == nil || strings.TrimSpace(req.TargetID) == "" {
		return SummaryRunResult{Skipped: true}, nil
	}
	scope := domain.NormalizeSummaryScope(req.Scope)
	if scope == "" {
		return SummaryRunResult{}, fmt.Errorf("invalid summary scope %q", req.Scope)
	}
	targetID := strings.TrimSpace(req.TargetID)
	if IsSummaryIgnored(ctx, st, scope, targetID) {
		return SummaryRunResult{Skipped: true}, nil
	}

	cfg := LoadSummaryConfig(ctx, st)
	if m := domain.NormalizeSummaryMode(req.Mode); m != "" {
		cfg.Mode = m
	}
	if cfg.Mode == domain.SummaryModeOff {
		return SummaryRunResult{Skipped: true, Mode: cfg.Mode}, nil
	}
	cfg.Harness = cmp.Or(strings.TrimSpace(req.Harness), cfg.Harness)
	cfg.Model = cmp.Or(strings.TrimSpace(req.Model), cfg.Model)
	if wm := strings.TrimSpace(req.WriteMode); wm != "" {
		cfg.WriteMode = domain.NormalizeSummaryWriteMode(wm)
	}
	if req.Timeout > 0 {
		cfg.Timeout = req.Timeout
	}

	sd, err := collectSummaryScope(ctx, st, scope, targetID, req.TailLines)
	if err != nil {
		return SummaryRunResult{}, err
	}
	if req.SkipIfEmpty && sd.empty {
		return SummaryRunResult{Skipped: true, Mode: cfg.Mode}, nil
	}

	savedPrompt := resolveSummaryPrompt(ctx, st, scope, sd.targetRef, sd.projectID, req.PromptID)
	if strings.TrimSpace(req.Model) == "" && savedPrompt.Model != "" {
		cfg.Model = savedPrompt.Model
	}
	if strings.TrimSpace(req.Harness) == "" && savedPrompt.Harness != "" {
		cfg.Harness = savedPrompt.Harness
	}

	saved, err := upsertUnreadSummaryReport(ctx, st, scope, targetID, domain.BuildSummaryQueuedProps(domain.SummaryRunPropsInput{
		Scope: scope, TargetID: targetID, TargetRef: sd.targetRef.String(),
		PaneID: sd.paneID, TaskID: sd.taskID, LaneID: sd.laneID, ProjectID: sd.projectID,
		Mode: cfg.Mode, Harness: cfg.Harness, Model: cfg.Model,
		WriteMode: cfg.WriteMode, PromptID: savedPrompt.ID, Heuristic: sd.heuristic,
	}))
	if err != nil {
		return SummaryRunResult{}, err
	}
	wireSummaryRelations(ctx, st, saved.Ref(), sd, savedPrompt.ID)

	start := time.Now()
	saved, _ = st.Patch(ctx, saved.Ref(), map[string]any{
		"status": domain.SummaryStatusRunning, "startedAt": start.UTC().Format(time.RFC3339),
	})

	heuristicOut := func() domain.AgentSummaryOutput {
		sumText := sd.heuristic.Outline
		if scope == domain.SummaryScopeTurn && strings.TrimSpace(sd.turnSum) != "" {
			sumText = sd.turnSum
		}
		return domain.AgentSummaryOutput{
			Title: sd.heuristic.Title, Headline: sd.heuristic.Title, Summary: sumText,
			Outline: sd.heuristic.Outline, Body: sd.heuristic.Body, Status: "done",
		}
	}

	var finalOut domain.AgentSummaryOutput
	finalStatus, finalErr := domain.SummaryStatusDone, ""
	usedFallback, mcpPreserved := false, false
	resolvedHarness, resolvedModel := cfg.Harness, cfg.Model
	existingTags := collectExistingTagNames(ctx, st)

	if cfg.Mode == domain.SummaryModeHeuristic {
		resolvedHarness, finalOut = "", heuristicOut()
	} else {
		prompt := domain.BuildSummaryPrompt(domain.SummaryPromptInput{
			Scope: scope, TargetRef: sd.targetRef, TargetTitle: sd.targetTitle,
			WriteMode: cfg.WriteMode, ReportID: saved.ID,
			CustomTemplate: savedPrompt.Template, ContextBlock: sd.contextText,
			ExistingTags: existingTags,
		})
		binary := ""
		if hRec, herr := st.Get(ctx, domain.Ref{Kind: "harness", ID: cfg.Harness}); herr == nil {
			binary = hRec.StringProp("binary")
		}
		resp, runErr := resolveSummaryAgentRunner(req.Runner)(ctx, AgentSummaryRequest{
			Scope: scope, TargetRef: sd.targetRef, ReportID: saved.ID,
			Harness: cfg.Harness, Binary: binary, Model: cfg.Model,
			WriteMode: cfg.WriteMode, Prompt: prompt, Cwd: sd.cwd, Timeout: cfg.Timeout,
		})
		resolvedHarness, resolvedModel = cmp.Or(resp.Harness, resolvedHarness), cmp.Or(resp.Model, resolvedModel)
		switch {
		case runErr != nil:
			finalStatus, finalErr, usedFallback, finalOut = domain.SummaryStatusFailed, runErr.Error(), true, heuristicOut()
		case cfg.WriteMode == domain.SummaryWriteMCP:
			if fresh, ferr := st.Get(ctx, saved.Ref()); ferr == nil {
				if mcpOut, ok := domain.AgentOutputFromRecord(fresh, sd.heuristic.Title); ok {
					mcpPreserved, finalOut = true, mcpOut
				}
			}
			if !mcpPreserved {
				if parsed, perr := domain.ParseAgentSummaryJSON(resp.Stdout); perr == nil {
					finalOut = parsed
				} else {
					finalOut = heuristicOut()
				}
			}
		default:
			if parsed, parseErr := domain.ParseAgentSummaryJSON(resp.Stdout); parseErr != nil {
				finalStatus, finalErr, usedFallback, finalOut = domain.SummaryStatusFailed, fmt.Sprintf("parse agent summary JSON: %v", parseErr), true, heuristicOut()
			} else {
				finalOut = parsed
			}
		}
	}

	durationMs := time.Since(start).Milliseconds()
	saved, err = st.Patch(ctx, saved.Ref(), domain.BuildSummaryFinalPatch(domain.SummaryRunPropsInput{
		TargetRef: sd.targetRef.String(), Mode: cfg.Mode, Harness: resolvedHarness, Model: resolvedModel,
		WriteMode: cfg.WriteMode, PromptID: savedPrompt.ID, Status: finalStatus, Error: finalErr,
		CompletedAt: time.Now().UTC().Format(time.RFC3339), DurationMs: durationMs,
		Fallback: usedFallback, PreserveContent: mcpPreserved, Heuristic: sd.heuristic, Final: finalOut,
	}))
	if err != nil {
		return SummaryRunResult{}, err
	}

	if scope == domain.SummaryScopeTurn {
		turnSum := sd.turnSum
		if cfg.Mode != domain.SummaryModeHeuristic && !usedFallback {
			turnSum = cmp.Or(domain.FormatAgentTurnSummary(finalOut), sd.turnSum)
		}
		if strings.TrimSpace(turnSum) != "" {
			if cfg.WriteMode != domain.SummaryWriteMCP {
				_, _ = st.SetProperty(ctx, sd.targetRef, "summary", turnSum)
			} else if freshTurn, terr := st.Get(ctx, sd.targetRef); terr != nil || strings.TrimSpace(freshTurn.StringProp("summary")) == "" {
				_, _ = st.SetProperty(ctx, sd.targetRef, "summary", turnSum)
			}
		}
	} else if scope == domain.SummaryScopeLane {
		if freshLane, lerr := st.Get(ctx, sd.targetRef); lerr == nil && strings.TrimSpace(freshLane.StringProp("summary")) == "" {
			if laneSum := cmp.Or(domain.FormatAgentTurnSummary(finalOut), sd.heuristic.Outline); laneSum != "" {
				_, _ = st.SetProperty(ctx, sd.targetRef, "summary", laneSum)
			}
		}
	}

	if cfg.AutoTag {
		candTags := finalOut.Tags
		if len(domain.FilterSemanticTags(candTags)) == 0 {
			tagTitle := cmp.Or(finalOut.Headline, finalOut.Title, sd.targetTitle)
			tagText := strings.Join([]string{finalOut.Summary, strings.Join(finalOut.Bullets, " "), sd.contextText}, "\n")
			candTags = domain.InferHeuristicTags(tagTitle, tagText, existingTags)
		}
		if applied := applySummaryAutoTags(ctx, st, saved.Ref(), sd, candTags); len(applied) > 0 {
			finalOut.Tags = applied
			if freshRep, ferr := st.Get(ctx, saved.Ref()); ferr == nil {
				saved = freshRep
			}
		}
	}

	return SummaryRunResult{
		Report: saved, Output: finalOut, Status: finalStatus, Mode: cfg.Mode,
		Harness: resolvedHarness, Model: resolvedModel, WriteMode: cfg.WriteMode,
		PromptID: savedPrompt.ID, DurationMs: durationMs, Fallback: usedFallback, Error: finalErr,
	}, nil
}

// SummarizeTurn summarizes a single turn using the configured summary.mode (agent or heuristic).
func SummarizeTurn(ctx context.Context, st *store.Store, turnID string, tailLines []string) (SummaryRunResult, error) {
	return Summarize(ctx, st, SummaryRequest{Scope: domain.SummaryScopeTurn, TargetID: turnID, TailLines: tailLines})
}

// UpsertPaneSummaryReport enforces the single-unread-report-per-pane invariant.
func UpsertPaneSummaryReport(ctx context.Context, st *store.Store, paneID string) (domain.Record, bool, error) {
	return upsertPaneSummary(ctx, st, paneID, "")
}

// UpsertPaneSummaryReportHeuristic refreshes a pane's unread summary report deterministically
// without spawning an extra headless agent process (used after an auto-summarized turn).
func UpsertPaneSummaryReportHeuristic(ctx context.Context, st *store.Store, paneID string) (domain.Record, bool, error) {
	return upsertPaneSummary(ctx, st, paneID, domain.SummaryModeHeuristic)
}

func upsertPaneSummary(ctx context.Context, st *store.Store, paneID, mode string) (domain.Record, bool, error) {
	res, err := Summarize(ctx, st, SummaryRequest{Scope: domain.SummaryScopePane, TargetID: paneID, Mode: mode, SkipIfEmpty: true})
	if err != nil || res.Skipped || res.Report.ID == "" {
		return domain.Record{}, false, err
	}
	return res.Report, true, nil
}

// UpsertRecordSummaryReport creates or updates-in-place an unread summary_report for a PR, question, etc.
func UpsertRecordSummaryReport(ctx context.Context, st *store.Store, rec domain.Record) (domain.Record, bool, error) {
	if st == nil || rec.ID == "" || rec.Kind == "" || IsSummaryIgnored(ctx, st, rec.Kind, rec.ID) {
		return domain.Record{}, false, nil
	}
	taskID, taskTitle := rec.StringProp("taskId"), ""
	if taskID != "" {
		if tk, err := st.Get(ctx, domain.Ref{Kind: "task", ID: taskID}); err == nil {
			taskTitle = tk.Title()
		}
	}
	projID, projTitle := projectForRefs(ctx, st, rec.Ref(), domain.Ref{Kind: "task", ID: taskID})
	out := domain.BuildRecordSummaryReport(rec, projTitle, taskTitle)
	saved, err := upsertUnreadSummaryReport(ctx, st, rec.Kind, rec.ID, map[string]any{
		"title": out.Title, "scope": rec.Kind, "targetKind": rec.Kind, "targetId": rec.ID,
		"targetRef": rec.Ref().String(), "sourceKind": rec.Kind, "sourceId": rec.ID,
		"paneId": rec.StringProp("paneId"), "taskId": taskID, "projectId": projID,
		"status": domain.SummaryStatusDone, "read": false, "outline": out.Outline, "body": out.Body, "links": out.Links,
	})
	if err != nil {
		return domain.Record{}, false, err
	}
	_, _ = st.Relate(ctx, saved.Ref(), "summarizes", rec.Ref(), nil)
	if taskID != "" {
		_, _ = st.Relate(ctx, saved.Ref(), "about", domain.Ref{Kind: "task", ID: taskID}, nil)
	}
	if projID != "" {
		_, _ = st.Relate(ctx, saved.Ref(), "in_project", domain.Ref{Kind: "project", ID: projID}, nil)
	}
	return saved, true, nil
}

// MarkSummaryRead marks a summary_report read (or unread), freezing it and marking included turns read.
func MarkSummaryRead(ctx context.Context, st *store.Store, reportID string, read bool) (domain.Record, int, error) {
	ref := domain.Ref{Kind: "summary_report", ID: reportID}
	rec, err := st.Get(ctx, ref)
	if err != nil {
		return domain.Record{}, 0, err
	}
	readAt := ""
	if read {
		readAt = time.Now().UTC().Format(time.RFC3339)
	}
	updated, err := st.Patch(ctx, ref, map[string]any{"read": read, "readAt": readAt})
	if err != nil {
		return domain.Record{}, 0, err
	}
	turnsMarked := 0
	if read {
		turnIDs := domain.RecordStringSlice(rec.Props["turnIds"])
		seen := make(map[string]bool, len(turnIDs))
		for _, tid := range turnIDs {
			seen[tid] = true
			if _, perr := st.SetProperty(ctx, domain.Ref{Kind: "turn", ID: tid}, "unread", false); perr == nil {
				turnsMarked++
			}
		}
		if pid := rec.StringProp("paneId"); pid != "" && rec.StringProp("sourceKind") == "pane" {
			turns, _ := st.List(ctx, domain.Query{Kind: "turn", Filters: map[string]string{"paneId": pid}})
			for _, t := range turns {
				if !seen[t.ID] && t.BoolProp("unread") && !t.CreatedAt.After(updated.UpdatedAt.Add(time.Second)) {
					if _, perr := st.SetProperty(ctx, t.Ref(), "unread", false); perr == nil {
						turnsMarked++
					}
				}
			}
		}
	}
	return updated, turnsMarked, nil
}

// RunTodaySweep sweeps unswept turns created or updated today once each, refreshes unread pane
// summaries, and updates Today task progress and step-by-step checklists.
func RunTodaySweep(ctx context.Context, st *store.Store, now time.Time) (map[string]any, error) {
	if st == nil {
		return nil, errors.New("store is required")
	}
	today := now.Local().Format("2006-01-02")
	dayStart := time.Date(now.Local().Year(), now.Local().Month(), now.Local().Day(), 0, 0, 0, 0, now.Local().Location())
	allTurns := listKind(ctx, st, "turn")
	panesTouched := map[string]bool{}
	sweptTurns, skippedAlreadySwept := 0, 0

	for _, tr := range allTurns {
		if tr.StringProp("source") == "today-sweep" || tr.HasTag("today-sweep") || (tr.CreatedAt.Before(dayStart) && tr.UpdatedAt.Before(dayStart)) {
			continue
		}
		if tr.StringProp("sweptDate") == today {
			skippedAlreadySwept++
			continue
		}
		status := strings.ToLower(strings.TrimSpace(tr.StringProp("status")))
		patch := map[string]any{}
		if strings.TrimSpace(tr.StringProp("summary")) == "" {
			if sum := domain.BuildTurnSummary(tr, nil); sum != "" {
				patch["summary"] = sum
			}
		}
		if status == "done" || status == "answered" || status == "failed" || status == "idle" {
			patch["sweptDate"] = today
		}
		if len(patch) > 0 {
			_, _ = st.Patch(ctx, tr.Ref(), patch)
		}
		if pid := tr.StringProp("paneId"); pid != "" {
			panesTouched[pid] = true
		}
		sweptTurns++
	}

	reportsUpdated := 0
	for pid := range panesTouched {
		if _, ok, _ := UpsertPaneSummaryReport(ctx, st, pid); ok {
			reportsUpdated++
		}
	}

	allTasks, allPanes := listKind(ctx, st, "task"), listKind(ctx, st, "pane")
	allQuestions, allServices := append(listKind(ctx, st, "question"), listKind(ctx, st, "decision")...), listKind(ctx, st, "service")
	todayTasksUpdated := 0
	for _, tk := range allTasks {
		// Only the tasks marked themselves: a subtask on Today through a parent gets no checklist.
		if tk.StringProp("todayDate") != today {
			continue
		}
		in := domain.AssembleTaskSummaryInput(tk, "", allTasks, allPanes, allTurns, allQuestions, nil, nil, allServices)
		prog := domain.BuildTodayTaskProgress(tk, in.Panes, in.Turns, in.Questions, in.RunningServices)
		docID := "doc-today-" + tk.ID
		if docRec, derr := st.Upsert(ctx, "document", docID, map[string]any{
			"title": "Today Checklist · " + tk.Title(), "format": "md", "status": prog.Health,
			"taskId": tk.ID, "body": prog.ChecklistMarkdown, "summary": prog.StatusLine,
		}); derr == nil {
			_, _ = st.Relate(ctx, tk.Ref(), "has_checklist", docRec.Ref(), nil)
		}
		_, _ = st.Patch(ctx, tk.Ref(), map[string]any{
			"todayHealth": prog.Health, "todayProgress": prog.StatusLine,
			"todayBlockedOn": prog.BlockedOn, "todayUserActions": prog.UserActions,
			"todayAgentActions": prog.AgentActions, "todayChecklistDocId": docID,
			"todayCheckedAt": now.UTC().Format(time.RFC3339),
		})
		todayTasksUpdated++
	}

	return map[string]any{
		"date": today, "sweptTurns": sweptTurns, "skippedAlreadySwept": skippedAlreadySwept,
		"reportsUpdated": reportsUpdated, "todayTasksUpdated": todayTasksUpdated,
	}, nil
}

func (d *Dispatcher) dispatchSummaryAndServiceAction(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	switch actionID {
	case "service.create":
		title, url, port, pid := strArg(args, "title"), strArg(args, "url"), intArg(args, "port"), intArg(args, "pid")
		if title == "" {
			if port > 0 {
				title = fmt.Sprintf("Service :%d", port)
			} else {
				title = cmp.Or(url, "Local Service")
			}
		}
		paneID, taskID, projID := strArg(args, "paneId"), strArg(args, "taskId"), strArg(args, "projectId")
		rec, err := d.store.Create(ctx, "service", strArg(args, "id"), map[string]any{
			"title": title, "url": url, "port": port, "pid": pid, "command": strArg(args, "command"),
			"status": cmp.Or(strArg(args, "status"), "running"), "paneId": paneID, "taskId": taskID, "projectId": projID,
		})
		if err != nil {
			return Result{}, err
		}
		if paneID != "" {
			_, _ = d.store.Relate(ctx, domain.Ref{Kind: "pane", ID: paneID}, "runs_service", rec.Ref(), nil)
			_, _, _ = UpsertPaneSummaryReport(ctx, d.store, paneID)
		}
		if taskID != "" {
			_, _ = d.store.Relate(ctx, domain.Ref{Kind: "task", ID: taskID}, "has_artifact", rec.Ref(), nil)
		}
		d.applyInheritedProjects(ctx, rec, parseStringListArg(projID), domain.Ref{Kind: "task", ID: taskID}, domain.Ref{Kind: "pane", ID: paneID})
		if fresh, ferr := d.store.Get(ctx, rec.Ref()); ferr == nil {
			rec = fresh
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Registered service %s (%s)", rec.Title(), cmp.Or(url, "running")), Data: rec}, nil

	case "service.list":
		rows, err := d.store.List(ctx, domain.Query{Kind: "service"})
		if err != nil {
			return Result{}, err
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%d service(s)", len(rows)), Data: rows}, nil

	case "service.stop":
		id := strArg(args, "id")
		if id == "" {
			return Result{}, errors.New("id is required")
		}
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "service", ID: id})
		if err != nil {
			return Result{}, err
		}
		if pid := rec.IntProp("pid"); pid > 1 {
			_ = syscall.Kill(pid, syscall.SIGTERM)
		}
		updated, err := d.store.SetProperty(ctx, rec.Ref(), "status", "stopped")
		if err != nil {
			return Result{}, err
		}
		if paneID := rec.StringProp("paneId"); paneID != "" {
			_, _, _ = UpsertPaneSummaryReport(ctx, d.store, paneID)
		}
		return Result{ActionID: actionID, Message: "Stopped service " + updated.Title(), Data: updated}, nil

	case "service.ask_stop":
		id := strArg(args, "id")
		if id == "" {
			return Result{}, errors.New("id is required")
		}
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "service", ID: id})
		if err != nil {
			return Result{}, err
		}
		paneID := rec.StringProp("paneId")
		if paneID == "" {
			return Result{}, fmt.Errorf("service %s has no owning pane", rec.Title())
		}
		prompt := fmt.Sprintf("Please stop the running service %s (%s) and confirm once it has stopped.", rec.Title(), cmp.Or(rec.StringProp("url"), rec.StringProp("command")))
		if d.mux != nil {
			sending, err := d.SendToPane(ctx, PaneText{PaneID: paneID, Text: prompt})
			if err != nil {
				return Result{}, fmt.Errorf("send stop request to %s: %w", d.paneName(ctx, paneID), err)
			}
			if !sending.Sent {
				return sending.result(actionID), nil
			}
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Asked pane %s to stop %s", paneID, rec.Title()), Data: rec}, nil

	case "service.open":
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "service", ID: strArg(args, "id")})
		if err != nil {
			return Result{}, err
		}
		url := strings.TrimSpace(rec.StringProp("url"))
		if url == "" {
			return Result{}, fmt.Errorf("service %s has no URL", rec.Title())
		}
		openExternalAsync(url)
		return Result{ActionID: actionID, Message: "Opened " + url, Data: rec}, nil

	case "summary.refresh":
		scope, targetID := domain.NormalizeSummaryScope(strArg(args, "scope")), cmp.Or(strArg(args, "targetId"), strArg(args, "id"))
		if scope == "" {
			switch {
			case strArg(args, "turnId") != "":
				scope, targetID = domain.SummaryScopeTurn, strArg(args, "turnId")
			case strArg(args, "taskId") != "":
				scope, targetID = domain.SummaryScopeTask, strArg(args, "taskId")
			case strArg(args, "laneId") != "":
				scope, targetID = domain.SummaryScopeLane, strArg(args, "laneId")
			case strArg(args, "projectId") != "":
				scope, targetID = domain.SummaryScopeProject, strArg(args, "projectId")
			case strArg(args, "paneId") != "":
				scope, targetID = domain.SummaryScopePane, strArg(args, "paneId")
			}
		} else if targetID == "" {
			targetID = cmp.Or(strArg(args, "paneId"), strArg(args, "turnId"), strArg(args, "taskId"), strArg(args, "laneId"), strArg(args, "projectId"))
		}
		if scope != "" && targetID != "" {
			res, err := Summarize(ctx, d.store, SummaryRequest{
				Scope: scope, TargetID: targetID, Mode: strArg(args, "mode"),
				Harness: strArg(args, "harness"), Model: strArg(args, "model"),
				WriteMode: strArg(args, "writeMode"), PromptID: strArg(args, "promptId"),
				SkipIfEmpty: scope == domain.SummaryScopePane && strArg(args, "scope") == "",
			})
			if err != nil {
				return Result{}, err
			}
			if res.Skipped {
				return Result{ActionID: actionID, Message: fmt.Sprintf("No unread summary updates for %s %s", scope, targetID)}, nil
			}
			return Result{ActionID: actionID, Message: "Updated summary report " + res.Report.Title(), Data: res.Report}, nil
		}
		count := 0
		for _, p := range listKind(ctx, d.store, "pane") {
			if _, ok, _ := UpsertPaneSummaryReport(ctx, d.store, p.ID); ok {
				count++
			}
		}
		for _, pr := range listKind(ctx, d.store, "pr") {
			if pr.StringProp("status") == "open" {
				if _, ok, _ := UpsertRecordSummaryReport(ctx, d.store, pr); ok {
					count++
				}
			}
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("Refreshed %d summary report(s)", count)}, nil

	case "summary.mark_read", "summary.toggle_read":
		id := strArg(args, "id")
		if id == "" {
			return Result{}, errors.New("id is required")
		}
		rec, err := d.store.Get(ctx, domain.Ref{Kind: "summary_report", ID: id})
		if err != nil {
			return Result{}, err
		}
		targetRead := actionID != "summary.toggle_read" || !rec.BoolProp("read")
		updated, turnsMarked, err := MarkSummaryRead(ctx, d.store, id, targetRead)
		if err != nil {
			return Result{}, err
		}
		if targetRead {
			return Result{ActionID: actionID, Message: fmt.Sprintf("Marked read: %s (%d turn(s) marked read)", updated.Title(), turnsMarked), Data: updated}, nil
		}
		return Result{ActionID: actionID, Message: "Marked unread: " + updated.Title(), Data: updated}, nil

	case "summary.dont_care", "summary.care":
		addIgnore := actionID == "summary.dont_care"
		scope, sourceKind, sourceID := strings.ToLower(strings.TrimSpace(strArg(args, "scope"))), strings.ToLower(strings.TrimSpace(strArg(args, "sourceKind"))), strings.TrimSpace(strArg(args, "sourceId"))
		if id := strArg(args, "id"); id != "" && sourceKind == "" {
			if rec, err := d.store.Get(ctx, domain.Ref{Kind: "summary_report", ID: id}); err == nil {
				sourceKind, sourceID = rec.StringProp("sourceKind"), rec.StringProp("sourceId")
			}
		}
		if sourceKind == "" {
			return Result{}, errors.New("sourceKind or id is required")
		}
		settingID, val := "summary.ignored_types", sourceKind
		if scope == "source" && sourceID != "" {
			settingID, val = "summary.ignored_sources", sourceKind+":"+sourceID
		}
		list, err := updateSettingCSV(ctx, d.store, settingID, val, addIgnore)
		if err != nil {
			return Result{}, err
		}
		verb := "Ignored (don't care)"
		if !addIgnore {
			verb = "Re-enabled"
		}
		return Result{ActionID: actionID, Message: fmt.Sprintf("%s %s in summaries", verb, val), Data: list}, nil

	case "today.sweep":
		res, err := RunTodaySweep(ctx, d.store, time.Now())
		if err != nil {
			return Result{}, err
		}
		return Result{
			ActionID: actionID,
			Message: fmt.Sprintf("Today sweep: %d turn(s) swept, %d skipped, %d report(s), %d Today task(s) updated",
				res["sweptTurns"], res["skippedAlreadySwept"], res["reportsUpdated"], res["todayTasksUpdated"]),
			Data: res,
		}, nil
	}
	return Result{}, fmt.Errorf("unknown summary/service action %q", actionID)
}
