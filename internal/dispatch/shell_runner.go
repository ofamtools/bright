package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"bright/internal/domain"
	"bright/internal/mux"
	"bright/internal/store"
)

const (
	ShellOutputInteractive  = "interactive"
	ShellOutputTempArtifact = "temp_artifact"
	ShellOutputPromptSave   = "prompt_save"

	SettingShellDefaultOutputMode = "shell.default_output_mode"

	defaultShellExecTimeout = 30 * time.Second
)

// ShellExecResult is the immutable output of a non-interactive shell command execution.
type ShellExecResult struct {
	Output   string        `json:"output"`
	ExitCode int           `json:"exitCode"`
	Duration time.Duration `json:"duration"`
}

// ShellExecRunner executes command inside cwd and returns combined output, exit code, and duration.
type ShellExecRunner func(ctx context.Context, cwd, command string) (ShellExecResult, error)

var (
	shellExecRunnerMu       sync.RWMutex
	shellExecRunnerOverride ShellExecRunner
)

// SetShellExecRunner installs a process-wide ShellExecRunner override (for tests)
// and returns a restore function.
func SetShellExecRunner(fn ShellExecRunner) func() {
	shellExecRunnerMu.Lock()
	prev := shellExecRunnerOverride
	shellExecRunnerOverride = fn
	shellExecRunnerMu.Unlock()
	return func() {
		shellExecRunnerMu.Lock()
		shellExecRunnerOverride = prev
		shellExecRunnerMu.Unlock()
	}
}

func runShellExec(ctx context.Context, cwd, command string) (ShellExecResult, error) {
	shellExecRunnerMu.RLock()
	override := shellExecRunnerOverride
	shellExecRunnerMu.RUnlock()
	if override != nil {
		return override(ctx, cwd, command)
	}
	return defaultShellExecRunner(ctx, cwd, command)
}

func defaultShellExecRunner(ctx context.Context, cwd, command string) (ShellExecResult, error) {
	if os.Getenv("BRIGHT_NO_EXEC") == "1" {
		return ShellExecResult{
			Output:   "[BRIGHT_NO_EXEC=1] skipped execution of: " + command,
			ExitCode: 0,
			Duration: 0,
		}, nil
	}
	if cwd != "" {
		if err := domain.CheckCwd(cwd); err != nil {
			return ShellExecResult{ExitCode: -1}, err
		}
	}
	if err := mayStart(ctx, domain.ProgramStart{Text: command}); err != nil {
		return ShellExecResult{ExitCode: -1}, err
	}
	start := time.Now()
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	if cwd != "" {
		cmd.Dir = cwd
	}
	out, err := cmd.CombinedOutput()
	dur := time.Since(start)
	if err == nil {
		return ShellExecResult{
			Output:   string(out),
			ExitCode: 0,
			Duration: dur,
		}, nil
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return ShellExecResult{
			Output:   string(out),
			ExitCode: 124,
			Duration: dur,
		}, fmt.Errorf("shell command timed out: %w", ctx.Err())
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return ShellExecResult{
			Output:   string(out),
			ExitCode: exitErr.ExitCode(),
			Duration: dur,
		}, nil
	}
	return ShellExecResult{
		Output:   string(out),
		ExitCode: -1,
		Duration: dur,
	}, err
}

func normalizeShellCWD(raw string) string {
	resolved := strings.TrimSpace(domain.ResolveCwd(raw))
	if resolved == "" {
		return ""
	}
	return filepath.Clean(resolved)
}

