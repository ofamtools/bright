package dispatch

import (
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

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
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

func extensionErrorSpec(binary, path, nowStr, errMsg string) domain.ExtensionSpec {
	extName := domain.ExtensionNameFromBinary(binary)
	return domain.ExtensionSpec{
		ID: domain.ExtensionRecordID(extName), Name: extName, Title: binary, Binary: binary, Path: path,
		Enabled: false, Status: domain.ExtensionStatusError, LastDiscoveredAt: nowStr, LastError: errMsg,
	}
}

// DiscoverPATHExtensions scans pathDirs (defaults to filepath.SplitList(os.Getenv("PATH")))
// for executable `bright-*` binaries, invokes `<bin> catalog` with a 2s timeout per binary,
// and parses the returned JSON action catalog into normalized ExtensionSpec + CLIActionSpec values.
func DiscoverPATHExtensions(ctx context.Context, pathDirs []string, runner ExtensionExecRunner) (ExtensionDiscoveryReport, error) {
	return discoverPATHExtensionsWithTimeout(ctx, pathDirs, runner, defaultExtensionDiscoveryTimeout)
}

func discoverPATHExtensionsWithTimeout(ctx context.Context, pathDirs []string, runner ExtensionExecRunner, perExtTimeout time.Duration, extraBins ...string) (ExtensionDiscoveryReport, error) {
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
		Extensions: []domain.ExtensionSpec{}, CLIActions: []domain.CLIActionSpec{},
		ScannedDirs: []string{}, DiscoveredAt: nowStr,
	}
	activeRunner := runner
	if activeRunner == nil {
		activeRunner = currentExtensionExecRunner()
	}
	skipRealExec := activeRunner == nil && domain.Env("NO_EXEC") == "1"
	report.SkippedExec = skipRealExec

	seenDirs, seenBins := map[string]bool{}, map[string]bool{}
	type candidate struct{ binary, path string }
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
			isPrefixed := (strings.HasPrefix(name, domain.ExtensionBinaryPrefix) && len(name) > len(domain.ExtensionBinaryPrefix)) ||
				(strings.HasPrefix(name, "o-") && len(name) > 2)
			if !isPrefixed || seenBins[name] {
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
	for _, rawBin := range extraBins {
		if resolved, binName := resolveExtraExtensionBinary(rawBin, pathDirs); resolved != "" && !seenBins[binName] {
			seenBins[binName] = true
			candidates = append(candidates, candidate{binary: binName, path: resolved})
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
		execRes, execErr := activeRunner(extCtx, ExtensionExecRequest{Binary: cand.path, Args: []string{"catalog"}})
		cancel()

		if execErr != nil || execRes.ExitCode != 0 {
			errMsg := fmt.Sprintf("exit %d", execRes.ExitCode)
			if execErr != nil {
				errMsg = execErr.Error()
			} else if detail := strings.TrimSpace(cmp.Or(execRes.Stderr, execRes.Stdout)); detail != "" {
				errMsg = fmt.Sprintf("exit %d: %s", execRes.ExitCode, detail)
			}
			report.Errors = append(report.Errors, fmt.Sprintf("%s: %s", cand.binary, errMsg))
			report.Extensions = append(report.Extensions, extensionErrorSpec(cand.binary, cand.path, nowStr, errMsg))
			continue
		}
		extSpec, parseErr := domain.ParseExtensionCatalogJSON(cand.binary, cand.path, []byte(execRes.Stdout))
		if parseErr != nil {
			report.Errors = append(report.Errors, fmt.Sprintf("%s: %v", cand.binary, parseErr))
			report.Extensions = append(report.Extensions, extensionErrorSpec(cand.binary, cand.path, nowStr, parseErr.Error()))
			continue
		}
		extSpec.LastDiscoveredAt = nowStr
		report.Extensions = append(report.Extensions, extSpec)
		for _, act := range extSpec.Actions {
			report.CLIActions = append(report.CLIActions, act.ToCLIActionSpec(extSpec))
		}
	}
	slices.SortFunc(report.Extensions, func(a, b domain.ExtensionSpec) int { return cmp.Compare(a.ID, b.ID) })
	slices.SortFunc(report.CLIActions, func(a, b domain.CLIActionSpec) int { return cmp.Compare(a.ID, b.ID) })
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

// CLIActionSpecs returns catalog.ActionSpecs projected from all enabled, non-archived `cli_action` records.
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
		if as := spec.ToActionSpec(); as.ID != "" && !seen[as.ID] {
			seen[as.ID] = true
			out = append(out, as)
		}
	}
	slices.SortFunc(out, func(a, b catalog.ActionSpec) int { return cmp.Compare(a.ID, b.ID) })
	return out
}

// SyncDiscoveredExtensions scans pathDirs for bright-* binaries and upserts `extension` and `cli_action` records.
func (d *Dispatcher) SyncDiscoveredExtensions(ctx context.Context, pathDirs []string, runner ExtensionExecRunner, syncActions bool) (ExtensionDiscoveryReport, []domain.Record, []domain.Record, error) {
	return d.syncDiscoveredExtensionsWithTimeout(ctx, pathDirs, runner, syncActions, defaultExtensionDiscoveryTimeout)
}

func (d *Dispatcher) syncDiscoveredExtensionsWithTimeout(ctx context.Context, pathDirs []string, runner ExtensionExecRunner, syncActions bool, timeout time.Duration, extraBins ...string) (ExtensionDiscoveryReport, []domain.Record, []domain.Record, error) {
	if d.store != nil {
		if recs, err := d.store.List(ctx, domain.Query{Kind: "extension"}); err == nil {
			for _, r := range recs {
				extraBins = append(extraBins, cmp.Or(strings.TrimSpace(r.StringProp("path")), strings.TrimSpace(r.StringProp("binary"))))
			}
		}
	}
	report, err := discoverPATHExtensionsWithTimeout(ctx, pathDirs, runner, timeout, extraBins...)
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
		d.syncExtensionCatalogArtifacts(ctx, ext, saved.Ref())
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
				_, _ = d.store.Relate(ctx, domain.Ref{Kind: "extension", ID: act.ExtensionID}, edgeProvidesAction, saved.Ref(), nil)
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
	timeout := defaultExtensionDiscoveryTimeout
	if ms := intArg(args, "timeoutMs"); ms > 0 {
		timeout = time.Duration(ms) * time.Millisecond
	}
	report, extRecs, cliRecs, err := d.syncDiscoveredExtensionsWithTimeout(ctx, parsePathDirsArg(args["pathDirs"]), nil, boolArg(args, "syncActions", true), timeout, parseStringListArg(args["binaries"])...)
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
		ActionID: "extension.discover", Message: msg,
		Data: map[string]any{"report": report, "extensions": extRecs, "cliActions": cliRecs, "errors": report.Errors},
		Meta: map[string]any{"extensionCount": len(extRecs), "actionCount": len(cliRecs), "skippedExec": report.SkippedExec},
	}, nil
}

