// Package tailoritems implements tailored actions for attachments, snippets, dirs, profiles,
// pomodoros, summary reports, changes, contexts, integrations, and provider usage.
package tailoritems

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/dispatch/tailorkit"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/providerusage"
)

// ActionIDs returns every catalog action ID handled by tailoritems.
func ActionIDs() []string {
	return []string{
		"attachment.send_to_agent", "attachment.open",
		"snippet.save_file", "dir.open_pane", "profile.open_pane",
		"pomodoro.add_five", "summary_report.mark_all_read",
		"change.mark_release_seen", "context.send_to_pane",
		"integration.sync_now", "provider_usage.set_alert",
	}
}

// Run executes one tailored item action.
func Run(ctx context.Context, env tailorkit.Env, actionID string, args map[string]any) (tailorkit.Outcome, error) {
	if env.Store == nil {
		return tailorkit.Outcome{}, fmt.Errorf("%s: store is nil", actionID)
	}
	switch actionID {
	case "attachment.send_to_agent":
		return runAttachmentSendToAgent(ctx, env, args)
	case "attachment.open":
		return runAttachmentOpen(ctx, env, args)
	case "snippet.save_file":
		return runSnippetSaveFile(ctx, env, args)
	case "dir.open_pane":
		return runDirOpenPane(ctx, env, args)
	case "profile.open_pane":
		return runProfileOpenPane(ctx, env, args)
	case "pomodoro.add_five":
		return runPomodoroAddFive(ctx, env, args)
	case "summary_report.mark_all_read":
		return runSummaryMarkAllRead(ctx, env, args)
	case "change.mark_release_seen":
		return runChangeMarkReleaseSeen(ctx, env, args)
	case "context.send_to_pane":
		return runContextSendToPane(ctx, env, args)
	case "integration.sync_now":
		return runIntegrationSyncNow(ctx, env, args)
	case "provider_usage.set_alert":
		return runProviderUsageSetAlert(ctx, env, args)
	default:
		return tailorkit.Outcome{}, fmt.Errorf("unknown item tailor action %q", actionID)
	}
}