// ResolveContextualCWD resolves the working directory for a shell command in strict precedence:
//  1. Explicit cwd argument (if non-empty)
//  2. Focused/specified live pane cwd (from mx.Get(paneID) or stored pane record)
//  3. Focused/specified task cwd (or parent task's cwd)
//  4. Linked project cwd / path / first dir record
//  5. os.Getwd() fallback
func ResolveContextualCWD(ctx context.Context, st *store.Store, mx mux.Backend, explicitCWD, paneID, taskID, projectID string) (cwd, source string) {
	// 1. Explicit cwd argument.
	if clean := normalizeShellCWD(explicitCWD); clean != "" {
		return clean, "explicit"
	}

	paneID = strings.TrimSpace(paneID)
	taskID = strings.TrimSpace(taskID)
	projectID = strings.TrimSpace(projectID)

	var candidateProjects []string
	addProject := func(pid string) {
		pid = strings.TrimSpace(pid)
		if pid != "" && !slices.Contains(candidateProjects, pid) {
			candidateProjects = append(candidateProjects, pid)
		}
	}
	addProject(projectID)

	// 2. Focused/specified live pane cwd (from mx.Get or stored pane record).
	paneTaskID := ""
	var paneRef domain.Ref
	if paneID != "" {
		if mx != nil {
			if info, ok := mx.Get(paneID); ok {
				if clean := normalizeShellCWD(info.Cwd); clean != "" {
					return clean, "pane"
				}
				paneTaskID = strings.TrimSpace(info.TaskID)
				addProject(info.ProjectID)
			}
		}
		if st != nil {
			ref := domain.Ref{Kind: "pane", ID: paneID}
			if rec, err := st.Get(ctx, ref); err == nil {
				paneRef = rec.Ref()
				if clean := normalizeShellCWD(rec.StringProp("cwd")); clean != "" {
					return clean, "pane"
				}
				if paneTaskID == "" {
					paneTaskID = strings.TrimSpace(rec.StringProp("taskId"))
				}
				addProject(rec.StringProp("projectId"))
			}
		}
	}

	// 3. Focused/specified task cwd (walking parentId ancestors).
	curTaskID := cmp.Or(taskID, paneTaskID)
	var taskProjectCandidates []string
	if st != nil && curTaskID != "" {
		visited := map[string]bool{}
		for curTaskID != "" && !visited[curTaskID] {
			visited[curTaskID] = true
			tRef := domain.Ref{Kind: "task", ID: curTaskID}
			rec, err := st.Get(ctx, tRef)
			if err != nil {
				break
			}
			if clean := normalizeShellCWD(cmp.Or(rec.StringProp("cwd"), rec.StringProp("path"))); clean != "" {
				return clean, "task"
			}
			if pid := strings.TrimSpace(rec.StringProp("projectId")); pid != "" && !slices.Contains(taskProjectCandidates, pid) {
				taskProjectCandidates = append(taskProjectCandidates, pid)
			}
			for _, pid := range relatedProjectIDs(ctx, st, tRef) {
				if !slices.Contains(taskProjectCandidates, pid) {
					taskProjectCandidates = append(taskProjectCandidates, pid)
				}
			}
			curTaskID = strings.TrimSpace(rec.StringProp("parentId"))
		}
	}

	// 4. Linked project cwd / path / first dir record.
	if st != nil {
		if !paneRef.IsZero() {
			for _, pid := range relatedProjectIDs(ctx, st, paneRef) {
				addProject(pid)
			}
		}
		for _, pid := range taskProjectCandidates {
			addProject(pid)
		}
		for _, pid := range candidateProjects {
			if pcwd := resolveProjectCWD(ctx, st, pid); pcwd != "" {
				return pcwd, "project"
			}
		}
	}

	// 5. os.Getwd() fallback.
	if wd, err := os.Getwd(); err == nil {
		if clean := normalizeShellCWD(wd); clean != "" {
			return clean, "getwd"
		}
	}
	return ".", "getwd"
}

func relatedProjectIDs(ctx context.Context, st *store.Store, ref domain.Ref) []string {
	if st == nil || ref.IsZero() {
		return nil
	}
	rels, err := st.Related(ctx, ref, "")
	if err != nil {
		return nil
	}
	var out []string
	for _, rel := range rels {
		if rel.Edge != EdgeInProject && rel.Edge != "projectId" {
			continue
		}
		other := rel.To
		if other == ref {
			other = rel.From
		}
		if other.Kind == "project" && other.ID != "" && !slices.Contains(out, other.ID) {
			out = append(out, other.ID)
		}
	}
	return out
}