type extensionRunPlan struct {
	actionID, outputMode, cwd, cwdSource, paneID, taskID, projectID string
	title, snippetCmd, interactiveCmd, errPrefix                    string
	sourceRef                                                       domain.Ref
	execReq                                                         ExtensionExecRequest
	timeout                                                         time.Duration
	data                                                            map[string]any
	meta                                                            map[string]any
	snippetLabel                                                    string
	okMsgPrefix                                                     string
}

func (d *Dispatcher) executeExtensionPlan(ctx context.Context, p extensionRunPlan) (Result, error) {
	if p.outputMode == domain.CLIActionOutputInteractive {
		parentRefs := []domain.Ref{p.sourceRef}
		if p.taskID != "" {
			parentRefs = append(parentRefs, domain.Ref{Kind: "task", ID: p.taskID})
		}
		if p.paneID != "" {
			parentRefs = append(parentRefs, domain.Ref{Kind: "pane", ID: p.paneID})
		}
		projIDs := d.resolveInheritedProjects(ctx, parseStringListArg(p.projectID), parentRefs...)
		primaryProj := ""
		if len(projIDs) > 0 {
			primaryProj = projIDs[0]
		}
		res, err := d.runShellInteractive(ctx, p.actionID, p.interactiveCmd, p.title, p.cwd, p.cwdSource, p.paneID, p.taskID, "", primaryProj, projIDs)
		if err != nil {
			return Result{}, err
		}
		if len(p.meta) > 0 {
			if res.Meta == nil {
				res.Meta = map[string]any{}
			}
			for k, v := range p.meta {
				res.Meta[k] = v
			}
			res.Meta["outputMode"] = domain.CLIActionOutputInteractive
		}
		return res, nil
	}

	runCtx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	execRes, err := runExtensionExec(runCtx, p.execReq)
	if err != nil {
		return Result{}, err
	}
	parsedJSON, hasJSON := tryParseJSON(execRes.Stdout)
	p.data["stdout"], p.data["stderr"], p.data["exitCode"] = execRes.Stdout, execRes.Stderr, execRes.ExitCode
	p.data["durationMs"], p.data["cwd"], p.data["cwdSource"], p.data["outputMode"] = execRes.Duration.Milliseconds(), p.cwd, p.cwdSource, p.outputMode
	if hasJSON {
		p.data["json"] = parsedJSON
	}
	p.meta["outputMode"], p.meta["exitCode"] = p.outputMode, execRes.ExitCode

	if p.outputMode == domain.CLIActionOutputSnippet {
		snippetRec, serr := d.saveActionSnippet(ctx, p.title, p.snippetCmd, execRes, p.cwd, p.cwdSource, p.sourceRef, p.taskID, p.projectID)
		if serr != nil {
			return Result{}, serr
		}
		p.data["snippet"], p.data["snippetId"] = snippetRec, snippetRec.ID
		p.meta["snippetId"] = snippetRec.ID
		return Result{
			ActionID: p.actionID,
			Message:  fmt.Sprintf("Ran %s (exit %d) -> %s", p.snippetLabel, execRes.ExitCode, snippetRec.Ref()),
			Done:     p.data,
			Meta:     p.meta,
		}, nil
	}
	if execRes.ExitCode != 0 {
		detail := strings.TrimSpace(cmp.Or(execRes.Stderr, execRes.Stdout))
		return Result{ActionID: p.actionID, Data: p.data}, fmt.Errorf("%s exited with status %d: %s", p.errPrefix, execRes.ExitCode, detail)
	}
	p.meta["hasJson"] = hasJSON
	return printed(Result{
		ActionID: p.actionID,
		Message:  fmt.Sprintf("Ran %s (exit 0, %dms)", p.okMsgPrefix, execRes.Duration.Milliseconds()),
		Meta:     p.meta,
	}, p.data), nil
}

