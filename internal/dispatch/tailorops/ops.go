// Package tailorops implements tailored service.* and command.* catalog actions.
package tailorops

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"syscall"
	"time"

	"ofam.dev/mabuchii/internal/dispatch/tailorkit"
	"ofam.dev/mabuchii/internal/domain"
)

// ActionIDs returns every catalog action ID handled by tailorops.
func ActionIDs() []string {
	return []string{
		"service.check_alive", "service.output", "service.restart",
		"command.edit_and_run", "command.last_run", "command.run_save_output", "command.rerun_in_pane",
	}
}

// Run executes one tailored service.* or command.* action.
func Run(ctx context.Context, env tailorkit.Env, actionID string, args map[string]any) (tailorkit.Outcome, error) {
	if env.Store == nil {
		return tailorkit.Outcome{}, fmt.Errorf("%s: store is nil", actionID)
	}
	switch actionID {
	case "service.check_alive":
		return runServiceCheckAlive(ctx, env, args)
	case "service.output":
		return runServiceOutput(ctx, env, args)
	case "service.restart":
		return runServiceRestart(ctx, env, args)
	case "command.edit_and_run":
		return runCommandEditAndRun(ctx, env, args)
	case "command.last_run":
		return runCommandLastRun(ctx, env, args)
	case "command.run_save_output":
		return runCommandRunSaveOutput(ctx, env, args)
	case "command.rerun_in_pane":
		return runCommandRerunInPane(ctx, env, args)
	default:
		return tailorkit.Outcome{}, fmt.Errorf("unknown ops tailor action %q", actionID)
	}
}

func probeService(rec domain.Record, env tailorkit.Env) (alive bool, how string) {
	if pid := rec.IntProp("pid"); pid > 1 {
		if err := syscall.Kill(pid, 0); err == nil {
			return true, fmt.Sprintf("pid %d", pid)
		}
	}
	if port := rec.IntProp("port"); port > 0 && domain.Env("NO_EXEC") != "1" {
		if conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 250*time.Millisecond); err == nil {
			_ = conn.Close()
			return true, fmt.Sprintf("port :%d", port)
		}
	}
	if paneID := strings.TrimSpace(rec.StringProp("paneId")); paneID != "" && env.Mux != nil {
		if info, ok := env.Mux.Get(paneID); ok && info.Alive {
			return true, "pane " + paneID
		}
	}
	return false, "not reachable"
}

func runServiceCheckAlive(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	var svcs []domain.Record
	if id := tailorkit.StrArg(args, "id"); id != "" {
		rec, err := env.Store.Get(ctx, domain.Ref{Kind: "service", ID: id})
		if err != nil {
			return tailorkit.Outcome{}, err
		}
		svcs = []domain.Record{rec}
	} else {
		all, err := env.Store.List(ctx, domain.Query{Kind: "service", Limit: 500})
		if err != nil {
			return tailorkit.Outcome{}, err
		}
		for _, s := range all {
			if !s.BoolProp("archived") {
				svcs = append(svcs, s)
			}
		}
	}
	cells := [][]string{{"ID", "TITLE", "PID", "PORT", "STATUS", "CHECK"}}
	rows := make([]map[string]any, 0, len(svcs))
	runningCount := 0
	for _, svc := range svcs {
		alive, how := probeService(svc, env)
		status := "stopped"
		if alive {
			status = "running"
			runningCount++
		}
		if svc.StringProp("status") != status {
			_, _ = env.Store.SetProperty(ctx, svc.Ref(), "status", status)
		}
		rows = append(rows, map[string]any{
			"id": svc.ID, "title": svc.Title(), "pid": svc.IntProp("pid"),
			"port": svc.IntProp("port"), "status": status, "check": how,
		})
		cells = append(cells, []string{
			svc.ID, svc.Title(), fmt.Sprint(svc.IntProp("pid")),
			fmt.Sprint(svc.IntProp("port")), status, how,
		})
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Checked %d service(s): %d running, %d stopped", len(rows), runningCount, len(rows)-runningCount),
		Data: tailorkit.Listing{
			Fields: map[string]any{"checked": len(rows), "running": runningCount, "stopped": len(rows) - runningCount, "services": rows},
			Cells:  cells,
		},
	}, nil
}