func resolveProjectCWD(ctx context.Context, st *store.Store, projectID string) string {
	projRef := domain.Ref{Kind: "project", ID: projectID}
	proj, err := st.Get(ctx, projRef)
	if err != nil {
		return ""
	}
	if clean := normalizeShellCWD(proj.StringProp("cwd")); clean != "" {
		return clean
	}
	if clean := normalizeShellCWD(proj.StringProp("path")); clean != "" {
		return clean
	}
	for _, d := range domain.Strings(proj.Props["dirs"]) {
		if clean := normalizeShellCWD(d); clean != "" {
			return clean
		}
	}

	// Check linked `dir` records via relations first, then by projectId property.
	var dirIDs []string
	if rels, rerr := st.Related(ctx, projRef, ""); rerr == nil {
		for _, rel := range rels {
			other := rel.To
			if other == projRef {
				other = rel.From
			}
			if other.Kind == "dir" && other.ID != "" && !slices.Contains(dirIDs, other.ID) {
				dirIDs = append(dirIDs, other.ID)
			}
		}
	}
	sort.Strings(dirIDs)
	for _, did := range dirIDs {
		rec, gerr := st.Get(ctx, domain.Ref{Kind: "dir", ID: did})
		if gerr != nil || rec.BoolProp("archived") {
			continue
		}
		if clean := normalizeShellCWD(cmp.Or(rec.StringProp("path"), rec.StringProp("cwd"))); clean != "" {
			return clean
		}
	}

	if dirs, lerr := st.List(ctx, domain.Query{
		Kind:    "dir",
		Filters: map[string]string{"projectId": proj.ID},
		SortBy:  "id",
		Limit:   20,
	}); lerr == nil {
		for _, rec := range dirs {
			if rec.BoolProp("archived") {
				continue
			}
			if clean := normalizeShellCWD(cmp.Or(rec.StringProp("path"), rec.StringProp("cwd"))); clean != "" {
				return clean
			}
		}
	}
	return ""
}

