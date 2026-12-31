package app

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/daemon"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/optimistic"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/agents"
	"ofam.dev/mabuchii/internal/page/feed"
	"ofam.dev/mabuchii/internal/page/form"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/web"
	"ofam.dev/mabuchii/internal/web/webshare"
)

func (a *App) openSpawnDialog() {
	a.openSpawnDialogWith(nil)
}

func (a *App) openSpawnDialogWith(initial map[string]any) {
	var preset map[string]any
	setPreset := func(k, v string) {
		if v == "" {
			return
		}
		if preset == nil {
			preset = map[string]any{}
		}
		preset[k] = v
	}
	for k, v := range initial {
		if s := strings.TrimSpace(domain.FormatValue(v)); s != "" {
			setPreset(k, s)
		}
	}
	if rec, ok := a.focusedRecord(); ok {
		if rec.Kind == "pane" || rec.Kind == "turn" {
			if tid := rec.StringProp("taskId"); tid != "" && preset["taskId"] == nil {
				setPreset("taskId", tid)
			}
		}
		if preset["projectId"] == nil {
			if rec.Kind == "project" {
				setPreset("projectId", rec.ID)
			} else if projs := a.lib.projectsForRecord(rec.Ref()); len(projs) > 0 {
				setPreset("projectId", projs[0].ID)
			} else if tid := rec.StringProp("taskId"); tid != "" {
				if projs := a.lib.projectsForRecord(domain.Ref{Kind: "task", ID: tid}); len(projs) > 0 {
					setPreset("projectId", projs[0].ID)
				}
			}
		}
	}
	if preset["projectId"] == nil {
		if activeProj := a.ui.activeProjectID(); activeProj != "" {
			setPreset("projectId", activeProj)
		}
	}
	if a.ui.promptLaunchPickerEnabled() {
		a.launchDialogForSpawn(preset)
		return
	}
	a.actionForm("pane.spawn", preset)
}

func (a *App) shellContextDefaults() (taskID, parentID, cwd string) {
	if rec, ok := a.focusedRecord(); ok {
		switch rec.Kind {
		case "task":
			taskID = rec.ID
		case "pane":
			parentID = rec.ID
			taskID = rec.StringProp("taskId")
			cwd = rec.StringProp("cwd")
		case "turn":
			parentID = rec.StringProp("paneId")
			taskID = rec.StringProp("taskId")
		default:
			taskID = rec.StringProp("taskId")
		}
	}
	return taskID, parentID, cwd
}

func (a *App) stayOnTasksOnSpawn() bool {
	return (a.baseFacts().Page == string(pageTasks) || a.ui.tasksModalOpen()) && a.ui.settingBool("ui.tasks_stay_on_spawn", true)
}

func (a *App) probeWebInfo() (webURL, lanURL, shareURL, token string, tlsOn, remoteMux bool, remoteErr error) {
	if a.mux != nil {
		remoteMux = a.mux.IsRemote()
		if sc, ok := a.mux.(interface{ Status() (daemon.Status, error) }); ok {
			st, err := sc.Status()
			if err != nil {
				remoteErr = err
			} else {
				webURL = strings.TrimSpace(st.WebURL)
				lanURL = strings.TrimSpace(st.WebLANURL)
				shareURL = strings.TrimSpace(st.WebShareURL)
				tlsOn = st.WebTLSEnabled
				token = cmp.Or(web.ReadAuthToken(st.DBPath), web.ReadAuthToken(st.SocketPath))
			}
		} else {
			if wp, ok := a.mux.(interface{ WebURL() string }); ok {
				webURL = strings.TrimSpace(wp.WebURL())
			}
			if lp, ok := a.mux.(interface{ WebLANURL() string }); ok {
				lanURL = strings.TrimSpace(lp.WebLANURL())
			}
			if tp, ok := a.mux.(interface{ WebToken() string }); ok {
				token = strings.TrimSpace(tp.WebToken())
			}
			if sp, ok := a.mux.(interface {
				WebShareStatus() (webshare.Status, error)
			}); ok {
				if st, err := sp.WebShareStatus(); err == nil && st.Active {
					shareURL = st.PublicURL
				}
			}
		}
	}
	if local := a.localWebSrv.Load(); local != nil {
		if webURL == "" {
			webURL = local.URL()
		}
		if lanURL == "" {
			lanURL = local.LANURL()
		}
		if token == "" {
			token = local.AuthToken()
		}
		if !tlsOn {
			tlsOn = local.TLSEnabled()
		}
	}
	if token == "" && a.store != nil {
		token = web.ReadAuthToken(a.store.Path())
	}
	return webURL, lanURL, shareURL, token, tlsOn, remoteMux, remoteErr
}

