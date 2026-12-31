// Package tailorsched implements tailored schedule.* and harness.* catalog actions.
package tailorsched

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/dispatch/tailorkit"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/providerusage"
)

// ActionIDs returns every catalog action ID handled by tailorsched.
func ActionIDs() []string {
	return []string{
		"schedule.last_runs", "schedule.pause_all",
		"harness.add_custom", "harness.fetch_usage", "harness.update_cli", "harness.health_check",
	}
}

// Run executes one tailored schedule.* or harness.* action.
func Run(ctx context.Context, env tailorkit.Env, actionID string, args map[string]any) (tailorkit.Outcome, error) {
	if env.Store == nil {
		return tailorkit.Outcome{}, fmt.Errorf("%s: store is nil", actionID)
	}
	switch actionID {
	case "schedule.last_runs":
		return runScheduleLastRuns(ctx, env, args)
	case "schedule.pause_all":
		return runSchedulePauseAll(ctx, env, args)
	case "harness.add_custom":
		return runHarnessAddCustom(ctx, env, args)
	case "harness.fetch_usage":
		return runHarnessFetchUsage(ctx, env, args)
	case "harness.update_cli":
		return runHarnessUpdateCLI(ctx, env, args)
	case "harness.health_check":
		return runHarnessHealthCheck(ctx, env, args)
	default:
		return tailorkit.Outcome{}, fmt.Errorf("unknown schedule/harness tailor action %q", actionID)
	}
}