// DispatchShellRun handles the unified `shell.run` action with contextual CWD resolution
// and 3 outputMode variants: interactive, temp_artifact, and prompt_save.
func (d *Dispatcher) DispatchShellRun(ctx context.Context, args map[string]any) (Result, error) {
	const actionID = "shell.run"

	cmdText := strings.TrimSpace(cmp.Or(strArg(args, "command"), strArg(args, "cmd"), strArg(args, "prompt")))
	if cmdText == "" {
		if d.hasUIHook() {
			return Result{
				ActionID: actionID,
				Message:  "Run Shell Command",
				UIEffect: actionID,
				Meta:     args,
			}, nil
		}
		return Result{}, errors.New("command is required")
	}

	outputMode := strings.ToLower(strings.TrimSpace(cmp.Or(strArg(args, "outputMode"), strArg(args, "output_mode"))))
	if outputMode == "" && d.store != nil {
		if v, ok := settingString(ctx, d.store, SettingShellDefaultOutputMode); ok && v != "" {
			outputMode = strings.ToLower(strings.TrimSpace(v))
		}
	}
	if outputMode == "" {
		outputMode = ShellOutputInteractive
	}
	switch outputMode {
	case ShellOutputInteractive, ShellOutputTempArtifact, ShellOutputPromptSave:
	default:
		return Result{}, fmt.Errorf("unsupported outputMode %q (expected %s, %s, or %s)",
			outputMode, ShellOutputInteractive, ShellOutputTempArtifact, ShellOutputPromptSave)
	}

	explicitCWD := strings.TrimSpace(strArg(args, "cwd"))
	paneID := strings.TrimSpace(cmp.Or(strArg(args, "paneId"), strArg(args, "parentId")))
	taskID := strings.TrimSpace(strArg(args, "taskId"))
	laneID := strings.TrimSpace(strArg(args, "laneId"))
	projectID := strings.TrimSpace(strArg(args, "projectId"))
	title := strings.TrimSpace(strArg(args, "title"))

	cwd, cwdSource := ResolveContextualCWD(ctx, d.store, d.mux, explicitCWD, paneID, taskID, projectID)

	var parentRefs []domain.Ref
	if taskID != "" {
		parentRefs = append(parentRefs, domain.Ref{Kind: "task", ID: taskID})
	}
	if paneID != "" {
		parentRefs = append(parentRefs, domain.Ref{Kind: "pane", ID: paneID})
	}
	if laneID != "" {
		parentRefs = append(parentRefs, domain.Ref{Kind: "lane", ID: laneID})
	}
	var projIDs []string
	if d.store != nil {
		projIDs = d.resolveInheritedProjects(ctx, parseStringListArg(projectID), parentRefs...)
	} else if projectID != "" {
		projIDs = []string{projectID}
	}
	primaryProj := ""
	if len(projIDs) > 0 {
		primaryProj = projIDs[0]
	}

	switch outputMode {
	case ShellOutputInteractive:
		return d.runShellInteractive(ctx, actionID, cmdText, title, cwd, cwdSource, paneID, taskID, laneID, primaryProj, projIDs)
	case ShellOutputTempArtifact:
		timeout := resolveShellTimeout(args)
		return d.runShellTempArtifact(ctx, actionID, cmdText, title, cwd, cwdSource, paneID, taskID, primaryProj, projIDs, parentRefs, timeout)
	case ShellOutputPromptSave:
		timeout := resolveShellTimeout(args)
		return d.runShellPromptSave(ctx, actionID, cmdText, title, cwd, cwdSource, taskID, primaryProj, projIDs, parentRefs, args, timeout)
	default:
		return Result{}, fmt.Errorf("unsupported outputMode %q", outputMode)
	}
}

func resolveShellTimeout(args map[string]any) time.Duration {
	sec := intArg(args, "timeoutSeconds")
	if sec <= 0 {
		sec = intArg(args, "timeout")
	}
	if sec <= 0 {
		return defaultShellExecTimeout
	}
	return time.Duration(sec) * time.Second
}

func shellFirstLineTitle(cmdText string, maxRunes int) string {
	first := strings.TrimSpace(strings.SplitN(cmdText, "\n", 2)[0])
	if r := []rune(first); len(r) > maxRunes {
		return string(r[:maxRunes]) + "…"
	}
	return first
}