func (a *App) activeWebInfo() (webURL, lanURL, shareURL, token string, tlsOn, hasWebPW, hasUploadPW bool) {
	webURL, lanURL, shareURL, token, tlsOn, _, _ = a.probeWebInfo()
	ctx := context.Background()
	if a.store != nil {
		if rec, err := a.stored(ctx, domain.Ref{Kind: "setting", ID: web.SettingWebTLSEnabled}); err == nil && rec.BoolProp("value") {
			tlsOn = true
		}
		if rec, err := a.stored(ctx, domain.Ref{Kind: "setting", ID: web.SettingWebPassword}); err == nil && strings.TrimSpace(rec.StringProp("value")) != "" {
			hasWebPW = true
		}
		if rec, err := a.stored(ctx, domain.Ref{Kind: "setting", ID: web.SettingWebUploadPassword}); err == nil && strings.TrimSpace(rec.StringProp("value")) != "" {
			hasUploadPW = true
		}
	}
	return webURL, lanURL, shareURL, token, tlsOn, hasWebPW, hasUploadPW
}

func (a *App) openWebUI() {
	webURL, _, _, tok, _, remoteMux, remoteErr := a.probeWebInfo()
	if webURL == "" && remoteMux && remoteErr != nil {
		// Retry once on transient daemon miss (e.g. during upgrade/reload) rather
		// than spawning a competing localWebSrv on a different port.
		time.Sleep(150 * time.Millisecond)
		webURL, _, _, tok, _, remoteMux, remoteErr = a.probeWebInfo()
		if webURL == "" && remoteErr != nil {
			a.ui.setStatus("Daemon Web UI unavailable (reconnecting): "+remoteErr.Error(), true)
			return
		}
	}
	if webURL == "" {
		local := a.localWebSrv.Load()
		if local == nil {
			ws := web.NewServer(a.store, a.catalog, a.mux, a.dispatcher, domain.Env("WEB_ADDR"))
			if remoteMux {
				ws.SetPreserveToken(true)
			}
			u, err := ws.Start()
			if err != nil {
				a.ui.setStatus("Start Web UI failed: "+err.Error(), true)
				return
			}
			a.localWebSrv.Store(ws)
			webURL = u
			tok = ws.AuthToken()
		} else {
			webURL = local.URL()
			tok = local.AuthToken()
		}
	}
	openURL := web.AuthenticateLocalURL(webURL, webURL, tok)
	if err := web.OpenBrowser(openURL); err != nil {
		a.ui.setStatus("Web UI at "+webURL+" (open browser failed: "+err.Error()+")", true)
		return
	}
	a.ui.setStatus("Opened Web UI -> "+webURL, false)
}

func (a *App) copyWebToken() {
	webURL, lanURL, _, tok, _, _, _ := a.activeWebInfo()
	if tok == "" {
		a.ui.setStatus("Web auth token unavailable (start Mabuchii Web UI first)", true)
		return
	}
	dispatch.CopyClipboard(tok)
	msg := "Copied Web auth token"
	if webURL != "" {
		msg += " · " + webURL
	}
	if lanURL != "" {
		msg += " · LAN " + lanURL
	}
	a.ui.setStatus(msg, false)
}

