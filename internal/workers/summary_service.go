package workers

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
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/turns"
	"ofam.dev/mabuchii/internal/turntext"
	"ofam.dev/mabuchii/internal/workers/panesum"
)

const defaultSummaryTimeout = 45 * time.Second

// SummaryConfig captures runtime summarization settings read from store settings.
type SummaryConfig struct {
	Mode, Harness, Model, WriteMode       string
	Timeout                               time.Duration
	AutoTag, AutoSummarize, QuestionFirst bool
}

// AgentSummaryRequest describes one headless summarization CLI invocation.
type AgentSummaryRequest struct {
	Scope, ReportID, Harness, Binary, Model, WriteMode, Prompt, Cwd string
	TargetRef                                                       domain.Ref
	Timeout                                                         time.Duration
	System, answerArgs, modelArgs                                   string
}

// AgentSummaryResponse captures raw output from a headless summarization CLI invocation.
type AgentSummaryResponse struct {
	Stdout, Stderr, Harness, Model string
	ExitCode                       int
	Duration                       time.Duration
	OnPlan                         bool
}

// AgentRunner invokes a headless AI CLI (or deterministic test double) to produce a summary.
type AgentRunner func(ctx context.Context, req AgentSummaryRequest) (AgentSummaryResponse, error)

// SummaryRequest configures a multi-level summarization run across turn, pane, task, lane, or project scope.
type SummaryRequest struct {
	Scope, TargetID, Mode, Harness, Model, WriteMode, PromptID string
	Timeout                                                    time.Duration
	SkipIfEmpty                                                bool
	Runner                                                     AgentRunner
}

// SummaryRunResult reports the outcome and persisted summary_report record for one run.
type SummaryRunResult struct {
	Report                                                   domain.Record
	Output                                                   domain.AgentSummaryOutput
	Status, Mode, Harness, Model, WriteMode, Error, PromptID string
	DurationMs                                               int64
	Fallback, Skipped                                        bool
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

// ListKind returns all records of kind from st, ignoring errors.
func ListKind(ctx context.Context, st *store.Store, kind string) []domain.Record {
	rows, _ := st.List(ctx, domain.Query{Kind: kind})
	return rows
}

// ListByPane returns all records of kind filtered by paneId from st.
func ListByPane(ctx context.Context, st *store.Store, kind, paneID string) []domain.Record {
	rows, _ := st.List(ctx, domain.Query{Kind: kind, Filters: map[string]string{"paneId": paneID}})
	return rows
}

// SettingString returns the trimmed string value of setting id from st.
func SettingString(ctx context.Context, st *store.Store, id string) (string, bool) {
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
		AutoTag: true, AutoSummarize: true, QuestionFirst: true,
	}
	if st == nil {
		return cfg
	}
	if v, ok := SettingString(ctx, st, "summary.mode"); ok {
		cfg.Mode = cmp.Or(domain.NormalizeSummaryMode(v), cfg.Mode)
	}
	if v, ok := SettingString(ctx, st, "summary.harness"); ok && v != "" {
		cfg.Harness = v
	} else if defH, ok := SettingString(ctx, st, "agent.default_harness"); ok && defH != "" {
		cfg.Harness = defH
	}
	if v, ok := SettingString(ctx, st, "summary.model"); ok {
		cfg.Model = v
	}
	if v, ok := SettingString(ctx, st, "summary.write_mode"); ok {
		cfg.WriteMode = domain.NormalizeSummaryWriteMode(v)
	}
	if rec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: "summary.timeout_sec"}); err == nil {
		if sec := rec.IntProp("value"); sec > 0 {
			cfg.Timeout = time.Duration(sec) * time.Second
		} else if parsed, perr := strconv.Atoi(strings.TrimSpace(rec.StringProp("value"))); perr == nil && parsed > 0 {
			cfg.Timeout = time.Duration(parsed) * time.Second
		}
	}
	cfg.AutoTag = SettingBool(ctx, st, "summary.auto_tag", true)
	cfg.AutoSummarize = SettingBool(ctx, st, "summary.auto_summarize", true)
	cfg.QuestionFirst = questionFirst(ctx, st)
	return cfg
}