func runAttachmentSendToAgent(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("attachment.send_to_agent", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	rec, err := env.Store.Get(ctx, domain.Ref{Kind: "attachment", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	path := domain.ResolveCwd(rec.StringProp("path"))
	if path == "" {
		return tailorkit.Outcome{}, fmt.Errorf("attachment %q has no file path", rec.Title())
	}
	prompt := "@" + path
	if extra := tailorkit.StrArg(args, "prompt"); extra != "" {
		prompt = extra + "\n\n" + prompt
	}
	if paneID := tailorkit.StrArg(args, "paneId"); paneID != "" {
		res, err := env.Execute(ctx, "pane.send", map[string]any{"id": paneID, "text": prompt})
		return tailorkit.Outcome{Message: fmt.Sprintf("Sent attachment %s to pane %s", filepath.Base(path), paneID), Done: res.Done, Warnings: res.Warnings}, err
	}
	spawnArgs := map[string]any{"title": "File · " + filepath.Base(path), "cwd": filepath.Dir(path), "prompt": prompt}
	if tid := strings.TrimSpace(rec.StringProp("taskId")); tid != "" {
		spawnArgs["taskId"] = tid
	}
	tailorkit.PassLaunchChoice(spawnArgs, args)
	res, err := env.Execute(ctx, "pane.spawn", spawnArgs)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	if paneRec, ok := res.Done.(domain.Record); ok && paneRec.ID != "" {
		_, _ = env.Store.Relate(ctx, paneRec.Ref(), "references", rec.Ref(), nil)
	}
	return tailorkit.Outcome{Message: fmt.Sprintf("Spawned agent with attachment %s", filepath.Base(path)), Done: res.Done, UIEffect: "focus_agents", Warnings: res.Warnings}, nil
}

func runAttachmentOpen(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("attachment.open", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	rec, err := env.Store.Get(ctx, domain.Ref{Kind: "attachment", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	path := domain.ResolveCwd(rec.StringProp("path"))
	if path == "" {
		return tailorkit.Outcome{}, fmt.Errorf("attachment %q has no file path", rec.Title())
	}
	if env.OpenExternal != nil {
		env.OpenExternal(path)
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Opened attachment %s", domain.ShortCwd(path)),
		Done:    map[string]any{"attachmentId": id, "path": path},
	}, nil
}

var langExt = map[string]string{
	"go": ".go", "golang": ".go", "python": ".py", "py": ".py", "javascript": ".js", "js": ".js",
	"typescript": ".ts", "ts": ".ts", "tsx": ".tsx", "jsx": ".jsx", "rust": ".rs", "ruby": ".rb",
	"shell": ".sh", "bash": ".sh", "sh": ".sh", "zsh": ".zsh", "json": ".json", "yaml": ".yaml",
	"yml": ".yml", "toml": ".toml", "sql": ".sql", "markdown": ".md", "md": ".md", "html": ".html",
	"css": ".css", "swift": ".swift", "java": ".java", "c": ".c", "cpp": ".cpp",
}

func runSnippetSaveFile(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("snippet.save_file", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	rec, err := env.Store.Get(ctx, domain.Ref{Kind: "snippet", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	code := cmp.Or(rec.StringProp("code"), rec.StringProp("body"))
	if code == "" {
		return tailorkit.Outcome{}, fmt.Errorf("snippet %q has empty code", rec.Title())
	}
	outPath := domain.ResolveCwd(tailorkit.StrArg(args, "path"))
	if outPath == "" {
		ext := cmp.Or(langExt[strings.ToLower(strings.TrimSpace(rec.StringProp("language")))], ".txt")
		slug := cmp.Or(tailorkit.Slugify(rec.Title(), 40), tailorkit.Slugify(rec.ID, 32), "snippet")
		dir := ""
		if env.RecordProjects != nil && env.ProjectCwd != nil {
			dir = domain.ResolveCwd(env.ProjectCwd(ctx, env.RecordProjects(ctx, rec.Ref())))
		}
		if dir == "" {
			if home, herr := os.UserHomeDir(); herr == nil {
				dir = filepath.Join(home, "Downloads")
			} else {
				dir = os.TempDir()
			}
		}
		outPath = filepath.Join(dir, slug+ext)
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return tailorkit.Outcome{}, err
	}
	if err := os.WriteFile(outPath, []byte(code), 0o644); err != nil {
		return tailorkit.Outcome{}, err
	}
	_, _ = env.Store.SetProperty(ctx, rec.Ref(), "savedPath", outPath)
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Saved snippet %s -> %s (%d bytes)", rec.Title(), domain.ShortCwd(outPath), len(code)),
		Done:    map[string]any{"snippetId": id, "path": outPath, "bytes": len(code)},
	}, nil
}

func runDirOpenPane(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("dir.open_pane", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	rec, err := env.Store.Get(ctx, domain.Ref{Kind: "dir", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	dirPath := domain.ResolveCwd(rec.StringProp("path"))
	if dirPath == "" {
		return tailorkit.Outcome{}, fmt.Errorf("dir %q has no path", rec.Title())
	}
	spawnArgs := map[string]any{"cwd": dirPath, "title": cmp.Or(tailorkit.StrArg(args, "title"), rec.Title())}
	if prompt := tailorkit.StrArg(args, "prompt"); prompt != "" {
		spawnArgs["prompt"] = prompt
	}
	if pid := strings.TrimSpace(rec.StringProp("projectId")); pid != "" {
		spawnArgs["projectId"] = pid
	}
	tailorkit.PassLaunchChoice(spawnArgs, args)
	res, err := env.Execute(ctx, "pane.spawn", spawnArgs)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	if paneRec, ok := res.Done.(domain.Record); ok && paneRec.ID != "" {
		_, _ = env.Store.Relate(ctx, paneRec.Ref(), "references", rec.Ref(), nil)
	}
	return tailorkit.Outcome{
		Message:  fmt.Sprintf("Opened pane in %s", domain.ShortCwd(dirPath)),
		Done:     res.Done,
		UIEffect: "focus_agents",
		Warnings: res.Warnings,
	}, nil
}

func runProfileOpenPane(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("profile.open_pane", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	prof, err := env.Store.Get(ctx, domain.Ref{Kind: "profile", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	spawnArgs := map[string]any{
		"profileId": id,
		"title":     cmp.Or(tailorkit.StrArg(args, "title"), prof.Title()),
	}
	for _, kv := range [][2]string{
		{"harness", prof.StringProp("harness")},
		{"model", prof.StringProp("model")},
		{"cwd", cmp.Or(tailorkit.StrArg(args, "cwd"), prof.StringProp("cwd"))},
		{"taskId", tailorkit.StrArg(args, "taskId")},
		{"prompt", tailorkit.StrArg(args, "prompt")},
	} {
		if kv[1] != "" {
			spawnArgs[kv[0]] = kv[1]
		}
	}
	tailorkit.PassLaunchChoice(spawnArgs, args)
	res, err := env.Execute(ctx, "pane.spawn", spawnArgs)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	return tailorkit.Outcome{
		Message:  fmt.Sprintf("Opened pane with profile %s", prof.Title()),
		Done:     res.Done,
		UIEffect: "focus_agents",
		Warnings: res.Warnings,
	}, nil
}

func runPomodoroAddFive(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	mins := max(1, tailorkit.IntArg(args, "minutes", 5))
	var rec domain.Record
	var err error
	for _, cand := range []string{tailorkit.StrArg(args, "id"), "pomo-default"} {
		if cand != "" {
			if rec, err = env.Store.Get(ctx, domain.Ref{Kind: "pomodoro", ID: cand}); err == nil {
				break
			}
		}
	}
	if rec.ID == "" {
		list, lerr := env.Store.List(ctx, domain.Query{Kind: "pomodoro", Limit: 1})
		if lerr != nil || len(list) == 0 {
			return tailorkit.Outcome{}, errors.New("no pomodoro timer configured")
		}
		rec = list[0]
	}
	nextSec := max(0, rec.IntProp("remainingSec")) + mins*60
	updated, err := env.Store.SetProperty(ctx, rec.Ref(), "remainingSec", nextSec)
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Added %d min to %s (%d:%02d remaining)", mins, updated.Title(), nextSec/60, nextSec%60),
		Done:    updated,
	}, nil
}

func runSummaryMarkAllRead(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	dryRun := tailorkit.BoolArg(args, "dryRun", false)
	projFilter := tailorkit.StrArg(args, "projectId")
	recs, err := env.Store.List(ctx, domain.Query{Kind: "summary_report", Limit: 2000})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	var marked []string
	for _, rec := range recs {
		if rec.BoolProp("archived") || rec.BoolProp("read") {
			continue
		}
		if projFilter != "" && rec.StringProp("projectId") != projFilter {
			continue
		}
		if !dryRun {
			if _, merr := env.Execute(ctx, "summary.mark_read", map[string]any{"id": rec.ID}); merr != nil {
				continue
			}
		}
		marked = append(marked, rec.ID)
	}
	verb := "Marked"
	if dryRun {
		verb = "Would mark"
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("%s %d summary report(s) read", verb, len(marked)),
		Done:    map[string]any{"count": len(marked), "ids": marked, "dryRun": dryRun},
	}, nil
}

func runChangeMarkReleaseSeen(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	version := tailorkit.StrArg(args, "version")
	if version == "" {
		if id := tailorkit.StrArg(args, "id"); id != "" {
			if rec, err := env.Store.Get(ctx, domain.Ref{Kind: "change", ID: id}); err == nil {
				version = strings.TrimSpace(rec.StringProp("version"))
			}
		}
	}
	if version == "" {
		if log := buildinfo.Changelog(); len(log) > 0 {
			version = log[0].Version
		}
	}
	if version == "" {
		return tailorkit.Outcome{}, errors.New("version is required")
	}
	recs, err := env.Store.List(ctx, domain.Query{Kind: "change", Filters: map[string]string{"version": version}, Limit: 500})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	var marked []string
	for _, rec := range recs {
		if rec.BoolProp("archived") || rec.StringProp("state") != domain.ChangeNew {
			continue
		}
		if _, err := env.Store.SetProperty(ctx, rec.Ref(), "state", domain.ChangeSeen); err == nil {
			marked = append(marked, rec.ID)
		}
	}
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Marked %d change(s) in %s as seen", len(marked), version),
		Done:    map[string]any{"version": version, "markedCount": len(marked), "ids": marked},
	}, nil
}

func runContextSendToPane(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("context.send_to_pane", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	rec, err := env.Store.Get(ctx, domain.Ref{Kind: "context", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	var b strings.Builder
	if note := tailorkit.StrArg(args, "note"); note != "" {
		fmt.Fprintf(&b, "%s\n\n", note)
	}
	fmt.Fprintf(&b, "## Context: %s (`%s`)\n", rec.Title(), rec.ID)
	if p := strings.TrimSpace(rec.StringProp("path")); p != "" {
		fmt.Fprintf(&b, "- Path: %s\n", p)
	}
	if u := strings.TrimSpace(rec.StringProp("url")); u != "" {
		fmt.Fprintf(&b, "- URL: %s\n", u)
	}
	if body := strings.TrimSpace(rec.StringProp("body")); body != "" {
		fmt.Fprintf(&b, "\n%s\n", body)
	}
	text := strings.TrimSpace(b.String())
	if paneID := tailorkit.StrArg(args, "paneId"); paneID != "" {
		res, err := env.Execute(ctx, "pane.send", map[string]any{"id": paneID, "text": text})
		return tailorkit.Outcome{Message: fmt.Sprintf("Sent context %s to pane %s", rec.Title(), paneID), Done: res.Done, Warnings: res.Warnings}, err
	}
	spawnArgs := map[string]any{"title": "Context · " + rec.Title(), "prompt": text}
	for _, kv := range [][2]string{{"projectId", rec.StringProp("projectId")}, {"taskId", rec.StringProp("taskId")}} {
		if kv[1] != "" {
			spawnArgs[kv[0]] = kv[1]
		}
	}
	tailorkit.PassLaunchChoice(spawnArgs, args)
	res, err := env.Execute(ctx, "pane.spawn", spawnArgs)
	return tailorkit.Outcome{Message: fmt.Sprintf("Spawned pane with context %s", rec.Title()), Done: res.Done, UIEffect: "focus_agents", Warnings: res.Warnings}, err
}

func runIntegrationSyncNow(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("integration.sync_now", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	rec, err := env.Store.Get(ctx, domain.Ref{Kind: "integration", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	chkRes, err := env.Execute(ctx, "integration.check", map[string]any{"id": id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	prov := strings.ToLower(strings.TrimSpace(rec.StringProp("provider")))
	var syncNote string
	switch {
	case prov == "github":
		if r, rerr := env.Execute(ctx, "prs.read_now", map[string]any{}); rerr == nil {
			syncNote = r.Message
		}
	case providerusage.IsKnownProvider(providerusage.NormalizeProvider(prov)):
		if r, rerr := env.Execute(ctx, "usage.refresh", map[string]any{"provider": providerusage.NormalizeProvider(prov)}); rerr == nil {
			syncNote = r.Message
		}
	}
	now := time.Now().UTC().Format(time.RFC3339)
	updated, _ := env.Store.SetProperty(ctx, rec.Ref(), "lastSyncAt", now)
	msg := fmt.Sprintf("Synced integration %s", rec.Title())
	if syncNote != "" {
		msg += " · " + syncNote
	}
	return tailorkit.Outcome{
		Message: msg,
		Done:    map[string]any{"integration": updated, "check": chkRes.Data, "sync": syncNote, "syncedAt": now},
	}, nil
}

func runProviderUsageSetAlert(ctx context.Context, env tailorkit.Env, args map[string]any) (tailorkit.Outcome, error) {
	id, err := tailorkit.ReqArg("provider_usage.set_alert", args, "id")
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	rec, err := env.Store.Get(ctx, domain.Ref{Kind: "provider_usage", ID: id})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	warnPct := tailorkit.IntArg(args, "warnPct", 80)
	critPct := tailorkit.IntArg(args, "criticalPct", 95)
	if warnPct < 1 || warnPct > 100 || critPct < 1 || critPct > 100 {
		return tailorkit.Outcome{}, errors.New("warnPct and criticalPct must be between 1 and 100")
	}
	if critPct < warnPct {
		return tailorkit.Outcome{}, errors.New("criticalPct must be >= warnPct")
	}
	updated, err := env.Store.Patch(ctx, rec.Ref(), map[string]any{
		"alertWarnPct":     warnPct,
		"alertCriticalPct": critPct,
	})
	if err != nil {
		return tailorkit.Outcome{}, err
	}
	prov := cmp.Or(strings.ToLower(strings.TrimSpace(rec.StringProp("provider"))), rec.ID)
	settingID := "usage.alert_" + prov
	_, _ = env.Store.Upsert(ctx, "setting", settingID, map[string]any{
		"title":       fmt.Sprintf("%s Usage Alert Thresholds", rec.Title()),
		"value":       fmt.Sprintf("warn=%d%%,critical=%d%%", warnPct, critPct),
		"category":    "agents",
		"description": fmt.Sprintf("Alert thresholds for %s provider usage.", rec.Title()),
	})
	return tailorkit.Outcome{
		Message: fmt.Sprintf("Set %s usage alerts: warn=%d%%, critical=%d%%", rec.Title(), warnPct, critPct),
		Done:    map[string]any{"providerUsage": updated, "warnPct": warnPct, "criticalPct": critPct, "settingId": settingID},
	}, nil
}