func (a *App) openWebTokenDialog(autoCopy bool) {
	webURL, lanURL, shareURL, tok, tlsOn, hasWebPW, hasUploadPW := a.activeWebInfo()
	if autoCopy && tok != "" {
		dispatch.CopyClipboard(tok)
	}
	var items []picker.Item
	if tok != "" {
		items = append(items, picker.Item{ID: "token", Label: "Auth Token", Detail: tok, Badge: "copy", Color: "emerald"})
	} else {
		items = append(items, picker.Item{ID: "token", Label: "Auth Token", Detail: "(not running)", Badge: "off", Dim: true})
	}
	if webURL != "" {
		items = append(items, picker.Item{ID: "web_url", Label: "Web URL", Detail: webURL, Badge: "local", Color: "cyan"})
		items = append(items, picker.Item{ID: "auth_url", Label: "Authenticated Web URL", Detail: web.WithAuthToken(webURL, tok), Badge: "auto-login", Color: "violet"})
	}
	if lanURL != "" {
		items = append(items, picker.Item{ID: "lan_url", Label: "LAN URL", Detail: lanURL, Badge: "lan", Color: "amber"})
		items = append(items, picker.Item{ID: "upload_url", Label: "Upload / Drop URL", Detail: strings.TrimRight(lanURL, "/") + "/upload", Badge: "upload", Color: "cyan"})
	} else if webURL != "" {
		items = append(items, picker.Item{ID: "upload_url", Label: "Upload / Drop URL", Detail: strings.TrimRight(webURL, "/") + "/upload", Badge: "upload", Color: "cyan"})
	}
	if shareURL != "" {
		items = append(items, picker.Item{ID: "share_url", Label: "Share Tunnel URL", Detail: strings.TrimRight(shareURL, "/") + "/upload", Badge: "tunnel", Color: "emerald"})
	}
	pwState := "off (token only)"
	if hasWebPW {
		pwState = "configured (web.password)"
	}
	items = append(items, picker.Item{ID: "web_pw", Label: "Web Password", Detail: pwState, Badge: "setting", Dim: !hasWebPW})
	upwState := "inherits web.password / session"
	if hasUploadPW {
		upwState = "configured (web.upload_password)"
	}
	items = append(items, picker.Item{ID: "upload_pw", Label: "Upload Password", Detail: upwState, Badge: "setting", Dim: !hasUploadPW})
	tlsState := "off (HTTP)"
	if tlsOn {
		tlsState = "on (self-signed HTTPS)"
	}
	items = append(items, picker.Item{ID: "tls", Label: "Local HTTPS (TLS)", Detail: tlsState, Badge: "setting", Dim: !tlsOn})

	ask := picker.Ask{
		Title:      "Mabu Web Auth & Access",
		Hint:       "Select any row to copy its value to the clipboard",
		Items:      items,
		EnterLabel: "copy",
		KeepOpen:   true,
		RowKeys: []picker.RowKey{
			{Key: "y", Label: "copy token", Name: "copy_token", Empty: true},
			{Key: "o", Label: "open web", Name: "open_web", Empty: true},
		},
	}
	a.openKeyedPicker(ask, false, false, func(it picker.Item) {
		switch it.ID {
		case "token", "web_url", "auth_url", "lan_url", "upload_url", "share_url":
			if it.Detail != "" && !strings.HasPrefix(it.Detail, "(") {
				dispatch.CopyClipboard(it.Detail)
				a.ui.setStatus("Copied "+it.Label+" to clipboard", false)
			}
		}
	}, func(_ picker.Item, name string) {
		switch name {
		case "copy_token":
			a.copyWebToken()
		case "open_web":
			a.openWebUI()
		}
	})
}

func (a *App) launchAndFocusShellPane(actionID string, callArgs map[string]any, statusLabel string) {
	res, err := a.execute(context.Background(), actionID, callArgs)
	if err != nil {
		a.ui.setStatus("Shell command failed: "+err.Error(), true)
		return
	}
	a.reloadCache()
	target := a.ui.panesPage()
	if rec, ok := res.Data.(domain.Record); ok && rec.ID != "" {
		a.tell(target, agents.Jump(rec.ID))
	}
	if a.stayOnTasksOnSpawn() {
		a.ui.setStatus("Running in new zsh: "+truncateTitle(statusLabel, 42)+" ("+a.wayToPage(target)+": "+pageName(target)+")", false)
		return
	}
	if !a.ui.onPage(target) {
		a.pushNavHistory()
		a.ui.standOn(target)
	}
	if target == pageAgents {
		a.tell(pageAgents, agents.Terminals())
	}
	a.ui.setStatus("Running in new zsh: "+truncateTitle(statusLabel, 48), false)
}