// ExecSummaryAgent is the default production AgentRunner that runs the configured headless CLI
// under a strict context timeout and captures structured stdout/stderr.
func ExecSummaryAgent(ctx context.Context, req AgentSummaryRequest) (AgentSummaryResponse, error) {
	if os.Getenv("BRIGHT_NO_EXEC") == "1" {
		return AgentSummaryResponse{Harness: req.Harness, Model: req.Model}, errors.New("headless summary agent disabled (BRIGHT_NO_EXEC=1)")
	}
	if os.Getenv("BRIGHT_TEST_EXEC_SUMMARY") != "1" && NoExec() {
		return AgentSummaryResponse{Harness: req.Harness, Model: req.Model}, errors.New("headless summary agent disabled during go test (set BRIGHT_TEST_EXEC_SUMMARY=1 to enable)")
	}
	req.Harness = strings.ToLower(strings.TrimSpace(req.Harness))
	harness := req.Harness
	if AnyProgram(harness) {
		return AgentSummaryResponse{Harness: domain.AnyProgram, Model: req.Model}, errors.New("no program of the setting “Helpers: Order of Programs” can do this")
	}
	bin, args, err := req.command()
	if err != nil {
		return AgentSummaryResponse{Harness: harness, Model: req.Model}, err
	}
	resolvedBin, err := exec.LookPath(bin)
	if err != nil {
		return AgentSummaryResponse{Harness: harness, Model: req.Model}, fmt.Errorf("summary harness binary %q not found: %w", bin, err)
	}
	if err := MayStart(ctx, domain.ProgramStart{Harness: harness, Binary: resolvedBin, Args: args, Model: req.Model}); err != nil {
		return AgentSummaryResponse{Harness: harness, Model: req.Model}, err
	}
	timeout := cmp.Or(max(0, req.Timeout), defaultSummaryTimeout)
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, resolvedBin, args...)
	cmd.Dir = strings.TrimSpace(req.Cwd)
	cmd.Env = append(os.Environ(),
		"BRIGHT_SUMMARY_REPORT_ID="+req.ReportID, "BRIGHT_SUMMARY_SCOPE="+req.Scope,
		"BRIGHT_SUMMARY_TARGET="+req.TargetRef.String(), "BRIGHT_SUMMARY_WRITE_MODE="+req.WriteMode,
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr, cmd.WaitDelay = &stdout, &stderr, time.Second

	onPlan := paidByPlan(runCtx, harness, resolvedBin, cmd.Dir, cmd.Env)
	start := time.Now()
	runErr := cmd.Run()
	resp := AgentSummaryResponse{
		Stdout: req.output(stdout.String()), Stderr: stderr.String(),
		Harness: harness, Model: req.Model, Duration: time.Since(start), OnPlan: onPlan(),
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

// ProjectForRefs resolves the primary project ID and title attached to any of the candidate refs.
func ProjectForRefs(ctx context.Context, st *store.Store, refs ...domain.Ref) (string, string) {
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
	if p, ok := domain.SelectSummaryPrompt(scope, projID, ListKind(ctx, st, "prompt")); ok {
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
	asked                                                        *domain.Record
}

func scopeFromSubject(subj domain.SummarySubject, paneID, taskID, laneID, projID, cwd string, svcs []domain.Record, empty bool) scopeData {
	h := subj.Heading()
	return scopeData{
		targetRef: h.Ref, targetTitle: cmp.Or(h.SubjectTitle, h.Ref.ID),
		paneID: paneID, taskID: taskID, laneID: laneID, projectID: projID, cwd: cwd,
		heuristic: subj.Report(), contextText: subj.Context(), runningSvcs: svcs, empty: empty,
	}
}

func summaryOfTurn(sd scopeData, out domain.AgentSummaryOutput) string {
	if sd.asked != nil {
		return cmp.Or(domain.QuestionFirstSummary(*sd.asked, out), sd.turnSum)
	}
	return cmp.Or(domain.FormatAgentTurnSummary(out), sd.turnSum)
}

func collectSummaryScope(ctx context.Context, st *store.Store, scope, targetID string) (scopeData, error) {
	switch scope {
	case domain.SummaryScopeTurn:
		turn, err := st.Get(ctx, domain.Ref{Kind: "turn", ID: targetID})
		if err != nil {
			return scopeData{}, err
		}
		if questionFirst(ctx, st) {
			turn = turntext.Whole(ctx, st, turn)
		} else {
			turn = turntext.Read(ctx, st, turn)
		}
		return turnScope(ctx, st, turn), nil

	case domain.SummaryScopePane:
		paneRec, err := st.Get(ctx, domain.Ref{Kind: "pane", ID: targetID})
		if err != nil {
			paneRec = domain.Record{ID: targetID, Kind: "pane", Props: map[string]any{"title": targetID, "runStatus": "idle"}}
		}
		in, empty := domain.AssemblePaneSummaryInput(paneRec, "", "",
			WholeTurns(ctx, st, ListByPane(ctx, st, "turn", targetID)), ListByPane(ctx, st, "document", targetID),
			ListByPane(ctx, st, "link", targetID), ListByPane(ctx, st, "service", targetID))
		taskID := paneRec.StringProp("taskId")
		if taskID == "" && len(in.Turns) > 0 {
			taskID = in.Turns[0].StringProp("taskId")
		}
		if tk, terr := st.Get(ctx, domain.Ref{Kind: "task", ID: taskID}); taskID != "" && terr == nil {
			in.TaskTitle = tk.Title()
		}
		projID, projTitle := ProjectForRefs(ctx, st, paneRec.Ref(), domain.Ref{Kind: "task", ID: taskID})
		in.ProjectTitle = projTitle
		return scopeFromSubject(domain.SummarySubjectForPane(in), targetID, taskID, paneRec.StringProp("laneId"), projID, paneRec.StringProp("cwd"), in.RunningServices, empty), nil

	case domain.SummaryScopeTask:
		tk, err := st.Get(ctx, domain.Ref{Kind: "task", ID: targetID})
		if err != nil {
			return scopeData{}, err
		}
		projID, projTitle := ProjectForRefs(ctx, st, tk.Ref())
		in := domain.AssembleTaskSummaryInput(tk, projTitle, ListKind(ctx, st, "task"), ListKind(ctx, st, "pane"), ListKind(ctx, st, "turn"),
			append(ListKind(ctx, st, "question"), ListKind(ctx, st, "decision")...), ListKind(ctx, st, "document"), ListKind(ctx, st, "link"), ListKind(ctx, st, "service"))
		in.Turns = WholeTurns(ctx, st, in.Turns)
		return scopeFromSubject(domain.SummarySubjectForTask(in), "", tk.ID, "", projID, tk.StringProp("cwd"), in.RunningServices, false), nil

	case domain.SummaryScopeLane:
		return collectLaneScope(ctx, st, targetID)

	case domain.SummaryScopeProject:
		proj, err := st.Get(ctx, domain.Ref{Kind: "project", ID: targetID})
		if err != nil {
			return scopeData{}, err
		}
		in := domain.AssembleProjectSummaryInput(proj, ListKind(ctx, st, "task"), ListKind(ctx, st, "pane"), ListKind(ctx, st, "turn"),
			ListKind(ctx, st, "document"), ListKind(ctx, st, "link"), ListKind(ctx, st, "service"))
		return scopeFromSubject(domain.SummarySubjectForProject(in), "", "", "", proj.ID, proj.StringProp("cwd"), in.RunningServices, false), nil

	default:
		return scopeData{}, fmt.Errorf("unsupported summary scope %q (expected turn, pane, task, lane, or project)", scope)
	}
}

func upsertUnreadSummaryReport(ctx context.Context, st *store.Store, sourceKind, sourceID string, props map[string]any) (domain.Record, error) {
	for _, r := range ListKind(ctx, st, "summary_report") {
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
	for _, link := range [][3]string{{"about", "task", sd.taskID}, {"about", "lane", sd.laneID}, {"in_project", "project", sd.projectID}, {"uses_prompt", "prompt", promptID}} {
		if link[2] != "" && sd.targetRef.Kind != link[1] {
			_, _ = st.Relate(ctx, reportRef, link[0], domain.Ref{Kind: link[1], ID: link[2]}, nil)
		}
	}
	for _, tid := range sd.heuristic.TurnIDs {
		_, _ = st.Relate(ctx, reportRef, "includes_turn", domain.Ref{Kind: "turn", ID: tid}, nil)
	}
	for _, svc := range sd.runningSvcs {
		_, _ = st.Relate(ctx, reportRef, "tracks_service", svc.Ref(), nil)
	}
}

// Summarize executes multi-level summarization (turn/pane/task/lane/project) with lifecycle tracking,
// saved prompt resolution, headless CLI agent invocation, and graceful heuristic fallback.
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
	cfg := resolveEffectiveSummaryConfig(ctx, st, req)
	if cfg.Mode == domain.SummaryModeOff {
		return SummaryRunResult{Skipped: true, Mode: cfg.Mode}, nil
	}
	sd, err := collectSummaryScope(ctx, st, scope, targetID)
	if err != nil {
		return SummaryRunResult{}, err
	}
	if sd.empty && (req.SkipIfEmpty || scope == domain.SummaryScopeTurn) {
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
		Mode: cfg.Mode, Harness: cfg.Harness, Model: cfg.Model, WriteMode: cfg.WriteMode, PromptID: savedPrompt.ID, Heuristic: sd.heuristic,
	}))
	if err != nil {
		return SummaryRunResult{}, err
	}
	wireSummaryRelations(ctx, st, saved.Ref(), sd, savedPrompt.ID)

	start := time.Now()
	saved, _ = st.Patch(ctx, saved.Ref(), map[string]any{"status": domain.SummaryStatusRunning, "startedAt": start.UTC().Format(time.RFC3339)})
	existingTags := collectExistingTagNames(ctx, st)
	outcome := runSummaryExecution(ctx, st, cfg, scope, sd, saved.Ref(), savedPrompt, req.Runner, existingTags)
	durationMs := time.Since(start).Milliseconds()

	saved, err = st.Patch(ctx, saved.Ref(), domain.BuildSummaryFinalPatch(domain.SummaryRunPropsInput{
		TargetRef: sd.targetRef.String(), Mode: cfg.Mode, Harness: outcome.harness, Model: outcome.model,
		WriteMode: cfg.WriteMode, PromptID: savedPrompt.ID, Status: outcome.status, Error: outcome.errText,
		CompletedAt: time.Now().UTC().Format(time.RFC3339), DurationMs: durationMs,
		Fallback: outcome.fallback, PreserveContent: outcome.mcpPreserved, Heuristic: sd.heuristic, Final: outcome.out,
	}))
	if err != nil {
		return SummaryRunResult{}, err
	}
	persistScopeSummaryText(ctx, st, cfg, scope, targetID, sd, outcome)
	if cfg.AutoTag {
		if applied := applySummaryAutoTags(ctx, st, saved.Ref(), sd, summaryTags(outcome.out, sd, existingTags)); len(applied) > 0 {
			outcome.out.Tags = applied
			if freshRep, ferr := st.Get(ctx, saved.Ref()); ferr == nil {
				saved = freshRep
			}
		}
	}
	return SummaryRunResult{
		Report: saved, Output: outcome.out, Status: outcome.status, Mode: cfg.Mode,
		Harness: outcome.harness, Model: outcome.model, WriteMode: cfg.WriteMode,
		PromptID: savedPrompt.ID, DurationMs: durationMs, Fallback: outcome.fallback, Error: outcome.errText,
	}, nil
}

func resolveEffectiveSummaryConfig(ctx context.Context, st *store.Store, req SummaryRequest) SummaryConfig {
	cfg := LoadSummaryConfig(ctx, st)
	cfg.Mode = cmp.Or(domain.NormalizeSummaryMode(req.Mode), cfg.Mode)
	cfg.Harness = cmp.Or(strings.TrimSpace(req.Harness), cfg.Harness)
	cfg.Model = cmp.Or(strings.TrimSpace(req.Model), cfg.Model)
	if wm := strings.TrimSpace(req.WriteMode); wm != "" {
		cfg.WriteMode = domain.NormalizeSummaryWriteMode(wm)
	}
	if req.Timeout > 0 {
		cfg.Timeout = req.Timeout
	}
	return cfg
}

type summaryOutcome struct {
	out                             domain.AgentSummaryOutput
	status, errText, harness, model string
	fallback, mcpPreserved          bool
}

func runSummaryExecution(
	ctx context.Context, st *store.Store, cfg SummaryConfig, scope string, sd scopeData,
	reportRef domain.Ref, savedPrompt domain.SavedSummaryPrompt, runner AgentRunner, existingTags []string,
) summaryOutcome {
	heuristicOut := func() domain.AgentSummaryOutput {
		sumText := sd.heuristic.Outline
		if scope == domain.SummaryScopeTurn && strings.TrimSpace(sd.turnSum) != "" {
			sumText = sd.turnSum
		}
		return domain.AgentSummaryOutput{Title: sd.heuristic.Title, Headline: sd.heuristic.Title, Summary: sumText, Outline: sd.heuristic.Outline, Body: sd.heuristic.Body, Status: "done"}
	}
	if cfg.Mode == domain.SummaryModeHeuristic {
		return summaryOutcome{out: heuristicOut(), status: domain.SummaryStatusDone, model: cfg.Model}
	}
	binary := ""
	if hRec, herr := st.Get(ctx, domain.Ref{Kind: "harness", ID: cfg.Harness}); herr == nil {
		binary = hRec.StringProp("binary")
	}
	ask := AgentSummaryRequest{
		Scope: scope, TargetRef: sd.targetRef, ReportID: reportRef.ID, Harness: cfg.Harness, Binary: binary,
		Model: cfg.Model, WriteMode: cfg.WriteMode, Cwd: sd.cwd, Timeout: cfg.Timeout,
		Prompt: domain.BuildSummaryPrompt(domain.SummaryPromptInput{
			Scope: scope, TargetRef: sd.targetRef, TargetTitle: sd.targetTitle, WriteMode: cfg.WriteMode, ReportID: reportRef.ID,
			CustomTemplate: savedPrompt.Template, ContextBlock: sd.contextText, ExistingTags: existingTags, AnswerOnly: cfg.QuestionFirst,
		}),
	}
	resp, runErr := AskAI(ctx, st, runner, ask, AICall{
		Kind: domain.AISummary, About: summaryAbout(ctx, st, scope, sd), Refs: []domain.Ref{sd.targetRef, reportRef},
		Read: func(resp AgentSummaryResponse) (string, error) {
			if _, err := domain.ParseAgentSummaryJSON(resp.Stdout); err != nil && cfg.WriteMode != domain.SummaryWriteMCP {
				return "", err
			}
			return "one report", nil
		},
	})
	res := summaryOutcome{status: domain.SummaryStatusDone, harness: cmp.Or(resp.Harness, cfg.Harness), model: cmp.Or(resp.Model, cfg.Model)}
	switch {
	case runErr != nil:
		res.status, res.errText, res.fallback, res.out = domain.SummaryStatusFailed, runErr.Error(), true, heuristicOut()
	case cfg.WriteMode == domain.SummaryWriteMCP:
		if fresh, ferr := st.Get(ctx, reportRef); ferr == nil {
			if mcpOut, ok := domain.AgentOutputFromRecord(fresh, sd.heuristic.Title); ok {
				res.mcpPreserved, res.out = true, mcpOut
				return res
			}
		}
		if parsed, perr := domain.ParseAgentSummaryJSON(resp.Stdout); perr == nil {
			res.out = parsed
		} else {
			res.out = heuristicOut()
		}
	default:
		if parsed, parseErr := domain.ParseAgentSummaryJSON(resp.Stdout); parseErr != nil {
			res.status, res.errText, res.fallback, res.out = domain.SummaryStatusFailed, fmt.Sprintf("parse agent summary JSON: %v", parseErr), true, heuristicOut()
		} else {
			res.out = parsed
		}
	}
	return res
}

func persistScopeSummaryText(ctx context.Context, st *store.Store, cfg SummaryConfig, scope, targetID string, sd scopeData, outcome summaryOutcome) {
	switch scope {
	case domain.SummaryScopeTurn:
		turnSum := sd.turnSum
		if cfg.Mode != domain.SummaryModeHeuristic && !outcome.fallback {
			turnSum = summaryOfTurn(sd, outcome.out)
		}
		if strings.TrimSpace(turnSum) == "" {
			return
		}
		if cfg.WriteMode != domain.SummaryWriteMCP {
			_, _ = turns.For(st).SetPropertyByID(ctx, targetID, sd.paneID, "summary", turnSum)
		} else if freshTurn, terr := st.Get(ctx, sd.targetRef); terr != nil || strings.TrimSpace(freshTurn.StringProp("summary")) == "" {
			_, _ = turns.For(st).SetPropertyByID(ctx, targetID, sd.paneID, "summary", turnSum)
		}
		_ = st.SaveSummaryCall(ctx, store.SummaryCall{TurnID: targetID, Result: store.SummaryByHand, At: time.Now()})
	case domain.SummaryScopePane:
		if paneSum := cmp.Or(domain.FormatAgentTurnSummary(outcome.out), strings.TrimSpace(outcome.out.Summary), sd.heuristic.Outline); paneSum != "" && !outcome.fallback { // after a failure the next run tries again
			patch := map[string]any{"summarizedAt": time.Now().UTC().Format(time.RFC3339Nano)}
			if existing, perr := st.Get(ctx, sd.targetRef); cfg.Mode != domain.SummaryModeHeuristic || perr != nil || strings.TrimSpace(existing.StringProp("summary")) == "" {
				patch["summary"] = paneSum
			}
			_, _ = st.Patch(ctx, sd.targetRef, patch)
		}
	case domain.SummaryScopeLane:
		if freshLane, lerr := st.Get(ctx, sd.targetRef); lerr == nil && strings.TrimSpace(freshLane.StringProp("summary")) == "" {
			if laneSum := cmp.Or(domain.FormatAgentTurnSummary(outcome.out), sd.heuristic.Outline); laneSum != "" {
				_, _ = st.SetProperty(ctx, sd.targetRef, "summary", laneSum)
			}
		}
	}
}

func summaryAbout(ctx context.Context, st *store.Store, scope string, sd scopeData) string {
	if scope == domain.SummaryScopeTurn {
		return InPane(ctx, st, "a turn", sd.paneID)
	}
	return fmt.Sprintf("the %s “%s”", scope, sd.targetTitle)
}

// PaneSummaryFresh returns a reusable pane summary without invoking an LLM when
// an existing pane/report summary covers all turns or every turn has its own summary.
func PaneSummaryFresh(pane domain.Record, turns []domain.Record, existingReport *domain.Record) (string, bool) {
	return panesum.Fresh(pane, turns, existingReport)
}

// UpsertPaneSummaryReport enforces the single-unread-report-per-pane invariant.
func UpsertPaneSummaryReport(ctx context.Context, st *store.Store, paneID string) (domain.Record, bool, error) {
	return upsertPaneSummary(ctx, st, paneID, "")
}

// UpsertPaneSummaryReportHeuristic refreshes a pane's unread summary report deterministically.
func UpsertPaneSummaryReportHeuristic(ctx context.Context, st *store.Store, paneID string) (domain.Record, bool, error) {
	return upsertPaneSummary(ctx, st, paneID, domain.SummaryModeHeuristic)
}

func upsertPaneSummary(ctx context.Context, st *store.Store, paneID, mode string) (domain.Record, bool, error) {
	if mode == "" && st != nil && LoadSummaryConfig(ctx, st).Mode != domain.SummaryModeOff && !IsSummaryIgnored(ctx, st, domain.SummaryScopePane, paneID) {
		if pane, err := st.Get(ctx, domain.Ref{Kind: "pane", ID: paneID}); err == nil {
			var kept *domain.Record
			if kept, mode = panesum.Reuse(pane, ListByPane(ctx, st, "turn", paneID), panesum.LatestReport(ListKind(ctx, st, "summary_report"), paneID)); kept != nil {
				return *kept, true, nil
			}
		}
	}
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
	if tk, err := st.Get(ctx, domain.Ref{Kind: "task", ID: taskID}); taskID != "" && err == nil {
		taskTitle = tk.Title()
	}
	projID, projTitle := ProjectForRefs(ctx, st, rec.Ref(), domain.Ref{Kind: "task", ID: taskID})
	out := domain.SummarySubjectForRecord(rec, projTitle, taskTitle).Report()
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
		turnOwner, pid := turns.For(st), rec.StringProp("paneId")
		turnIDs := domain.RecordStringSlice(rec.Props["turnIds"])
		seen := make(map[string]bool, len(turnIDs))
		for _, tid := range turnIDs {
			seen[tid] = true
			if _, perr := turnOwner.SetPropertyByID(ctx, tid, pid, "unread", false); perr == nil {
				turnsMarked++
			}
		}
		if pid != "" && rec.StringProp("sourceKind") == "pane" {
			for _, t := range ListByPane(ctx, st, "turn", pid) {
				if !seen[t.ID] && t.BoolProp("unread") && !t.CreatedAt.After(updated.UpdatedAt.Add(time.Second)) {
					if _, perr := turnOwner.SetProperty(ctx, t, "unread", false); perr == nil {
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
	allTurns, turnOwner := ListKind(ctx, st, "turn"), turns.For(st)
	panesTouched := map[string]bool{}
	sweptTurns, skippedAlreadySwept := 0, 0

	for _, tr := range allTurns {
		if domain.IsShellHarness(tr.StringProp("harness")) || tr.StringProp("source") == "today-sweep" || tr.HasTag("today-sweep") || (tr.CreatedAt.Before(dayStart) && tr.UpdatedAt.Before(dayStart)) {
			continue
		}
		if tr.StringProp("sweptDate") == today {
			skippedAlreadySwept++
			continue
		}
		switch strings.ToLower(strings.TrimSpace(tr.StringProp("status"))) {
		case "done", "answered", "failed", "idle":
			_, _ = turnOwner.Patch(ctx, tr, map[string]any{"sweptDate": today})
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
	allTasks, allPanes := ListKind(ctx, st, "task"), ListKind(ctx, st, "pane")
	allQuestions, allServices := append(ListKind(ctx, st, "question"), ListKind(ctx, st, "decision")...), ListKind(ctx, st, "service")
	todayTasksUpdated := 0
	for _, tk := range allTasks {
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
			"todayHealth": prog.Health, "todayProgress": prog.StatusLine, "todayBlockedOn": prog.BlockedOn,
			"todayUserActions": prog.UserActions, "todayAgentActions": prog.AgentActions,
			"todayChecklistDocId": docID, "todayCheckedAt": now.UTC().Format(time.RFC3339),
		})
		todayTasksUpdated++
	}
	return map[string]any{
		"date": today, "sweptTurns": sweptTurns, "skippedAlreadySwept": skippedAlreadySwept,
		"reportsUpdated": reportsUpdated, "todayTasksUpdated": todayTasksUpdated,
	}, nil
}