func (d *Dispatcher) handleExtensionRun(ctx context.Context, args map[string]any) (Result, error) {
	if !d.ExtensionsEnabled(ctx) {
		return Result{}, errors.New("CLI extensions are disabled (setting:extensions.enabled=false)")
	}
	extQuery, actQuery := strings.TrimSpace(strArg(args, "extension")), strings.TrimSpace(strArg(args, "action"))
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
	execAction, defaultMode := actQuery, domain.CLIActionOutputCapture
	if matchedAction != nil {
		execAction = cmp.Or(strings.TrimSpace(matchedAction.Verb), strings.TrimSpace(matchedAction.Name), matchedAction.ID)
		defaultMode = domain.NormalizeCLIActionOutputMode(matchedAction.OutputMode)
		if err := validateExtensionActionArgs(matchedAction.Params, callArgs); err != nil {
			return Result{}, err
		}
	}
	outputMode, err := domain.ValidateCLIActionOutputMode(cmp.Or(strings.TrimSpace(strArg(args, "outputMode")), defaultMode))
	if err != nil {
		return Result{}, err
	}
	taskID, projectID := strings.TrimSpace(strArg(args, "taskId")), strings.TrimSpace(strArg(args, "projectId"))
	cwd, cwdSource := ResolveContextualCWD(ctx, d.store, d.mux, strArg(args, "cwd"), "", taskID, projectID)
	argsJSONBytes, err := json.Marshal(callArgs)
	if err != nil {
		return Result{}, fmt.Errorf("encode extension args: %w", err)
	}
	argsJSON := string(argsJSONBytes)
	return d.executeExtensionPlan(ctx, extensionRunPlan{
		actionID: "extension.run", outputMode: outputMode, cwd: cwd, cwdSource: cwdSource,
		taskID: taskID, projectID: projectID, sourceRef: extRec.Ref(),
		title:          fmt.Sprintf("%s %s", extSpec.Binary, execAction),
		snippetCmd:     fmt.Sprintf("%s %s %s", binExec, execAction, argsJSON),
		interactiveCmd: fmt.Sprintf("%s %s %s", ShellQuote(binExec), ShellQuote(execAction), ShellQuote(argsJSON)),
		errPrefix:      fmt.Sprintf("extension %s action %q", extSpec.Binary, execAction),
		okMsgPrefix:    fmt.Sprintf("%s %s", extSpec.Binary, execAction),
		snippetLabel:   extSpec.Name + "." + execAction,
		timeout:        resolveTimeoutArg(args, 0),
		execReq: ExtensionExecRequest{
			Binary: binExec, Args: []string{execAction, argsJSON}, Cwd: cwd, Stdin: argsJSON,
			Env: map[string]string{"BRIGHT_EXTENSION_ID": extSpec.ID, "BRIGHT_EXTENSION_ACTION": execAction, "BRIGHT_EXTENSION_ARGS": argsJSON},
		},
		data: map[string]any{"extensionId": extSpec.ID, "binary": extSpec.Binary, "action": execAction, "args": callArgs},
		meta: map[string]any{"extensionId": extSpec.ID, "action": execAction},
	})
}