func (a *App) openRunShellDialog() {
	taskID, parentID, cwd := a.shellContextDefaults()
	a.openInputDialog("Run Shell Command", "Type a CLI command · Enter opens a new zsh shell & runs it · Esc cancel", "", func(val string) {
		cmdText := strings.TrimSpace(val)
		if cmdText == "" {
			a.ui.setStatus("No command entered", false)
			return
		}
		callArgs := map[string]any{"command": cmdText}
		if taskID != "" {
			callArgs["taskId"] = taskID
		}
		if parentID != "" {
			callArgs["parentId"] = parentID
		}
		if cwd != "" {
			callArgs["cwd"] = cwd
		}
		if activeProj := a.ui.activeProjectID(); activeProj != "" {
			callArgs["projectId"] = activeProj
		}
		a.launchAndFocusShellPane("pane.run_shell", callArgs, cmdText)
	})
}

func (a *App) openStarredCommandsPicker() {
	taskID, parentID, cwd := a.shellContextDefaults()
	var items []picker.Item
	if a.store != nil {
		if recs, err := a.store.List(context.Background(), domain.Query{Kind: "command", Limit: 500}); err == nil {
			for _, rec := range recs {
				if rec.BoolProp("archived") || !rec.BoolProp("starred") {
					continue
				}
				detail := strings.TrimSpace(rec.StringProp("command"))
				if rcwd := strings.TrimSpace(rec.StringProp("cwd")); rcwd != "" {
					detail += " · " + rcwd
				}
				items = append(items, picker.Item{
					ID:     rec.ID,
					Label:  "★ " + rec.Title(),
					Badge:  "zsh",
					Detail: detail,
					Color:  "emerald",
				})
			}
		}
	}
	items = append(items, picker.Item{
		ID:     "__new__",
		Label:  "+ Save new CLI command…",
		Badge:  "new",
		Detail: "Create a saved CLI command (star with * to show here)",
		Color:  "cyan",
	})
	hint := "Choose a starred command · Enter opens a new zsh shell & runs it"
	if len(items) == 1 {
		hint = "No starred CLI commands yet · Enter to save one (or star any command with *)"
	}
	a.openPicker("Starred CLI Commands", hint, items, func(chosen picker.Item) {
		if chosen.ID == "__new__" {
			preset := map[string]any{"starred": true}
			if taskID != "" {
				preset["taskId"] = taskID
			}
			if cwd != "" {
				preset["cwd"] = cwd
			}
			a.actionForm("command.create", preset)
			return
		}
		callArgs := map[string]any{"id": chosen.ID}
		if taskID != "" {
			callArgs["taskId"] = taskID
		}
		if parentID != "" {
			callArgs["parentId"] = parentID
		}
		if cwd != "" {
			callArgs["cwd"] = cwd
		}
		a.launchAndFocusShellPane("command.run", callArgs, strings.TrimPrefix(chosen.Label, "★ "))
	})
}

func (a *App) taskPickerItems(includeAll bool) []picker.Item {
	var items []picker.Item
	if includeAll {
		items = append(items, picker.Item{
			ID:     "",
			Label:  "All panes",
			Badge:  "ALL",
			Detail: fmt.Sprintf("%d live", len(a.mux.List())),
			Color:  "cyan",
		})
	}
	for _, t := range a.ui.cachedTasks() {
		lvl := t.IntProp("level")
		if lvl < 1 {
			lvl = 1
		}
		indent := strings.Repeat("  ", lvl-1)
		title := t.StringProp("title")
		if title == "" {
			title = "(empty task)"
		}
		items = append(items, picker.Item{
			ID:     t.ID,
			Label:  indent + title,
			Badge:  strings.ToUpper(t.StringProp("priority")),
			Detail: t.StringProp("status"),
			Color:  t.StringProp("status"),
		})
	}
	return items
}