func runScheduleLastRuns(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("schedule.last_runs", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	sched, err := env.Store.Get(ctx, domain.Ref{Kind: "schedule", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	limit := max(1, tailorkit.IntArg(args, "limit", 20))
	hist, err := env.Store.RecordHistory(ctx, sched.Ref(), limit*3)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	cells := [][]string{{"TIME", "RUN_COUNT", "STATUS", "SUMMARY"}}
	var runs []map[string]any
	for _, cs := range hist {
		if len(runs) >= limit {
			break
		}
		var runCount, lastStatus string
		relevant := false
		for _, fc := range cs.Changes {
			switch fc.Field {
			case "runCount":
				runCount, relevant = domain.FormatValue(fc.After), true
			case "lastStatus":
				lastStatus, relevant = domain.FormatValue(fc.After), true
			}
		}
		if !relevant {
			continue
		}
		ts := cs.Timestamp.UTC().Format(time.RFC3339)
		runs = append(runs, map[string]any{"at": ts, "runCount": runCount, "status": lastStatus, "summary": cs.Summary})
		cells = append(cells, []string{ts, cmp.Or(runCount, "-"), cmp.Or(lastStatus, "-"), cs.Summary})
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("%d recorded run(s) for schedule %s (total runCount=%d)", len(runs), sched.Title(), sched.IntProp("runCount")),
		Data: tailorkit.Listing{
			Fields: map[string]any{"scheduleId": id, "runCount": sched.IntProp("runCount"), "lastStatus": sched.StringProp("lastStatus"), "runs": runs},
			Cells:  cells,
		},
	}, nil
}

func runSchedulePauseAll(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	dryRun := tailorkit.BoolArg(args, "dryRun", false)
	list, err := env.Store.List(ctx, domain.Query{Kind: "schedule", Limit: 500})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	var paused []string
	for _, sc := range list {
		if sc.BoolProp("archived") || !sc.BoolProp("enabled") {
			continue
		}
		if !dryRun {
			if _, err := env.Store.SetProperty(ctx, sc.Ref(), "enabled", false); err != nil {
				return tailorkit.Outcome{}, err
			}
		}
		paused = append(paused, sc.ID)
	}
	verb := "Paused"
	if dryRun {
		verb = "Would pause"
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("%s %d active schedule(s)", verb, len(paused)),
		Done:    map[string]any{"pausedCount": len(paused), "pausedIds": paused, "dryRun": dryRun},
	}, nil
}

func runHarnessAddCustom(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("harness.add_custom", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	bin, err := tailorkit.ReqArg("harness.add_custom", args, "binary")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	interactive := tailorkit.StrArg(args, "interactiveArgs")
	if modelArgs := tailorkit.StrArg(args, "modelArgs"); modelArgs != "" && !strings.Contains(interactive, modelArgs) {
		interactive = strings.TrimSpace(interactive + " " + modelArgs)
	}
	props := map[string]any{
		"title":             cmp.Or(tailorkit.StrArg(args, "title"), id),
		"binary":            bin,
		"model":             tailorkit.StrArg(args, "model"),
		"interactiveArgs":   interactive,
		"batchArgs":         tailorkit.StrArg(args, "batchArgs"),
		"keepsTypingAtWork": tailorkit.BoolArg(args, "keepsTypingAtWork", false),
	}
	if modelArgs := tailorkit.StrArg(args, "modelArgs"); modelArgs != "" {
		props["modelArgs"] = modelArgs
	}
	rec, err := env.Store.Upsert(ctx, "harness", id, props)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Saved custom harness %s (%s)", rec.ID, bin),
		Done:    rec,
	}, nil
}

func harnessProvider(rec domain.Record) string {
	for _, s := range []string{strings.ToLower(rec.ID), strings.ToLower(rec.StringProp("binary"))} {
		switch {
		case strings.Contains(s, "claude"):
			return "anthropic"
		case strings.Contains(s, "codex") || strings.Contains(s, "openai"):
			return "openai"
		case strings.Contains(s, "gemini") || strings.Contains(s, "antigravity") || strings.Contains(s, "agy"):
			return "google"
		}
	}
	return ""
}

func runHarnessFetchUsage(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("harness.fetch_usage", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	rec, err := env.Store.Get(ctx, domain.Ref{Kind: "harness", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	prov := providerusage.NormalizeProvider(harnessProvider(rec))
	if prov != "" && providerusage.IsKnownProvider(prov) {
		res, err := env.Execute(ctx, "usage.refresh", map[string]any{"provider": prov})
		return tailorkit.Outcome{Message: res.Message, Done: res.Done, Data: res.Done}, err
	}
	res, err := env.Execute(ctx, "usage.summary", map[string]any{})
	return tailorkit.Outcome{Message: res.Message, Data: res.Data}, err
}

func runHarnessUpdateCLI(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("harness.update_cli", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	rec, err := env.Store.Get(ctx, domain.Ref{Kind: "harness", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	cmdText := tailorkit.StrArg(args, "command")
	if cmdText == "" {
		switch strings.ToLower(rec.ID) {
		case "claude":
			cmdText = "claude update"
		case "codex":
			cmdText = "npm install -g @openai/codex@latest"
		case "omp":
			cmdText = "npm install -g @oh-my-pi/pi-coding-agent@latest"
		case "pi":
			cmdText = "npm install -g @mariozechner/pi-coding-agent@latest"
		case "antigravity", "agy":
			cmdText = "brew upgrade antigravity"
		default:
			cmdText = cmp.Or(rec.StringProp("binary"), rec.ID) + " --version"
		}
	}
	if tailorkit.BoolArg(args, "dryRun", false) {
		return tailorkit.Outcome{
			Message: fmt.Sprintf("Update command for %s: %s", rec.Title(), cmdText),
			Done:    map[string]any{"harnessId": id, "command": cmdText, "dryRun": true},
		}, nil
	}
	res, err := env.Execute(ctx, "pane.run_shell", map[string]any{"title": "Update " + rec.Title(), "command": cmdText})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	return tailorkit.Outcome{
		Message:  fmt.Sprintf("Started update for %s: %s", rec.Title(), cmdText),
		Done:     map[string]any{"harnessId": id, "command": cmdText, "pane": res.Done},
		UIEffect: "focus_agents",
	}, nil
}

func probeHarnessVersion(ctx context.Context, env tailorkit.Env, harnessID, resolved string) string {
	if err := env.Store.MayStart(ctx, domain.ProgramStart{Harness: harnessID, Binary: resolved, Args: []string{"--version"}}); err != nil {
		return ""
	}
	vCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(vCtx, resolved, "--version").CombinedOutput()
	if err != nil {
		return ""
	}
	return tailorkit.CompactPreview(string(out), 80)
}

func runHarnessHealthCheck(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("harness.health_check", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	rec, err := env.Store.Get(ctx, domain.Ref{Kind: "harness", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	bin := cmp.Or(strings.TrimSpace(rec.StringProp("binary")), rec.ID)
	resolved, lookErr := exec.LookPath(bin)
	installed := lookErr == nil
	version := ""
	if installed && domain.Env("NO_EXEC") != "1" {
		version = probeHarnessVersion(ctx, env, rec.ID, resolved)
	}
	home, _ := os.UserHomeDir()
	authStatus := "unknown"
	switch harnessProvider(rec) {
	case "anthropic":
		if os.Getenv("ANTHROPIC_API_KEY") != "" {
			authStatus = "env:ANTHROPIC_API_KEY"
		} else if _, err := os.Stat(filepath.Join(home, ".claude")); err == nil {
			authStatus = "config:~/.claude"
		} else {
			authStatus = "missing"
		}
	case "openai":
		if os.Getenv("OPENAI_API_KEY") != "" {
			authStatus = "env:OPENAI_API_KEY"
		} else if _, err := os.Stat(filepath.Join(home, ".codex")); err == nil {
			authStatus = "config:~/.codex"
		} else {
			authStatus = "missing"
		}
	case "google":
		if os.Getenv("GEMINI_API_KEY") != "" {
			authStatus = "env:GEMINI_API_KEY"
		} else if _, err := os.Stat(filepath.Join(home, ".gemini")); err == nil {
			authStatus = "config:~/.gemini"
		} else {
			authStatus = "missing"
		}
	}
	state := "healthy"
	if !installed {
		state = "missing_binary"
	} else if authStatus == "missing" {
		state = "unauthenticated"
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Harness %s: %s (bin=%s auth=%s)", rec.Title(), state, cmp.Or(resolved, bin+" [not found]"), authStatus),
		Data: map[string]any{
			"harnessId": id, "binary": bin, "resolvedPath": resolved,
			"installed": installed, "version": version, "auth": authStatus, "status": state,
		},
	}, nil
}