func (d *Dispatcher) handleCLIActionRun(ctx context.Context, args map[string]any) (Result, error) {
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
	expandedCmd, err := domain.ExpandCLIActionCommand(spec.Command, spec.Params, jsonMapArg(args, "args"))
	if err != nil {
		return Result{}, err
	}
	outputMode, err := domain.ValidateCLIActionOutputMode(cmp.Or(strings.TrimSpace(strArg(args, "outputMode")), spec.OutputMode))
	if err != nil {
		return Result{}, err
	}
	paneID, taskID, projectID := strings.TrimSpace(strArg(args, "paneId")), strings.TrimSpace(strArg(args, "taskId")), strings.TrimSpace(strArg(args, "projectId"))
	cwd, cwdSource := ResolveContextualCWD(ctx, d.store, d.mux, cmp.Or(strings.TrimSpace(strArg(args, "cwd")), strings.TrimSpace(spec.Cwd)), paneID, taskID, projectID)
	return d.executeExtensionPlan(ctx, extensionRunPlan{
		actionID: "cli_action.run", outputMode: outputMode, cwd: cwd, cwdSource: cwdSource,
		paneID: paneID, taskID: taskID, projectID: projectID, sourceRef: rec.Ref(),
		title: spec.Title, snippetCmd: expandedCmd, interactiveCmd: expandedCmd,
		errPrefix:    fmt.Sprintf("cli_action %q", spec.ActionID),
		okMsgPrefix:  spec.Title,
		snippetLabel: spec.Title,
		timeout:      resolveTimeoutArg(args, spec.TimeoutSeconds),
		execReq:      ExtensionExecRequest{Command: expandedCmd, Cwd: cwd, Env: map[string]string{"BRIGHT_CLI_ACTION_ID": spec.ActionID}},
		data:         map[string]any{"id": rec.ID, "actionId": spec.ActionID, "title": spec.Title, "command": spec.Command, "expandedCommand": expandedCmd},
		meta:         map[string]any{"cliActionId": rec.ID, "actionId": spec.ActionID, "expandedCommand": expandedCmd},
	})
}