func (a *App) openTaskPickerForFeed() {
	items := append([]picker.Item{{
		ID:     "",
		Label:  "None (no task)",
		Badge:  "NONE",
		Detail: "Send without linking a task (resets to none after submit)",
		Color:  "muted",
	}}, a.taskPickerItems(false)...)
	a.openPicker("Pick Task for Prompt", "Choose None, pick a task, or type a new task title (resets after submit)", items, func(it picker.Item) {
		a.composer.SetTask(it.ID)
		if it.ID == "" {
			a.ui.setStatus("Feed task -> none", false)
		} else {
			a.ui.setStatus("Feed task -> "+strings.TrimSpace(it.Label), false)
		}
	})
	a.enablePickerCreate("task")
}

func (a *App) openTargetPickerForFeed() {
	items := []picker.Item{{
		ID:     "",
		Label:  "New pane (spawn fresh agent session)",
		Badge:  "NEW",
		Detail: a.activeProfile().Title(),
		Color:  "emerald",
	}}
	for _, p := range a.mux.List() {
		items = append(items, picker.Item{
			ID:     p.ID,
			Label:  p.Title,
			Badge:  p.Status,
			Detail: a.mail.waitingMark(p.ID) + a.ui.taskTitleByID(p.TaskID),
			Color:  p.Status,
		})
	}
	a.openPicker("Pick Target Pane (1 prompt)", "Fuzzy search live panes or type title to spawn & target (resets after send)", items, func(it picker.Item) {
		a.composer.SetTarget(it.ID)
		if it.ID == "" {
			a.ui.setStatus("Target -> New pane", false)
		} else {
			a.ui.setStatus("Target -> "+it.Label+" (1 prompt)", false)
		}
	})
	a.enablePickerCreate("pane")
}

func (a *App) openProfilePickerForFeed() {
	var items []picker.Item
	for _, p := range a.ui.listOf("profile") {
		items = append(items, picker.Item{
			ID:     p.ID,
			Label:  p.Title(),
			Badge:  p.StringProp("harness"),
			Detail: p.StringProp("effort") + " · " + p.StringProp("permissionMode"),
			Color:  "violet",
		})
	}
	a.openPicker("Pick Model Profile", "Fuzzy search profiles", a.markOffLimits("profile", items), func(it picker.Item) {
		a.composer.SetProfile(it.ID)
		a.ui.setStatus("Profile -> "+it.Label, false)
	})
}

func (a *App) openProjectPickerForFeed() {
	items := []picker.Item{
		{
			ID:     "__auto__",
			Label:  "Auto (inherit from task / active project)",
			Badge:  "AUTO",
			Detail: "Follow the selected task or active project scope",
			Color:  "cyan",
		},
		{
			ID:     "__none__",
			Label:  "None (no project)",
			Badge:  "NONE",
			Detail: "Launch without attaching to any project",
			Color:  "muted",
		},
	}
	for _, p := range a.ui.listOf("project") {
		if p.BoolProp("archived") {
			continue
		}
		items = append(items, picker.Item{
			ID:     p.ID,
			Label:  p.Title(),
			Badge:  p.StringProp("status"),
			Detail: p.StringProp("cwd"),
			Color:  cmp.Or(p.StringProp("color"), "blue"),
		})
	}
	a.openPicker("Pick Project for Prompt", "Choose Auto, None, pick a project, or create a new project", items, func(it picker.Item) {
		switch it.ID {
		case "__auto__":
			a.composer.ResetProject()
			a.ui.setStatus("Feed project -> auto", false)
		case "__none__":
			a.composer.ClearProject()
			a.ui.setStatus("Feed project -> none", false)
		default:
			a.composer.SetProject(it.ID)
			a.ui.setStatus("Feed project -> "+strings.TrimSpace(it.Label), false)
		}
	})
	a.enablePickerCreate("project")
}