func runServiceOutput(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("service.output", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	svc, err := env.Store.Get(ctx, domain.Ref{Kind: "service", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	lines := max(5, tailorkit.IntArg(args, "lines", 60))
	var out, source string
	if paneID := strings.TrimSpace(svc.StringProp("paneId")); paneID != "" && env.Mux != nil {
		if recent, err := env.Mux.RecentLines(paneID, lines); err == nil {
			if snap := strings.TrimSpace(strings.Join(recent, "\n")); snap != "" {
				out, source = snap, "pane:"+paneID
			}
		}
	}
	if out == "" {
		if logPath := domain.ResolveCwd(svc.StringProp("logPath")); logPath != "" {
			if raw, rerr := os.ReadFile(logPath); rerr == nil {
				all := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
				if len(all) > lines {
					all = all[len(all)-lines:]
				}
				out, source = strings.Join(all, "\n"), "file:"+logPath
			}
		}
	}
	if out == "" {
		out = cmp.Or(svc.StringProp("lastOutput"), svc.StringProp("summary"), "(no output captured)")
		source = "record"
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Output for %s (%d bytes from %s)", svc.Title(), len(out), source),
		Data:    map[string]any{"serviceId": id, "source": source, "output": out},
	}, nil
}

func runServiceRestart(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("service.restart", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	svc, err := env.Store.Get(ctx, domain.Ref{Kind: "service", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	cmdText := strings.TrimSpace(svc.StringProp("command"))
	if cmdText == "" {
		return tailorkit.Outcome{}, fmt.Errorf("service %q has no command configured to restart", svc.Title())
	}
	_, _ = env.Execute(ctx, "service.stop", map[string]any{"id": id})
	runArgs := map[string]any{"command": cmdText, "title": svc.Title()}
	for _, kv := range [][2]string{
		{"cwd", cmp.Or(tailorkit.StrArg(args, "cwd"), svc.StringProp("cwd"))},
		{"taskId", svc.StringProp("taskId")},
		{"projectId", svc.StringProp("projectId")},
	} {
		if kv[1] != "" {
			runArgs[kv[0]] = kv[1]
		}
	}
	res, err := env.Execute(ctx, "pane.run_shell", runArgs)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	patch := map[string]any{"status": "running"}
	if paneRec, ok := res.Done.(domain.Record); ok && paneRec.ID != "" {
		patch["paneId"] = paneRec.ID
		_, _ = env.Store.Relate(ctx, paneRec.Ref(), "runs_service", svc.Ref(), nil)
	}
	updated, err := env.Store.Patch(ctx, svc.Ref(), patch)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	return tailorkit.Outcome{
		Message:  fmt.Sprintf("Restarted service %s", updated.Title()),
		Done:     map[string]any{"service": updated, "pane": res.Done},
		UIEffect: "focus_agents",
	}, nil
}

func runCommandEditAndRun(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("command.edit_and_run", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	rec, err := env.Store.Get(ctx, domain.Ref{Kind: "command", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	cmdText := cmp.Or(tailorkit.StrArg(args, "command"), strings.TrimSpace(rec.StringProp("command")))
	if cmdText == "" {
		return tailorkit.Outcome{}, errors.New("command text is empty")
	}
	cwd := cmp.Or(tailorkit.StrArg(args, "cwd"), strings.TrimSpace(rec.StringProp("cwd")))
	runArgs := map[string]any{"command": cmdText, "title": rec.Title()}
	if cwd != "" {
		runArgs["cwd"] = cwd
	}
	for _, k := range []string{"taskId", "projectId"} {
		if v := strings.TrimSpace(rec.StringProp(k)); v != "" {
			runArgs[k] = v
		}
	}
	res, err := env.Execute(ctx, "pane.run_shell", runArgs)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	patch := map[string]any{"lastRunAt": time.Now().UTC().Format(time.RFC3339), "lastCommand": cmdText}
	if paneRec, ok := res.Done.(domain.Record); ok && paneRec.ID != "" {
		patch["lastPaneId"] = paneRec.ID
	}
	if tailorkit.BoolArg(args, "save", false) {
		patch["command"] = cmdText
		if cwd != "" {
			patch["cwd"] = cwd
		}
	}
	_, _ = env.Store.Patch(ctx, rec.Ref(), patch)
	return tailorkit.Outcome{
		Message:  fmt.Sprintf("Ran %s (%s)", rec.Title(), tailorkit.CompactPreview(cmdText, 48)),
		Done:     map[string]any{"commandId": id, "command": cmdText, "cwd": cwd, "pane": res.Done},
		UIEffect: "focus_agents",
	}, nil
}

func runCommandLastRun(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("command.last_run", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	rec, err := env.Store.Get(ctx, domain.Ref{Kind: "command", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	lastPane := cmp.Or(rec.StringProp("lastPaneId"), rec.StringProp("paneId"))
	out := rec.StringProp("lastOutput")
	if out == "" && lastPane != "" && env.Mux != nil {
		if recent, serr := env.Mux.RecentLines(lastPane, 60); serr == nil {
			out = strings.TrimSpace(strings.Join(recent, "\n"))
		}
	}
	info := map[string]any{
		"commandId": id, "title": rec.Title(), "command": rec.StringProp("command"),
		"lastRunAt": rec.StringProp("lastRunAt"), "lastExitCode": rec.IntProp("lastExitCode"),
		"durationMs": rec.IntProp("durationMs"), "lastPaneId": lastPane, "output": out,
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Last run of %s: exit=%d at=%s", rec.Title(), rec.IntProp("lastExitCode"), cmp.Or(rec.StringProp("lastRunAt"), "never")),
		Data:    info,
	}, nil
}

func runCommandRunSaveOutput(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("command.run_save_output", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	rec, err := env.Store.Get(ctx, domain.Ref{Kind: "command", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	cmdText := strings.TrimSpace(rec.StringProp("command"))
	if cmdText == "" {
		return tailorkit.Outcome{}, fmt.Errorf("command %q has empty command text", rec.Title())
	}
	cwd := cmp.Or(tailorkit.StrArg(args, "cwd"), strings.TrimSpace(rec.StringProp("cwd")))
	shellArgs := map[string]any{"command": cmdText, "outputMode": "temp_artifact", "title": rec.Title()}
	if cwd != "" {
		shellArgs["cwd"] = cwd
	}
	for _, k := range []string{"taskId", "projectId"} {
		if v := strings.TrimSpace(rec.StringProp(k)); v != "" {
			shellArgs[k] = v
		}
	}
	res, err := env.Execute(ctx, "shell.run", shellArgs)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	output, exitCode, durMs := "", 0, 0
	if snip, ok := res.Done.(domain.Record); ok {
		output = cmp.Or(snip.StringProp("body"), snip.StringProp("code"))
		exitCode = snip.IntProp("exitCode")
		durMs = snip.IntProp("durationMs")
		if cwd == "" {
			cwd = snip.StringProp("cwd")
		}
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = env.Store.Patch(ctx, rec.Ref(), map[string]any{
		"lastRunAt": now, "lastExitCode": exitCode, "durationMs": durMs, "lastOutput": output,
	})
	docTitle := cmp.Or(tailorkit.StrArg(args, "title"), fmt.Sprintf("Output: %s (%s)", rec.Title(), now[:10]))
	body := fmt.Sprintf("# %s\n\n- **Command:** `%s`\n- **CWD:** `%s`\n- **Exit code:** %d\n- **Duration:** %dms\n\n```\n%s\n```\n",
		docTitle, cmdText, cwd, exitCode, durMs, strings.TrimRight(output, "\n"))
	doc, err := env.Store.Create(ctx, "document", "", map[string]any{
		"title": docTitle, "docType": "notes", "body": body,
		"taskId": rec.StringProp("taskId"), "projectId": rec.StringProp("projectId"),
	})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	_, _ = env.Store.Relate(ctx, doc.Ref(), "derived_from", rec.Ref(), nil)
	if env.InheritProjs != nil {
		env.InheritProjs(ctx, doc, nil, rec.Ref())
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Ran %s (exit %d) and saved output -> %s", rec.Title(), exitCode, doc.Ref()),
		Done:    map[string]any{"commandId": id, "exitCode": exitCode, "durationMs": durMs, "document": doc},
	}, nil
}

func runCommandRerunInPane(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("command.rerun_in_pane", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	rec, err := env.Store.Get(ctx, domain.Ref{Kind: "command", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	cmdText := strings.TrimSpace(rec.StringProp("command"))
	if cmdText == "" {
		return tailorkit.Outcome{}, fmt.Errorf("command %q has empty command text", rec.Title())
	}
	paneID := cmp.Or(tailorkit.StrArg(args, "paneId"), rec.StringProp("lastPaneId"), rec.StringProp("paneId"))
	if paneID == "" {
		if rels, rerr := env.Store.Related(ctx, rec.Ref(), ""); rerr == nil {
			for _, rel := range rels {
				if other := tailorkit.OtherEnd(rel, rec.Ref()); other.Kind == "pane" {
					paneID = other.ID
					break
				}
			}
		}
	}
	if paneID == "" {
		return tailorkit.Outcome{}, fmt.Errorf("command %q has no previous pane; pass --pane-id", rec.Title())
	}
	res, err := env.Execute(ctx, "pane.send", map[string]any{"id": paneID, "text": cmdText})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	_, _ = env.Store.Patch(ctx, rec.Ref(), map[string]any{"lastRunAt": time.Now().UTC().Format(time.RFC3339), "lastPaneId": paneID})
	return tailorkit.Outcome{
		Message:  fmt.Sprintf("Reran %s in pane %s", rec.Title(), paneID),
		Done:     map[string]any{"commandId": id, "paneId": paneID, "send": res.Done},
		Warnings: res.Warnings,
	}, nil
}
