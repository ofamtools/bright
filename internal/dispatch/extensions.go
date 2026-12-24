package dispatch

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"bright/internal/catalog"
	"bright/internal/domain"
)

const (
	// SettingExtensionsEnabled controls whether PATH extension discovery and execution are enabled.
	SettingExtensionsEnabled = "extensions.enabled"

	defaultExtensionDiscoveryTimeout = 2 * time.Second
	defaultExtensionExecTimeout      = 30 * time.Second

	edgeProvidesAction = "provides"
)

// ExtensionExecRequest describes a single CLI extension or cli_action command invocation.
type ExtensionExecRequest struct {
	Binary  string            `json:"binary,omitempty"`
	Args    []string          `json:"args,omitempty"`
	Command string            `json:"command,omitempty"`
	Cwd     string            `json:"cwd,omitempty"`
	Stdin   string            `json:"stdin,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
}

// ExtensionExecResult is the immutable output returned by an ExtensionExecRunner.
type ExtensionExecResult struct {
	Stdout   string        `json:"stdout"`
	Stderr   string        `json:"stderr,omitempty"`
	ExitCode int           `json:"exitCode"`
	Duration time.Duration `json:"duration"`
}

// ExtensionExecRunner executes a bright-* extension binary or a cli_action command.
type ExtensionExecRunner func(ctx context.Context, req ExtensionExecRequest) (ExtensionExecResult, error)

// ExtensionDiscoveryReport summarizes a PATH scan for executable bright-* binaries.
type ExtensionDiscoveryReport struct {
	Extensions   []domain.ExtensionSpec `json:"extensions"`
	CLIActions   []domain.CLIActionSpec `json:"cliActions,omitempty"`
	ScannedDirs  []string               `json:"scannedDirs"`
	SkippedExec  bool                   `json:"skippedExec,omitempty"`
	Errors       []string               `json:"errors,omitempty"`
	DiscoveredAt string                 `json:"discoveredAt"`
}

var (
	extensionExecRunnerMu       sync.RWMutex
	extensionExecRunnerOverride ExtensionExecRunner
)

// SetExtensionExecRunner installs a process-wide ExtensionExecRunner override
// (primarily for deterministic unit tests) and returns a restore callback.
func SetExtensionExecRunner(fn ExtensionExecRunner) func() {
	extensionExecRunnerMu.Lock()
	prev := extensionExecRunnerOverride
	extensionExecRunnerOverride = fn
	extensionExecRunnerMu.Unlock()
	return func() {
		extensionExecRunnerMu.Lock()
		extensionExecRunnerOverride = prev
		extensionExecRunnerMu.Unlock()
	}
}

func currentExtensionExecRunner() ExtensionExecRunner {
	extensionExecRunnerMu.RLock()
	override := extensionExecRunnerOverride
	extensionExecRunnerMu.RUnlock()
	return override
}

func runExtensionExec(ctx context.Context, req ExtensionExecRequest) (ExtensionExecResult, error) {
	if override := currentExtensionExecRunner(); override != nil {
		return override(ctx, req)
	}
	return defaultExtensionExecRunner(ctx, req)
}

func defaultExtensionExecRunner(ctx context.Context, req ExtensionExecRequest) (ExtensionExecResult, error) {
	if os.Getenv("BRIGHT_NO_EXEC") == "1" {
		target := cmp.Or(req.Command, strings.TrimSpace(req.Binary+" "+strings.Join(req.Args, " ")))
		return ExtensionExecResult{
			Stdout:   "[BRIGHT_NO_EXEC=1] skipped execution of: " + target,
			ExitCode: 0,
		}, nil
	}
	if req.Cwd != "" {
		if err := domain.CheckCwd(req.Cwd); err != nil {
			return ExtensionExecResult{ExitCode: -1}, err
		}
	}

	var cmd *exec.Cmd
	switch {
	case strings.TrimSpace(req.Binary) != "":
		cmd = exec.CommandContext(ctx, req.Binary, req.Args...)
	case strings.TrimSpace(req.Command) != "":
		cmd = exec.CommandContext(ctx, "sh", "-c", req.Command)
	default:
		return ExtensionExecResult{ExitCode: -1}, errors.New("extension exec request requires binary or command")
	}

	if req.Cwd != "" {
		cmd.Dir = req.Cwd
	}
	if req.Stdin != "" {
		cmd.Stdin = strings.NewReader(req.Stdin)
	}
	if len(req.Env) > 0 {
		env := append([]string(nil), os.Environ()...)
		for k, v := range req.Env {
			env = append(env, k+"="+v)
		}
		cmd.Env = env
	}

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	start := time.Now()
	err := cmd.Run()
	dur := time.Since(start)
	if err == nil {
		return ExtensionExecResult{
			Stdout:   stdout.String(),
			Stderr:   stderr.String(),
			ExitCode: 0,
			Duration: dur,
		}, nil
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return ExtensionExecResult{
			Stdout:   stdout.String(),
			Stderr:   stderr.String(),
			ExitCode: 124,
			Duration: dur,
		}, fmt.Errorf("extension command timed out: %w", ctx.Err())
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return ExtensionExecResult{
			Stdout:   stdout.String(),
			Stderr:   stderr.String(),
			ExitCode: exitErr.ExitCode(),
			Duration: dur,
		}, nil
	}
	return ExtensionExecResult{
		Stdout:   stdout.String(),
		Stderr:   stderr.String(),
		ExitCode: -1,
		Duration: dur,
	}, err
}

// DiscoverPATHExtensions scans pathDirs (defaults to filepath.SplitList(os.Getenv("PATH")))
// for executable `bright-*` binaries, invokes `<bin> catalog` with a 2s timeout per binary,
// and parses the returned JSON action catalog into normalized ExtensionSpec + CLIActionSpec values.
// When runner is nil and no test runner is installed, BRIGHT_NO_EXEC=1 skips real process execution.
func DiscoverPATHExtensions(ctx context.Context, pathDirs []string, runner ExtensionExecRunner) (ExtensionDiscoveryReport, error) {
	return discoverPATHExtensionsWithTimeout(ctx, pathDirs, runner, defaultExtensionDiscoveryTimeout)
}

func discoverPATHExtensionsWithTimeout(ctx context.Context, pathDirs []string, runner ExtensionExecRunner, perExtTimeout time.Duration) (ExtensionDiscoveryReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if perExtTimeout <= 0 {
		perExtTimeout = defaultExtensionDiscoveryTimeout
	}
	if len(pathDirs) == 0 {
		pathDirs = filepath.SplitList(os.Getenv("PATH"))
	}

	nowStr := time.Now().UTC().Format(time.RFC3339)
	report := ExtensionDiscoveryReport{
		Extensions:   []domain.ExtensionSpec{},
		CLIActions:   []domain.CLIActionSpec{},
		ScannedDirs:  []string{},
		DiscoveredAt: nowStr,
	}

	activeRunner := runner
	if activeRunner == nil {
		activeRunner = currentExtensionExecRunner()
	}
	skipRealExec := activeRunner == nil && os.Getenv("BRIGHT_NO_EXEC") == "1"
	if skipRealExec {
		report.SkippedExec = true
	}

	seenDirs := map[string]bool{}
	seenBins := map[string]bool{}
	type candidate struct {
		binary string
		path   string
	}
	var candidates []candidate

	for _, rawDir := range pathDirs {
		dir := strings.TrimSpace(rawDir)
		if dir == "" {
			continue
		}
		cleanDir := filepath.Clean(dir)
		if seenDirs[cleanDir] {
			continue
		}
		seenDirs[cleanDir] = true
		entries, err := os.ReadDir(cleanDir)
		if err != nil {
			continue
		}
		report.ScannedDirs = append(report.ScannedDirs, cleanDir)

		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		slices.Sort(names)

		for _, name := range names {
			if !strings.HasPrefix(name, domain.ExtensionBinaryPrefix) || len(name) <= len(domain.ExtensionBinaryPrefix) {
				continue
			}
			if seenBins[name] {
				continue
			}
			fullPath := filepath.Join(cleanDir, name)
			info, err := os.Stat(fullPath)
			if err != nil || info.IsDir() || !info.Mode().IsRegular() || info.Mode()&0o111 == 0 {
				continue
			}
			seenBins[name] = true
			candidates = append(candidates, candidate{binary: name, path: fullPath})
		}
	}

	if skipRealExec {
		return report, nil
	}
	if activeRunner == nil {
		activeRunner = defaultExtensionExecRunner
	}

	for _, cand := range candidates {
		extCtx, cancel := context.WithTimeout(ctx, perExtTimeout)
		execRes, execErr := activeRunner(extCtx, ExtensionExecRequest{
			Binary: cand.path,
			Args:   []string{"catalog"},
		})
		cancel()

		if execErr != nil || execRes.ExitCode != 0 {
			errMsg := ""
			if execErr != nil {
				errMsg = execErr.Error()
			} else {
				errDetail := strings.TrimSpace(cmp.Or(execRes.Stderr, execRes.Stdout))
				if errDetail != "" {
					errMsg = fmt.Sprintf("exit %d: %s", execRes.ExitCode, errDetail)
				} else {
					errMsg = fmt.Sprintf("exit %d", execRes.ExitCode)
				}
			}
			extName := domain.ExtensionNameFromBinary(cand.binary)
			report.Errors = append(report.Errors, fmt.Sprintf("%s: %s", cand.binary, errMsg))
			report.Extensions = append(report.Extensions, domain.ExtensionSpec{
				ID:               domain.ExtensionRecordID(extName),
				Name:             extName,
				Title:            cand.binary,
				Binary:           cand.binary,
				Path:             cand.path,
				Enabled:          false,
				Status:           domain.ExtensionStatusError,
				ActionCount:      0,
				LastDiscoveredAt: nowStr,
				LastError:        errMsg,
			})
			continue
		}

		extSpec, parseErr := domain.ParseExtensionCatalogJSON(cand.binary, cand.path, []byte(execRes.Stdout))
		if parseErr != nil {
			extName := domain.ExtensionNameFromBinary(cand.binary)
			report.Errors = append(report.Errors, fmt.Sprintf("%s: %v", cand.binary, parseErr))
			report.Extensions = append(report.Extensions, domain.ExtensionSpec{
				ID:               domain.ExtensionRecordID(extName),
				Name:             extName,
				Title:            cand.binary,
				Binary:           cand.binary,
				Path:             cand.path,
				Enabled:          false,
				Status:           domain.ExtensionStatusError,
				ActionCount:      0,
				LastDiscoveredAt: nowStr,
				LastError:        parseErr.Error(),
			})
			continue
		}
		extSpec.LastDiscoveredAt = nowStr
		report.Extensions = append(report.Extensions, extSpec)
		for _, act := range extSpec.Actions {
			report.CLIActions = append(report.CLIActions, act.ToCLIActionSpec(extSpec))
		}
	}

	slices.SortFunc(report.Extensions, func(a, b domain.ExtensionSpec) int {
		return cmp.Compare(a.ID, b.ID)
	})
	slices.SortFunc(report.CLIActions, func(a, b domain.CLIActionSpec) int {
		return cmp.Compare(a.ID, b.ID)
	})

	return report, nil
}

// ExtensionsEnabled reports whether CLI extensions & actions are enabled via setting:extensions.enabled.
func (d *Dispatcher) ExtensionsEnabled(ctx context.Context) bool {
	if d.store == nil {
		return true
	}
	rec, err := d.store.Get(ctx, domain.Ref{Kind: "setting", ID: SettingExtensionsEnabled})
	if err != nil {
		return true
	}
	if raw, ok := rec.Props["value"]; ok && raw != nil {
		return rec.BoolProp("value")
	}
	return true
}

// CLIActionSpecs returns catalog.ActionSpecs projected from all enabled, non-archived
// `cli_action` records so CLI, MCP, Command Palette, and typed form builders share one schema.
func (d *Dispatcher) CLIActionSpecs(ctx context.Context) []catalog.ActionSpec {
	if d.store == nil || !d.ExtensionsEnabled(ctx) {
		return nil
	}
	recs, err := d.store.List(ctx, domain.Query{Kind: "cli_action"})
	if err != nil || len(recs) == 0 {
		return nil
	}
	out := make([]catalog.ActionSpec, 0, len(recs))
	seen := make(map[string]bool, len(recs))
	for _, rec := range recs {
		spec := domain.ParseCLIAction(rec)
		if !spec.Enabled {
			continue
		}
		as := spec.ToActionSpec()
		if as.ID == "" || seen[as.ID] {
			continue
		}
		seen[as.ID] = true
		out = append(out, as)
	}
	slices.SortFunc(out, func(a, b catalog.ActionSpec) int {
		return cmp.Compare(a.ID, b.ID)
	})
	return out
}

// SyncDiscoveredExtensions scans pathDirs for bright-* binaries, upserts first-class
// `extension` records into SQLite, and optionally upserts + links `cli_action` records.
func (d *Dispatcher) SyncDiscoveredExtensions(ctx context.Context, pathDirs []string, runner ExtensionExecRunner, syncActions bool) (ExtensionDiscoveryReport, []domain.Record, []domain.Record, error) {
	return d.syncDiscoveredExtensionsWithTimeout(ctx, pathDirs, runner, syncActions, defaultExtensionDiscoveryTimeout)
}

func (d *Dispatcher) syncDiscoveredExtensionsWithTimeout(ctx context.Context, pathDirs []string, runner ExtensionExecRunner, syncActions bool, timeout time.Duration) (ExtensionDiscoveryReport, []domain.Record, []domain.Record, error) {
	report, err := discoverPATHExtensionsWithTimeout(ctx, pathDirs, runner, timeout)
	if err != nil {
		return report, nil, nil, err
	}
	if d.store == nil {
		return report, nil, nil, errors.New("store not configured")
	}

	extRecords := make([]domain.Record, 0, len(report.Extensions))
	enabledByExtID := make(map[string]bool, len(report.Extensions))

	for i, ext := range report.Extensions {
		if existing, gerr := d.store.Get(ctx, domain.Ref{Kind: "extension", ID: ext.ID}); gerr == nil {
			if rawEnabled, ok := existing.Props["enabled"]; ok && rawEnabled != nil {
				ext.Enabled = existing.BoolProp("enabled")
				if !ext.Enabled && ext.Status == domain.ExtensionStatusReady {
					ext.Status = domain.ExtensionStatusDisabled
				}
			}
		}
		report.Extensions[i] = ext
		enabledByExtID[ext.ID] = ext.Enabled

		saved, uerr := d.store.Upsert(ctx, "extension", ext.ID, ext.ToProps())
		if uerr != nil {
			return report, extRecords, nil, uerr
		}
		extRecords = append(extRecords, saved)
	}

	var cliRecords []domain.Record
	if syncActions {
		cliRecords = make([]domain.Record, 0, len(report.CLIActions))
		for i, act := range report.CLIActions {
			if extEnabled, ok := enabledByExtID[act.ExtensionID]; ok {
				act.Enabled = extEnabled
			}
			if existing, gerr := d.store.Get(ctx, domain.Ref{Kind: "cli_action", ID: act.ID}); gerr == nil {
				if rawEnabled, ok := existing.Props["enabled"]; ok && rawEnabled != nil {
					act.Enabled = existing.BoolProp("enabled")
				}
			}
			report.CLIActions[i] = act

			saved, uerr := d.store.Upsert(ctx, "cli_action", act.ID, act.ToProps())
			if uerr != nil {
				return report, extRecords, cliRecords, uerr
			}
			if act.ExtensionID != "" {
				_, _ = d.store.Relate(ctx,
					domain.Ref{Kind: "extension", ID: act.ExtensionID},
					edgeProvidesAction,
					saved.Ref(),
					nil,
				)
			}
			cliRecords = append(cliRecords, saved)
		}
	}

	return report, extRecords, cliRecords, nil
}

func (d *Dispatcher) dispatchExtensionAction(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	switch actionID {
	case "extension.discover":
		return d.handleExtensionDiscover(ctx, args)
	case "extension.run":
		return d.handleExtensionRun(ctx, args)
	case "cli_action.run":
		return d.handleCLIActionRun(ctx, args)
	default:
		return Result{}, fmt.Errorf("unknown extension action %q", actionID)
	}
}

func (d *Dispatcher) handleExtensionDiscover(ctx context.Context, args map[string]any) (Result, error) {
	if !d.ExtensionsEnabled(ctx) {
		return Result{}, errors.New("CLI extensions are disabled (setting:extensions.enabled=false)")
	}
	pathDirs := parsePathDirsArg(args["pathDirs"])
	timeout := defaultExtensionDiscoveryTimeout
	if ms := intArg(args, "timeoutMs"); ms > 0 {
		timeout = time.Duration(ms) * time.Millisecond
	}
	syncActions := boolArg(args, "syncActions", true)

	report, extRecs, cliRecs, err := d.syncDiscoveredExtensionsWithTimeout(ctx, pathDirs, nil, syncActions, timeout)
	if err != nil {
		return Result{}, err
	}

	msg := fmt.Sprintf("Discovered %d extension(s), synced %d CLI action(s)", len(extRecs), len(cliRecs))
	if report.SkippedExec {
		msg = "Extension discovery skipped execution (BRIGHT_NO_EXEC=1)"
	} else if len(report.Errors) > 0 {
		msg = fmt.Sprintf("%s (%d error(s))", msg, len(report.Errors))
	}

	return Result{
		ActionID: "extension.discover",
		Message:  msg,
		Data: map[string]any{
			"report":     report,
			"extensions": extRecs,
			"cliActions": cliRecs,
			"errors":     report.Errors,
		},
		Meta: map[string]any{
			"extensionCount": len(extRecs),
			"actionCount":    len(cliRecs),
			"skippedExec":    report.SkippedExec,
		},
	}, nil
}

func (d *Dispatcher) handleExtensionRun(ctx context.Context, args map[string]any) (Result, error) {
	const actionID = "extension.run"
	if !d.ExtensionsEnabled(ctx) {
		return Result{}, errors.New("CLI extensions are disabled (setting:extensions.enabled=false)")
	}
	extQuery := strings.TrimSpace(strArg(args, "extension"))
	actQuery := strings.TrimSpace(strArg(args, "action"))
	if extQuery == "" {
		return Result{}, errors.New("extension is required")
	}
	if actQuery == "" {
		return Result{}, errors.New("action is required")
	}

	extRec, extSpec, err := d.resolveExtensionRecord(ctx, extQuery)
	if err != nil {
		return Result{}, err
	}
	if !extSpec.Enabled {
		return Result{}, fmt.Errorf("extension %q is disabled", extSpec.Title)
	}

	binExec := cmp.Or(strings.TrimSpace(extSpec.Path), strings.TrimSpace(extSpec.Binary))
	if binExec == "" {
		return Result{}, fmt.Errorf("extension %q has no binary or path configured", extSpec.ID)
	}

	var matchedAction *domain.ExtensionActionSpec
	for i := range extSpec.Actions {
		a := extSpec.Actions[i]
		if strings.EqualFold(a.ID, actQuery) || strings.EqualFold(a.Verb, actQuery) || strings.EqualFold(a.Name, actQuery) {
			matchedAction = &extSpec.Actions[i]
			break
		}
	}

	callArgs := jsonMapArg(args, "args")
	execAction := actQuery
	defaultMode := domain.CLIActionOutputCapture
	if matchedAction != nil {
		execAction = cmp.Or(strings.TrimSpace(matchedAction.Verb), strings.TrimSpace(matchedAction.Name), matchedAction.ID)
		defaultMode = domain.NormalizeCLIActionOutputMode(matchedAction.OutputMode)
		if err := validateExtensionActionArgs(matchedAction.Params, callArgs); err != nil {
			return Result{}, err
		}
	}

	rawMode := strings.TrimSpace(strArg(args, "outputMode"))
	if rawMode == "" {
		rawMode = defaultMode
	}
	outputMode, err := domain.ValidateCLIActionOutputMode(rawMode)
	if err != nil {
		return Result{}, err
	}

	taskID := strings.TrimSpace(strArg(args, "taskId"))
	projectID := strings.TrimSpace(strArg(args, "projectId"))
	cwd, cwdSource := ResolveContextualCWD(ctx, d.store, d.mux, strArg(args, "cwd"), "", taskID, projectID)

	argsJSONBytes, err := json.Marshal(callArgs)
	if err != nil {
		return Result{}, fmt.Errorf("encode extension args: %w", err)
	}
	argsJSON := string(argsJSONBytes)

	if outputMode == domain.CLIActionOutputInteractive {
		cmdLine := fmt.Sprintf("%s %s %s", shellQuoteSingle(binExec), shellQuoteSingle(execAction), shellQuoteSingle(argsJSON))
		parentRefs := []domain.Ref{extRec.Ref()}
		if taskID != "" {
			parentRefs = append(parentRefs, domain.Ref{Kind: "task", ID: taskID})
		}
		projIDs := d.resolveInheritedProjects(ctx, parseStringListArg(projectID), parentRefs...)
		primaryProj := ""
		if len(projIDs) > 0 {
			primaryProj = projIDs[0]
		}
		title := fmt.Sprintf("%s %s", extSpec.Binary, execAction)
		return d.runShellInteractive(ctx, actionID, cmdLine, title, cwd, cwdSource, "", taskID, "", primaryProj, projIDs)
	}

	timeout := resolveExtensionTimeout(args, 0)
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	execRes, err := runExtensionExec(runCtx, ExtensionExecRequest{
		Binary: binExec,
		Args:   []string{execAction, argsJSON},
		Cwd:    cwd,
		Stdin:  argsJSON,
		Env: map[string]string{
			"BRIGHT_EXTENSION_ID":     extSpec.ID,
			"BRIGHT_EXTENSION_ACTION": execAction,
			"BRIGHT_EXTENSION_ARGS":   argsJSON,
		},
	})
	if err != nil {
		return Result{}, err
	}

	parsedJSON, hasJSON := tryParseJSON(execRes.Stdout)
	data := map[string]any{
		"extensionId": extSpec.ID,
		"binary":      extSpec.Binary,
		"action":      execAction,
		"args":        callArgs,
		"stdout":      execRes.Stdout,
		"stderr":      execRes.Stderr,
		"exitCode":    execRes.ExitCode,
		"durationMs":  execRes.Duration.Milliseconds(),
		"cwd":         cwd,
		"cwdSource":   cwdSource,
		"outputMode":  outputMode,
	}
	if hasJSON {
		data["json"] = parsedJSON
	}

	if outputMode == domain.CLIActionOutputSnippet {
		snippetRec, serr := d.saveActionSnippet(ctx,
			fmt.Sprintf("%s %s", extSpec.Binary, execAction),
			fmt.Sprintf("%s %s %s", binExec, execAction, argsJSON),
			execRes, cwd, cwdSource, extRec.Ref(), taskID, projectID,
		)
		if serr != nil {
			return Result{}, serr
		}
		data["snippet"] = snippetRec
		data["snippetId"] = snippetRec.ID
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("Ran %s.%s (exit %d) -> %s", extSpec.Name, execAction, execRes.ExitCode, snippetRec.Ref()),
			Data:     data,
			Meta: map[string]any{
				"extensionId": extSpec.ID,
				"action":      execAction,
				"outputMode":  outputMode,
				"exitCode":    execRes.ExitCode,
				"snippetId":   snippetRec.ID,
			},
		}, nil
	}

	if execRes.ExitCode != 0 {
		detail := strings.TrimSpace(cmp.Or(execRes.Stderr, execRes.Stdout))
		return Result{ActionID: actionID, Data: data}, fmt.Errorf("extension %s action %q exited with status %d: %s", extSpec.Binary, execAction, execRes.ExitCode, detail)
	}

	return Result{
		ActionID: actionID,
		Message:  fmt.Sprintf("Ran %s %s (exit 0, %dms)", extSpec.Binary, execAction, execRes.Duration.Milliseconds()),
		Data:     data,
		Meta: map[string]any{
			"extensionId": extSpec.ID,
			"action":      execAction,
			"outputMode":  outputMode,
			"exitCode":    execRes.ExitCode,
			"hasJson":     hasJSON,
		},
	}, nil
}

func (d *Dispatcher) handleCLIActionRun(ctx context.Context, args map[string]any) (Result, error) {
	const actionID = "cli_action.run"
	if !d.ExtensionsEnabled(ctx) {
		return Result{}, errors.New("CLI extensions are disabled (setting:extensions.enabled=false)")
	}
	idQuery := strings.TrimSpace(cmp.Or(strArg(args, "id"), strArg(args, "actionId")))
	if idQuery == "" {
		return Result{}, errors.New("cli_action id is required")
	}

	rec, spec, err := d.resolveCLIActionRecord(ctx, idQuery)
	if err != nil {
		return Result{}, err
	}
	if !spec.Enabled {
		return Result{}, fmt.Errorf("cli_action %q is disabled", spec.Title)
	}

	callArgs := jsonMapArg(args, "args")
	expandedCmd, err := domain.ExpandCLIActionCommand(spec.Command, spec.Params, callArgs)
	if err != nil {
		return Result{}, err
	}

	rawMode := strings.TrimSpace(strArg(args, "outputMode"))
	if rawMode == "" {
		rawMode = spec.OutputMode
	}
	outputMode, err := domain.ValidateCLIActionOutputMode(rawMode)
	if err != nil {
		return Result{}, err
	}

	explicitCWD := cmp.Or(strings.TrimSpace(strArg(args, "cwd")), strings.TrimSpace(spec.Cwd))
	paneID := strings.TrimSpace(strArg(args, "paneId"))
	taskID := strings.TrimSpace(strArg(args, "taskId"))
	projectID := strings.TrimSpace(strArg(args, "projectId"))
	cwd, cwdSource := ResolveContextualCWD(ctx, d.store, d.mux, explicitCWD, paneID, taskID, projectID)

	if outputMode == domain.CLIActionOutputInteractive {
		parentRefs := []domain.Ref{rec.Ref()}
		if taskID != "" {
			parentRefs = append(parentRefs, domain.Ref{Kind: "task", ID: taskID})
		}
		if paneID != "" {
			parentRefs = append(parentRefs, domain.Ref{Kind: "pane", ID: paneID})
		}
		projIDs := d.resolveInheritedProjects(ctx, parseStringListArg(projectID), parentRefs...)
		primaryProj := ""
		if len(projIDs) > 0 {
			primaryProj = projIDs[0]
		}
		res, ierr := d.runShellInteractive(ctx, actionID, expandedCmd, spec.Title, cwd, cwdSource, paneID, taskID, "", primaryProj, projIDs)
		if ierr != nil {
			return Result{}, ierr
		}
		if res.Meta == nil {
			res.Meta = map[string]any{}
		}
		res.Meta["cliActionId"] = rec.ID
		res.Meta["actionId"] = spec.ActionID
		res.Meta["expandedCommand"] = expandedCmd
		res.Meta["outputMode"] = domain.CLIActionOutputInteractive
		return res, nil
	}

	timeout := resolveExtensionTimeout(args, spec.TimeoutSeconds)
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	execRes, err := runExtensionExec(runCtx, ExtensionExecRequest{
		Command: expandedCmd,
		Cwd:     cwd,
		Env: map[string]string{
			"BRIGHT_CLI_ACTION_ID": spec.ActionID,
		},
	})
	if err != nil {
		return Result{}, err
	}

	parsedJSON, hasJSON := tryParseJSON(execRes.Stdout)
	data := map[string]any{
		"id":              rec.ID,
		"actionId":        spec.ActionID,
		"title":           spec.Title,
		"command":         spec.Command,
		"expandedCommand": expandedCmd,
		"stdout":          execRes.Stdout,
		"stderr":          execRes.Stderr,
		"exitCode":        execRes.ExitCode,
		"durationMs":      execRes.Duration.Milliseconds(),
		"cwd":             cwd,
		"cwdSource":       cwdSource,
		"outputMode":      outputMode,
	}
	if hasJSON {
		data["json"] = parsedJSON
	}

	if outputMode == domain.CLIActionOutputSnippet {
		snippetRec, serr := d.saveActionSnippet(ctx,
			spec.Title, expandedCmd, execRes, cwd, cwdSource, rec.Ref(), taskID, projectID,
		)
		if serr != nil {
			return Result{}, serr
		}
		data["snippet"] = snippetRec
		data["snippetId"] = snippetRec.ID
		return Result{
			ActionID: actionID,
			Message:  fmt.Sprintf("Ran %s (exit %d) -> %s", spec.Title, execRes.ExitCode, snippetRec.Ref()),
			Data:     data,
			Meta: map[string]any{
				"cliActionId":     rec.ID,
				"actionId":        spec.ActionID,
				"outputMode":      outputMode,
				"exitCode":        execRes.ExitCode,
				"snippetId":       snippetRec.ID,
				"expandedCommand": expandedCmd,
			},
		}, nil
	}

	if execRes.ExitCode != 0 {
		detail := strings.TrimSpace(cmp.Or(execRes.Stderr, execRes.Stdout))
		return Result{ActionID: actionID, Data: data}, fmt.Errorf("cli_action %q exited with status %d: %s", spec.ActionID, execRes.ExitCode, detail)
	}

	return Result{
		ActionID: actionID,
		Message:  fmt.Sprintf("Ran %s (exit 0, %dms)", spec.Title, execRes.Duration.Milliseconds()),
		Data:     data,
		Meta: map[string]any{
			"cliActionId":     rec.ID,
			"actionId":        spec.ActionID,
			"outputMode":      outputMode,
			"exitCode":        execRes.ExitCode,
			"expandedCommand": expandedCmd,
			"hasJson":         hasJSON,
		},
	}, nil
}

func (d *Dispatcher) saveActionSnippet(
	ctx context.Context,
	title, command string,
	execRes ExtensionExecResult,
	cwd, cwdSource string,
	sourceRef domain.Ref,
	taskID, projectID string,
) (domain.Record, error) {
	if d.store == nil {
		return domain.Record{}, errors.New("store is required for snippet outputMode")
	}
	output := execRes.Stdout
	if strings.TrimSpace(execRes.Stderr) != "" {
		if output != "" && !strings.HasSuffix(output, "\n") {
			output += "\n"
		}
		output += execRes.Stderr
	}
	props := map[string]any{
		"title":      cmp.Or(strings.TrimSpace(title), "$ "+command),
		"language":   "shell",
		"body":       output,
		"code":       output,
		"command":    command,
		"cwd":        cwd,
		"cwdSource":  cwdSource,
		"exitCode":   execRes.ExitCode,
		"durationMs": execRes.Duration.Milliseconds(),
		"outputMode": domain.CLIActionOutputSnippet,
		"sourceRef":  sourceRef.String(),
	}
	if taskID != "" {
		props["taskId"] = taskID
	}
	parentRefs := []domain.Ref{sourceRef}
	if taskID != "" {
		parentRefs = append(parentRefs, domain.Ref{Kind: "task", ID: taskID})
	}
	projIDs := d.resolveInheritedProjects(ctx, parseStringListArg(projectID), parentRefs...)
	if len(projIDs) > 0 {
		props["projectId"] = projIDs[0]
	}

	snippetRec, err := d.store.Create(ctx, "snippet", "", props)
	if err != nil {
		return domain.Record{}, err
	}
	if !sourceRef.IsZero() {
		_, _ = d.store.Relate(ctx, snippetRec.Ref(), "output_of", sourceRef, nil)
	}
	if taskID != "" {
		_, _ = d.store.Relate(ctx, domain.Ref{Kind: "task", ID: taskID}, EdgeHasArtifact, snippetRec.Ref(), nil)
	}
	d.applyInheritedProjects(ctx, snippetRec, projIDs, parentRefs...)
	if fresh, ferr := d.store.Get(ctx, snippetRec.Ref()); ferr == nil {
		snippetRec = fresh
	}
	return snippetRec, nil
}

func (d *Dispatcher) resolveExtensionRecord(ctx context.Context, query string) (domain.Record, domain.ExtensionSpec, error) {
	if d.store == nil {
		return domain.Record{}, domain.ExtensionSpec{}, errors.New("store not configured")
	}
	for _, candidateID := range []string{query, domain.ExtensionRecordID(query)} {
		if rec, err := d.store.Get(ctx, domain.Ref{Kind: "extension", ID: candidateID}); err == nil {
			return rec, domain.ParseExtension(rec), nil
		}
	}
	recs, err := d.store.List(ctx, domain.Query{Kind: "extension"})
	if err != nil {
		return domain.Record{}, domain.ExtensionSpec{}, err
	}
	for _, rec := range recs {
		spec := domain.ParseExtension(rec)
		if strings.EqualFold(spec.ID, query) ||
			strings.EqualFold(spec.Name, query) ||
			strings.EqualFold(spec.Binary, query) ||
			strings.EqualFold(spec.Title, query) {
			return rec, spec, nil
		}
	}
	return domain.Record{}, domain.ExtensionSpec{}, fmt.Errorf("extension %q not found", query)
}

func (d *Dispatcher) resolveCLIActionRecord(ctx context.Context, query string) (domain.Record, domain.CLIActionSpec, error) {
	if d.store == nil {
		return domain.Record{}, domain.CLIActionSpec{}, errors.New("store not configured")
	}
	for _, candidateID := range []string{query, domain.CLIActionRecordID(query)} {
		if rec, err := d.store.Get(ctx, domain.Ref{Kind: "cli_action", ID: candidateID}); err == nil {
			return rec, domain.ParseCLIAction(rec), nil
		}
	}
	recs, err := d.store.List(ctx, domain.Query{Kind: "cli_action"})
	if err != nil {
		return domain.Record{}, domain.CLIActionSpec{}, err
	}
	for _, rec := range recs {
		spec := domain.ParseCLIAction(rec)
		if strings.EqualFold(spec.ID, query) ||
			strings.EqualFold(spec.ActionID, query) ||
			strings.EqualFold(spec.Title, query) {
			return rec, spec, nil
		}
	}
	return domain.Record{}, domain.CLIActionSpec{}, fmt.Errorf("cli_action %q not found", query)
}

func validateExtensionActionArgs(params []catalog.ParamSpec, callArgs map[string]any) error {
	for _, p := range params {
		name := strings.TrimSpace(p.Name)
		if name == "" {
			continue
		}
		val, exists := callArgs[name]
		if (!exists || val == nil || strings.TrimSpace(domain.FormatValue(val)) == "") && p.Default != nil {
			callArgs[name] = p.Default
			val = p.Default
			exists = true
		}
		strVal := strings.TrimSpace(domain.FormatValue(val))
		if p.Required && (!exists || strVal == "") {
			return fmt.Errorf("missing required parameter %q", name)
		}
		if len(p.Enum) > 0 && strVal != "" && !slices.Contains(p.Enum, strVal) {
			return fmt.Errorf("invalid value %q for parameter %q (expected one of: %s)", strVal, name, strings.Join(p.Enum, ", "))
		}
	}
	return nil
}

func parsePathDirsArg(raw any) []string {
	if raw == nil {
		return nil
	}
	switch t := raw.(type) {
	case []string:
		return slices.Clone(t)
	case []any:
		out := make([]string, 0, len(t))
		for _, item := range t {
			if s := strings.TrimSpace(domain.FormatValue(item)); s != "" {
				out = append(out, s)
			}
		}
		return out
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return nil
		}
		return filepath.SplitList(s)
	default:
		return filepath.SplitList(strings.TrimSpace(domain.FormatValue(raw)))
	}
}

func resolveExtensionTimeout(args map[string]any, specDefaultSec int) time.Duration {
	if sec := intArg(args, "timeoutSeconds"); sec > 0 {
		return time.Duration(sec) * time.Second
	}
	if sec := intArg(args, "timeout"); sec > 0 {
		return time.Duration(sec) * time.Second
	}
	if specDefaultSec > 0 {
		return time.Duration(specDefaultSec) * time.Second
	}
	return defaultExtensionExecTimeout
}

func tryParseJSON(raw string) (any, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, false
	}
	if !strings.HasPrefix(trimmed, "{") && !strings.HasPrefix(trimmed, "[") {
		return nil, false
	}
	var out any
	if err := json.Unmarshal([]byte(trimmed), &out); err != nil {
		return nil, false
	}
	return out, true
}

func shellQuoteSingle(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}