func (a *App) feedEffectiveLaunchScope() (projID string, projCleared bool, taskRef domain.Ref, taskCwd string) {
	if taskID := a.composer.Task(); taskID != "" {
		taskRef = domain.Ref{Kind: "task", ID: taskID}
		if rec, ok := a.lib.storedRecord(taskRef); ok {
			taskCwd = strings.TrimSpace(rec.StringProp("cwd"))
		}
	}
	if a.composer.ProjectCleared() {
		return "", true, taskRef, taskCwd
	}
	return a.lib.resolveLaunchProjectID(a.composer.Project(), taskRef), false, taskRef, taskCwd
}

func (a *App) openCwdPickerForFeed() {
	projID, _, _, taskCwd := a.feedEffectiveLaunchScope()
	snap := newPageSnapshot(a)
	var projects []domain.Record
	for rec := range snap.Records("project") {
		if !rec.BoolProp("archived") {
			projects = append(projects, rec)
		}
	}
	panes := append(slices.Collect(snap.Records("pane")), slices.Collect(snap.LivePanes())...)
	cands := domain.BuildCwdCandidates(
		projID,
		projects,
		slices.Collect(snap.Records("dir")),
		panes,
		slices.Collect(snap.Records("worktree")),
		slices.Collect(snap.Records("task")),
		snap.Relations(""),
		taskCwd,
		a.composer.Cwd(),
	)
	items := []picker.Item{{
		ID:     "",
		Label:  "Auto (inherit from task / project)",
		Badge:  "AUTO",
		Detail: "Use the task or project default working directory",
		Color:  "cyan",
	}}
	for _, c := range cands {
		badge := "dir"
		color := "teal"
		if c.InProject {
			badge = "project"
			color = "emerald"
		}
		items = append(items, picker.Item{
			ID:     c.Path,
			Label:  cmp.Or(c.Title, c.Path),
			Badge:  badge,
			Detail: c.Path,
			Color:  color,
		})
	}
	a.openPicker("Pick Directory for Prompt", "Choose Auto, pick a directory, or create a new dir", items, func(it picker.Item) {
		cwd := it.ID
		if cwd != "" {
			if rec, ok := a.lib.storedRecord(domain.Ref{Kind: "dir", ID: cwd}); ok {
				if p := strings.TrimSpace(rec.StringProp("path")); p != "" {
					cwd = p
				}
			}
		}
		a.composer.SetCwd(cwd)
		if cwd == "" {
			a.ui.setStatus("Feed directory -> auto", false)
		} else {
			a.ui.setStatus("Feed directory -> "+cwd, false)
		}
	})
	a.enablePickerCreate("dir")
}

func (a *App) openWorkspacePicker() {
	a.openPicker("Show panes of a task", page.JoinHints("Type to find a task", page.Hint("shows only its panes", "enter")), a.taskPickerItems(true), func(it picker.Item) {
		a.tell(pageAgents, agents.Workspace(it.ID))
		if it.ID == "" {
			a.ui.setStatus("Showing all panes", false)
		} else {
			a.ui.setStatus("Showing the panes of "+strings.TrimSpace(it.Label), false)
		}
	})
}

func (a *App) openArtifactsPickerForFocused() {
	rec, ok := a.focusedRecord()
	var paneID, taskID, scopeLabel string
	if ok {
		scopeLabel = rec.Title()
		switch rec.Kind {
		case "task":
			taskID = rec.ID
		case "pane":
			paneID = rec.ID
			taskID = rec.StringProp("taskId")
		default:
			paneID = rec.StringProp("paneId")
			taskID = rec.StringProp("taskId")
		}
	}
	arts := a.lib.artifactsForPaneOrTask(paneID, taskID)
	if len(arts) == 0 {
		// Fall back to all workspace signals so V is always useful!
		arts = a.lib.feedSignalFallback()
		scopeLabel = "All Workspace"
	}
	if len(arts) == 0 {
		a.ui.setStatus("No captured artifacts yet", false)
		return
	}
	byKey := map[string]domain.Record{}
	var items []picker.Item
	for _, art := range arts {
		key := art.Ref().String()
		byKey[key] = art
		detail := art.StringProp("status")
		if p := art.StringProp("path"); p != "" {
			detail = p
		} else if u := art.StringProp("url"); u != "" {
			detail = u
		} else if lang := art.StringProp("language"); lang != "" {
			detail = lang
		}
		icon, _, colName := a.ui.nounStyle(art.Kind, a.ui.currentPalette())
		items = append(items, picker.Item{
			ID:     key,
			Label:  pickerLabelForRecord(art),
			Badge:  icon + " " + strings.ToUpper(art.Kind),
			Detail: detail,
			Color:  colName,
		})
	}
	a.openPicker("Artifacts · "+truncateTitle(scopeLabel, 32), "Enter to open", items, func(chosen picker.Item) {
		if art, found := byKey[chosen.ID]; found {
			a.openFromPage(page.Open{Ref: art.Ref()})
		}
	})
}