func (d *Dispatcher) runShellInteractive(
	ctx context.Context,
	actionID, cmdText, title, cwd, cwdSource, paneID, taskID, laneID, primaryProj string,
	projIDs []string,
) (Result, error) {
	if title == "" {
		title = shellFirstLineTitle(cmdText, 36)
	}
	var paneRec domain.Record
	if d.mux != nil {
		var hSpec *mux.HarnessSpec
		if d.store != nil {
			if rec, err := d.store.Get(ctx, domain.Ref{Kind: "harness", ID: "shell"}); err == nil {
				hs := mux.HarnessFromRecord(rec)
				hSpec = &hs
			}
		}
		info, err := d.mux.Spawn(mux.SpawnOptions{
			Title:         title,
			Harness:       "shell",
			HarnessSpec:   hSpec,
			Cwd:           cwd,
			TaskID:        taskID,
			LaneID:        laneID,
			ProjectID:     primaryProj,
			InitialPrompt: cmdText,
		})
		if err != nil {
			return Result{}, err
		}
		paneProps := map[string]any{
			"title":     info.Title,
			"harness":   info.Harness,
			"model":     info.Model,
			"runStatus": info.Status,
			"command":   cmp.Or(info.Command, cmdText),
			"cwd":       cmp.Or(info.Cwd, cwd),
			"taskId":    taskID,
		}
		if laneID != "" {
			paneProps["laneId"] = laneID
		}
		if primaryProj != "" {
			paneProps["projectId"] = primaryProj
		}
		if paneID != "" {
			paneProps["parentId"] = paneID
		}
		if d.store != nil {
			var uerr error
			paneRec, uerr = d.store.Upsert(ctx, "pane", info.ID, paneProps)
			if uerr != nil {
				return Result{}, uerr
			}
		} else {
			paneRec = domain.Record{Kind: "pane", ID: info.ID, Props: paneProps}
		}
	} else {
		if d.store == nil {
			return Result{}, errors.New("store or mux is required for interactive shell.run")
		}
		paneProps := map[string]any{
			"title":     title,
			"harness":   "shell",
			"runStatus": "idle",
			"command":   cmdText,
			"cwd":       cwd,
			"taskId":    taskID,
		}
		if laneID != "" {
			paneProps["laneId"] = laneID
		}
		if primaryProj != "" {
			paneProps["projectId"] = primaryProj
		}
		if paneID != "" {
			paneProps["parentId"] = paneID
		}
		var err error
		paneRec, err = d.store.Create(ctx, "pane", "", paneProps)
		if err != nil {
			return Result{}, err
		}
	}

	if d.store != nil {
		if taskID != "" {
			_, _ = d.store.Relate(ctx, paneRec.Ref(), EdgeWorksOn, domain.Ref{Kind: "task", ID: taskID}, nil)
		}
		d.applyInheritedProjects(ctx, paneRec, projIDs)
		paneRec = d.syncPaneLaneGraph(ctx, paneRec, laneID, paneID)
		if fresh, ferr := d.store.Get(ctx, paneRec.Ref()); ferr == nil {
			paneRec = fresh
		}
	}

	return Result{
		ActionID: actionID,
		Message:  fmt.Sprintf("Running %q in %s (%s)", shellFirstLineTitle(cmdText, 40), paneRec.ID, cwd),
		Done:     paneRec,
		UIEffect: "focus_agents",
		Meta: map[string]any{
			"outputMode": ShellOutputInteractive,
			"cwd":        cwd,
			"cwdSource":  cwdSource,
			"command":    cmdText,
			"paneId":     paneRec.ID,
		},
	}, nil
}