func (d *Dispatcher) saveActionSnippet(ctx context.Context, title, command string, execRes ExtensionExecResult, cwd, cwdSource string, sourceRef domain.Ref, taskID, projectID string) (domain.Record, error) {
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
		"title": cmp.Or(strings.TrimSpace(title), "$ "+command), "language": "shell",
		"body": output, "code": output, "command": command, "cwd": cwd, "cwdSource": cwdSource,
		"exitCode": execRes.ExitCode, "durationMs": execRes.Duration.Milliseconds(),
		"outputMode": domain.CLIActionOutputSnippet, "sourceRef": sourceRef.String(),
	}
	parentRefs := []domain.Ref{sourceRef}
	if taskID != "" {
		props["taskId"] = taskID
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

func (d *Dispatcher) resolveRecordByKeys(ctx context.Context, kind, query, slugID string, match func(domain.Record) bool) (domain.Record, error) {
	if d.store == nil {
		return domain.Record{}, errors.New("store not configured")
	}
	for _, cand := range []string{query, slugID} {
		if rec, err := d.store.Get(ctx, domain.Ref{Kind: kind, ID: cand}); err == nil {
			return rec, nil
		}
	}
	recs, err := d.store.List(ctx, domain.Query{Kind: kind})
	if err != nil {
		return domain.Record{}, err
	}
	for _, rec := range recs {
		if match(rec) {
			return rec, nil
		}
	}
	return domain.Record{}, fmt.Errorf("%s %q not found", kind, query)
}

func (d *Dispatcher) resolveExtensionRecord(ctx context.Context, query string) (domain.Record, domain.ExtensionSpec, error) {
	rec, err := d.resolveRecordByKeys(ctx, "extension", query, domain.ExtensionRecordID(query), func(r domain.Record) bool {
		s := domain.ParseExtension(r)
		return strings.EqualFold(s.ID, query) || strings.EqualFold(s.Name, query) || strings.EqualFold(s.Binary, query) || strings.EqualFold(s.Title, query)
	})
	if err != nil {
		return domain.Record{}, domain.ExtensionSpec{}, err
	}
	return rec, domain.ParseExtension(rec), nil
}

func (d *Dispatcher) resolveCLIActionRecord(ctx context.Context, query string) (domain.Record, domain.CLIActionSpec, error) {
	rec, err := d.resolveRecordByKeys(ctx, "cli_action", query, domain.CLIActionRecordID(query), func(r domain.Record) bool {
		s := domain.ParseCLIAction(r)
		return strings.EqualFold(s.ID, query) || strings.EqualFold(s.ActionID, query) || strings.EqualFold(s.Title, query)
	})
	if err != nil {
		return domain.Record{}, domain.CLIActionSpec{}, err
	}
	return rec, domain.ParseCLIAction(rec), nil
}

func validateExtensionActionArgs(params []catalog.ParamSpec, callArgs map[string]any) error {
	for _, p := range params {
		name := strings.TrimSpace(p.Name)
		if name == "" {
			continue
		}
		val, exists := callArgs[name]
		if (!exists || val == nil || strings.TrimSpace(domain.FormatValue(val)) == "") && p.Default != nil {
			callArgs[name], val, exists = p.Default, p.Default, true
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
	switch t := raw.(type) {
	case nil:
		return nil
	case []string:
		return slices.Clone(t)
	case []any:
		return parseStringListArg(t)
	case string:
		if s := strings.TrimSpace(t); s != "" {
			return filepath.SplitList(s)
		}
		return nil
	default:
		return filepath.SplitList(strings.TrimSpace(domain.FormatValue(raw)))
	}
}

func resolveTimeoutArg(args map[string]any, specDefaultSec int) time.Duration {
	if sec := cmp.Or(max(0, intArg(args, "timeoutSeconds")), max(0, intArg(args, "timeout")), max(0, specDefaultSec)); sec > 0 {
		return time.Duration(sec) * time.Second
	}
	return defaultExtensionExecTimeout
}

func tryParseJSON(raw string) (any, bool) {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "{") && !strings.HasPrefix(trimmed, "[") {
		return nil, false
	}
	var out any
	if err := json.Unmarshal([]byte(trimmed), &out); err != nil {
		return nil, false
	}
	return out, true
}

func resolveExtraExtensionBinary(raw string, pathDirs []string) (string, string) {
	isExec := func(p string) bool { i, e := os.Stat(p); return e == nil && !i.IsDir() && i.Mode()&0o111 != 0 }
	if raw = strings.TrimSpace(raw); raw == "" {
		return "", ""
	}
	if strings.ContainsRune(raw, filepath.Separator) && isExec(raw) {
		return raw, filepath.Base(raw)
	}
	for _, dir := range pathDirs {
		if cand := filepath.Join(strings.TrimSpace(dir), raw); isExec(cand) {
			return cand, raw
		}
	}
	if lp, err := exec.LookPath(raw); err == nil {
		return lp, filepath.Base(lp)
	}
	return "", ""
}

func (d *Dispatcher) syncExtensionCatalogArtifacts(ctx context.Context, ext domain.ExtensionSpec, extRef domain.Ref) {
	for _, pg := range ext.Pages {
		if saved, err := d.store.Upsert(ctx, "page", pg.ID, map[string]any{"title": pg.Title, "slug": pg.Slug, "pageKind": pg.PageKind, "binary": pg.Binary, "extensionId": ext.ID, "summary": pg.Summary, "command": pg.Command, "args": pg.Args}); err == nil {
			_, _ = d.store.Relate(ctx, extRef, edgeProvidesAction, saved.Ref(), nil)
		}
	}
	if len(ext.Bindings) > 0 {
		_, _ = d.store.Upsert(ctx, "mode", "minor.tool."+ext.Name, map[string]any{"title": ext.Title + " Mode", "enabled": ext.Enabled})
		for _, b := range ext.Bindings {
			if _, err := d.store.Get(ctx, domain.Ref{Kind: "binding", ID: b.ID}); err != nil {
				_, _ = d.store.Upsert(ctx, "binding", b.ID, map[string]any{"key": b.Key, "mode": b.Mode, "action": b.Action, "label": cmp.Or(b.Label, b.Action), "when": b.When, "enabled": ext.Enabled})
			}
		}
	}
	for _, n := range ext.Nouns {
		_, _ = d.store.Upsert(ctx, "noun", n.Kind, map[string]any{"title": n.Plural, "plural": n.Plural, "icon": cmp.Or(n.Icon, "◆"), "color": cmp.Or(n.Color, "cyan"), "description": n.Description, "minorMode": n.MinorMode, "columns": n.Columns, "properties": n.Properties})
	}
}