func (a *App) loadComposerDraft() {
	if a.store == nil {
		return
	}
	rec, err := a.stored(context.Background(), domain.Ref{Kind: "draft", ID: "composer"})
	if err != nil {
		return
	}
	var history []string
	if hist, ok := rec.Props["history"].([]any); ok {
		for _, item := range hist {
			if s, ok := item.(string); ok {
				history = append(history, s)
			}
		}
	}
	a.composer.Load(rec.StringProp("text"), history)
}

func (a *App) saveComposerDraft() {
	if a.store == nil {
		return
	}
	ref := domain.Ref{Kind: "draft", ID: "composer"}
	draft := map[string]any{"title": "Feed Prompt Draft", "text": a.composer.Text(), "history": a.composer.History()}
	if rec, err := a.stored(context.Background(), ref); err == nil {
		a.textSoon(optimistic.Change{}.Follow(rec, draft))
	} else {
		a.textSoon(optimistic.Making(ref, draft))
	}
}

func (a *App) recordPromptHistory(text string) {
	a.composer.RecordHistory(text)
}

func (a *App) submitFeedPrompt() {
	text := strings.TrimSpace(a.stripPromptText(a.composer.Text()))
	if text != "" {
		// Always preserve in prompt history BEFORE attempting send/spawn so text can NEVER be lost.
		a.composer.RecordHistory(text)
	}

	if tgt := a.composer.Target(); tgt != "" {
		if text == "" {
			a.ui.setStatus("Nothing typed to send (clear Target with t p to launch a blank pane)", false)
			return
		}
		sendArgs := map[string]any{"id": tgt, "text": text}
		res, err := a.execute(context.Background(), "pane.send", sendArgs)
		if err != nil {
			// Target pane may have exited — KEEP the prompt intact and reset stale target!
			a.composer.SetTarget("")
			a.saveComposerDraft()
			a.ui.setStatus("Send failed ("+err.Error()+") — prompt kept! Press Enter to launch fresh pane", true)
			return
		}
		a.reloadCache()
		pid, turnID := replyResultPaneAndTurn("pane.send", sendArgs, res)
		a.advancePaneCardsToLatestTurn(cmp.Or(pid, tgt), turnID)
		a.composer.ResetAfterSubmit(true)
		a.tell(pageFeed, feed.ResetAfterSubmit())
		a.saveComposerDraft()
		a.ui.setStatus(res.Message, false)
		return
	}
	prof := a.promptProfile(text)
	projID, projCleared, _, taskCwd := a.feedEffectiveLaunchScope()
	cwd := cmp.Or(a.composer.Cwd(), taskCwd)
	if a.ui.feedPromptLaunchPickerEnabled() {
		subtitle := "New interactive agent session"
		if text != "" {
			subtitle = truncateTitle(text, 60)
		}
		a.openPromptLaunchDialog(form.LaunchAsk{
			Title:          "Launch Prompt",
			Subtitle:       subtitle,
			PromptPreview:  a.feedLaunchPromptPreview(text, prof.StringProp("harness")),
			ProfileID:      a.defaultLaunchProfileID(prof.ID, ""),
			ProjectID:      projID,
			ProjectCleared: projCleared,
			Cwd:            cwd,
		}, a.submitFeedPromptWith)
		return
	}
	a.submitFeedPromptWith(form.LaunchConfirmed{
		ProfileID:      prof.ID,
		ProjectID:      projID,
		ProjectCleared: projCleared,
		Cwd:            cwd,
	})
}