func (d *Dispatcher) runShellTempArtifact(
	ctx context.Context,
	actionID, cmdText, title, cwd, cwdSource, paneID, taskID, primaryProj string,
	projIDs []string,
	parentRefs []domain.Ref,
	timeout time.Duration,
) (Result, error) {
	if d.store == nil {
		return Result{}, errors.New("store is required for temp_artifact shell.run")
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	execRes, err := runShellExec(runCtx, cwd, cmdText)
	if err != nil {
		return Result{}, err
	}

	if title == "" {
		title = "$ " + cmdText
	}
	props := map[string]any{
		"title":      title,
		"language":   "shell",
		"body":       execRes.Output,
		"code":       execRes.Output,
		"command":    cmdText,
		"cwd":        cwd,
		"cwdSource":  cwdSource,
		"exitCode":   execRes.ExitCode,
		"durationMs": execRes.Duration.Milliseconds(),
		"temporary":  true,
		"outputMode": ShellOutputTempArtifact,
	}
	if taskID != "" {
		props["taskId"] = taskID
	}
	if paneID != "" {
		props["paneId"] = paneID
	}
	if primaryProj != "" {
		props["projectId"] = primaryProj
	}

	snippetRec, err := d.store.Create(ctx, "snippet", "", props)
	if err != nil {
		return Result{}, err
	}
	if taskID != "" {
		_, _ = d.store.Relate(ctx, domain.Ref{Kind: "task", ID: taskID}, EdgeHasArtifact, snippetRec.Ref(), nil)
	}
	if paneID != "" {
		_, _ = d.store.Relate(ctx, snippetRec.Ref(), "captured_from", domain.Ref{Kind: "pane", ID: paneID}, nil)
	}
	d.applyInheritedProjects(ctx, snippetRec, projIDs, parentRefs...)
	if fresh, ferr := d.store.Get(ctx, snippetRec.Ref()); ferr == nil {
		snippetRec = fresh
	}

	return Result{
		ActionID: actionID,
		Message:  fmt.Sprintf("Captured %q (exit %d, %dms) -> %s", shellFirstLineTitle(cmdText, 36), execRes.ExitCode, execRes.Duration.Milliseconds(), snippetRec.Ref()),
		Done:     snippetRec,
		Meta: map[string]any{
			"outputMode": ShellOutputTempArtifact,
			"cwd":        cwd,
			"cwdSource":  cwdSource,
			"command":    cmdText,
			"exitCode":   execRes.ExitCode,
			"durationMs": execRes.Duration.Milliseconds(),
			"snippetId":  snippetRec.ID,
		},
	}, nil
}

func (d *Dispatcher) runShellPromptSave(
	ctx context.Context,
	actionID, cmdText, title, cwd, cwdSource, taskID, primaryProj string,
	projIDs []string,
	parentRefs []domain.Ref,
	args map[string]any,
	timeout time.Duration,
) (Result, error) {
	if d.store == nil {
		return Result{}, errors.New("store is required for prompt_save shell.run")
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	execRes, err := runShellExec(runCtx, cwd, cmdText)
	if err != nil {
		return Result{}, err
	}

	if title == "" {
		title = shellFirstLineTitle(cmdText, 48)
	}
	props := map[string]any{
		"title":        title,
		"command":      cmdText,
		"cwd":          cwd,
		"cwdSource":    cwdSource,
		"starred":      boolArg(args, "starred", false),
		"lastOutput":   execRes.Output,
		"lastExitCode": execRes.ExitCode,
		"durationMs":   execRes.Duration.Milliseconds(),
	}
	if desc := strings.TrimSpace(strArg(args, "description")); desc != "" {
		props["description"] = desc
	}
	if taskID != "" {
		props["taskId"] = taskID
	}
	if primaryProj != "" {
		props["projectId"] = primaryProj
	}

	cmdRec, err := d.store.Create(ctx, "command", "", props)
	if err != nil {
		return Result{}, err
	}

	tags := append([]string{"saved-cmd"}, parseStringListArg(args["tags"])...)
	if tagged, terr := d.syncRecordTags(ctx, cmdRec, tags); terr == nil {
		cmdRec = tagged
	}
	if taskID != "" {
		_, _ = d.store.Relate(ctx, cmdRec.Ref(), "attached_to", domain.Ref{Kind: "task", ID: taskID}, nil)
		_, _ = d.store.Relate(ctx, domain.Ref{Kind: "task", ID: taskID}, EdgeHasArtifact, cmdRec.Ref(), nil)
	}
	d.applyInheritedProjects(ctx, cmdRec, projIDs, parentRefs...)
	if fresh, ferr := d.store.Get(ctx, cmdRec.Ref()); ferr == nil {
		cmdRec = fresh
	}

	return Result{
		ActionID: actionID,
		Message:  fmt.Sprintf("Ran & saved command %q (%s, exit %d)", cmdRec.Title(), cmdRec.ID, execRes.ExitCode),
		Done:     cmdRec,
		Meta: map[string]any{
			"outputMode": ShellOutputPromptSave,
			"cwd":        cwd,
			"cwdSource":  cwdSource,
			"command":    cmdText,
			"commandId":  cmdRec.ID,
			"output":     execRes.Output,
			"exitCode":   execRes.ExitCode,
			"durationMs": execRes.Duration.Milliseconds(),
		},
	}, nil
}
