package app

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/dispatch/redispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/ondone"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/feed"
	"ofam.dev/mabuchii/internal/page/form"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/promptbank"
	"ofam.dev/mabuchii/internal/store"
)

func (u *uiState) promptLaunchPickerEnabled() bool {
	return u.settingBool(store.SettingPromptLaunchPicker, true)
}

func (u *uiState) feedPromptLaunchPickerEnabled() bool {
	return u.promptLaunchPickerEnabled() && u.settingBool(store.SettingFeedPromptLaunchPicker, false)
}

func (o *overlays) activeLaunchPage() (*form.Launch, bool) {
	p, ok := o.openModalPage(overlayForm)
	lp, is := p.(*form.Launch)
	return lp, ok && is
}

func (a *App) launchOffLimitsMap() map[string]string {
	out := map[string]string{}
	ol := a.offLimits()
	for _, prof := range a.ui.cachedProfiles() {
		if prof.BoolProp("archived") {
			continue
		}
		if err := ol.CheckRecord(prof); err != nil {
			out[prof.ID] = err.Error()
		}
	}
	return out
}

func (a *App) defaultLaunchProfileID(explicitProfileID, harnessHint string) string {
	explicitProfileID = strings.TrimSpace(explicitProfileID)
	harnessHint = strings.TrimSpace(harnessHint)
	profs := a.ui.cachedProfiles()
	if explicitProfileID != "" {
		for _, p := range profs {
			if p.ID == explicitProfileID && !p.BoolProp("archived") {
				return p.ID
			}
		}
	}
	if harnessHint != "" {
		// Prefer the composer's selected profile when it already matches harnessHint.
		if compID := strings.TrimSpace(a.composer.Profile()); compID != "" {
			for _, p := range profs {
				if p.ID == compID && !p.BoolProp("archived") && strings.EqualFold(p.StringProp("harness"), harnessHint) {
					return p.ID
				}
			}
		}
		for _, p := range profs {
			if !p.BoolProp("archived") && strings.EqualFold(p.StringProp("harness"), harnessHint) {
				return p.ID
			}
		}
	}
	if compID := strings.TrimSpace(a.composer.Profile()); compID != "" {
		for _, p := range profs {
			if p.ID == compID && !p.BoolProp("archived") {
				return p.ID
			}
		}
	}
	defHarness := a.ui.defaultHarness()
	for _, p := range profs {
		if !p.BoolProp("archived") && strings.EqualFold(p.StringProp("harness"), defHarness) {
			return p.ID
		}
	}
	for _, p := range profs {
		if !p.BoolProp("archived") {
			return p.ID
		}
	}
	return ""
}

func (l *library) profileByID(id string) (domain.Record, bool) {
	id = strings.TrimSpace(id)
	if id == "" {
		return domain.Record{}, false
	}
	for _, p := range l.ui.cachedProfiles() {
		if p.ID == id {
			return p, true
		}
	}
	if l.store != nil {
		if rec, err := l.store.Get(context.Background(), domain.Ref{Kind: "profile", ID: id}); err == nil {
			return rec, true
		}
	}
	return domain.Record{}, false
}

func (l *library) resolveLaunchProjectID(explicit string, refs ...domain.Ref) string {
	if pid := strings.TrimSpace(explicit); pid != "" {
		return pid
	}
	for _, ref := range refs {
		if ref.IsZero() {
			continue
		}
		if ref.Kind == "project" {
			return ref.ID
		}
		if projs := l.projectsForRecord(ref); len(projs) > 0 {
			return projs[0].ID
		}
	}
	return l.ui.activeProjectID()
}

func (a *App) openPromptLaunchDialog(ask form.LaunchAsk, onConfirm func(form.LaunchConfirmed)) {
	if ask.OffLimits == nil {
		ask.OffLimits = a.launchOffLimitsMap()
	}
	if strings.TrimSpace(ask.ProfileID) == "" {
		ask.ProfileID = a.defaultLaunchProfileID("", "")
	}
	a.openDialog(overlayForm, form.LaunchSpec(ask), func(answer any) {
		switch ans := answer.(type) {
		case form.LaunchConfirmed:
			a.closeModal()
			if strings.TrimSpace(ans.ProfileID) != "" {
				a.composer.SetProfile(ans.ProfileID)
			}
			if onConfirm != nil {
				onConfirm(ans)
			}
		case form.LaunchCreate:
			a.openLaunchCreateForm(ans.Kind, ans.ProjectID)
		case form.LaunchCancelled:
			a.ui.setStatus("Launch cancelled", false)
		}
	})
}

// openLaunchCreateForm asks for a new profile, project or folder with the form that its noun has
// everywhere, and chooses what was saved.
func (a *App) openLaunchCreateForm(kind, projectID string) {
	lead, value := "", func(rec domain.Record) string { return rec.ID }
	var preset map[string]any
	if kind == "dir" {
		lead, value = "path", func(rec domain.Record) string { return rec.StringProp("path") }
		preset = map[string]any{"projectId": projectID}
	}
	a.createFormWith(kind, lead, preset, func(rec domain.Record) {
		a.reloadCache()
		a.tellOpenModal(form.SelectLaunchItem(kind, value(rec)))
	})
}

func (l *library) applyChosenLaunchArgs(dst map[string]any, chosen form.LaunchConfirmed) {
	if chosen.ProfileID != "" {
		dst["profileId"] = chosen.ProfileID
		if prof, ok := l.profileByID(chosen.ProfileID); ok {
			if h := strings.TrimSpace(prof.StringProp("harness")); h != "" {
				dst["harness"] = h
			}
			if m := strings.TrimSpace(prof.StringProp("model")); domain.NamesModel(m) && !strings.EqualFold(prof.StringProp("harness"), "shell") {
				dst["model"] = m
			} else {
				delete(dst, "model")
			}
		}
	}
	if chosen.ProjectCleared {
		delete(dst, "projectId")
		dst["withoutProject"] = true
	} else if chosen.ProjectID != "" {
		dst["projectId"] = chosen.ProjectID
	}
	if chosen.Cwd != "" {
		dst["cwd"] = chosen.Cwd
	}
}

func (a *App) launchOffLimitsNote() string {
	note, _ := a.offLimits().NewsSince("")
	return note
}

func appendLaunchOffLimitsNote(prompt, harness, command, note string) string {
	if note == "" || strings.TrimSpace(command) != "" || strings.EqualFold(strings.TrimSpace(harness), "shell") || strings.TrimSpace(prompt) == "" {
		return prompt
	}
	return strings.TrimRight(prompt, "\n") + "\n\n" + note
}

func (a *App) fixedLaunchPromptPreview(basePrompt, fallbackHarness string) func(form.LaunchPreviewInput) string {
	note := a.launchOffLimitsNote()
	return func(in form.LaunchPreviewInput) string {
		return appendLaunchOffLimitsNote(basePrompt, cmp.Or(in.Harness, fallbackHarness), "", note)
	}
}

func (a *App) feedLaunchPromptPreview(text, fallbackHarness string) func(form.LaunchPreviewInput) string {
	note := a.launchOffLimitsNote()
	var treeBlock string
	if text != "" {
		if taskID := a.composer.Task(); taskID != "" && a.store != nil {
			if tree, err := a.store.TaskTree(context.Background(), taskID); err == nil && len(tree) > 0 {
				treeBlock = store.FormatTaskTreePrompt(tree)
			}
		}
	}
	return func(in form.LaunchPreviewInput) string {
		h := cmp.Or(in.Harness, fallbackHarness, a.ui.defaultHarness())
		full := text
		if full != "" && treeBlock != "" && !strings.EqualFold(h, "shell") {
			full = full + "\n\n" + treeBlock
		}
		return appendLaunchOffLimitsNote(full, h, "", note)
	}
}

func (a *App) fallbackLaunchProject(projID string) (string, string) {
	if projID == "" {
		if envProj := domain.Env("PROJECT_ID"); envProj != "" && a.store != nil {
			if proj, err := a.stored(a.ctxBG(), domain.Ref{Kind: "project", ID: envProj}); err == nil {
				return proj.ID, proj.Title()
			}
		}
		return "", ""
	}
	if rec, ok := a.lib.storedRecord(domain.Ref{Kind: "project", ID: projID}); ok {
		return rec.ID, rec.Title()
	}
	if a.store != nil {
		if rec, err := a.stored(a.ctxBG(), domain.Ref{Kind: "project", ID: projID}); err == nil {
			return rec.ID, rec.Title()
		}
	}
	return projID, projID
}

func (a *App) launchDialogForSpawn(preset map[string]any) {
	base := maps.Clone(preset)
	if base == nil {
		base = map[string]any{}
	}
	profHint := domain.FormatValue(base["profileId"])
	harnessHint := domain.FormatValue(base["harness"])
	projID := a.lib.resolveLaunchProjectID(domain.FormatValue(base["projectId"]))
	cwd := domain.FormatValue(base["cwd"])
	promptText := domain.FormatValue(base["prompt"])
	cmdOverride := domain.FormatValue(base["command"])
	offLimitsNote := a.launchOffLimitsNote()
	title := "Spawn Agent Pane"
	if t := strings.TrimSpace(domain.FormatValue(base["title"])); t != "" {
		title = "Launch · " + truncateTitle(t, 36)
	}
	subtitle := "Select agent profile, project & working directory"
	if strings.TrimSpace(promptText) != "" {
		subtitle = truncateTitle(strings.TrimSpace(promptText), 60)
	}
	a.openPromptLaunchDialog(form.LaunchAsk{
		Title:    title,
		Subtitle: subtitle,
		Prompt:   promptText,
		PromptPreview: func(in form.LaunchPreviewInput) string {
			return appendLaunchOffLimitsNote(strings.TrimSpace(in.Prompt), cmp.Or(in.Harness, harnessHint, a.ui.defaultHarness()), cmdOverride, offLimitsNote)
		},
		AllowPromptEdit: true,
		ProfileID:       a.defaultLaunchProfileID(profHint, harnessHint),
		ProjectID:       projID,
		Cwd:             cwd,
	}, func(chosen form.LaunchConfirmed) {
		callArgs := maps.Clone(base)
		a.lib.applyChosenLaunchArgs(callArgs, chosen)
		callArgs["prompt"] = chosen.Prompt
		a.confirmOrRunAction("pane.spawn", callArgs)
	})
}

func (a *App) openNewPromptDialog(args map[string]any) {
	base := map[string]any{}
	for _, key := range []string{"profileId", "harness", "projectId", "cwd", "taskId", "title"} {
		if v := strings.TrimSpace(domain.FormatValue(args[key])); v != "" {
			base[key] = v
		}
	}
	if rawPrompt := domain.FormatValue(args["prompt"]); rawPrompt != "" {
		base["prompt"] = rawPrompt
	}
	if base["projectId"] == nil {
		if rec, ok := a.focusedRecord(); ok {
			if rec.Kind == "project" {
				base["projectId"] = rec.ID
			} else if projs := a.lib.projectsForRecord(rec.Ref()); len(projs) > 0 {
				base["projectId"] = projs[0].ID
			} else if tid := rec.StringProp("taskId"); tid != "" {
				if projs := a.lib.projectsForRecord(domain.Ref{Kind: "task", ID: tid}); len(projs) > 0 {
					base["projectId"] = projs[0].ID
				}
			}
		}
	}
	profHint := domain.FormatValue(base["profileId"])
	harnessHint := domain.FormatValue(base["harness"])
	projID := a.lib.resolveLaunchProjectID(domain.FormatValue(base["projectId"]))
	cwd := domain.FormatValue(base["cwd"])
	promptText := domain.FormatValue(base["prompt"])
	offLimitsNote := a.launchOffLimitsNote()
	title := "New Prompt"
	if t := strings.TrimSpace(domain.FormatValue(base["title"])); t != "" {
		title = "New Prompt · " + truncateTitle(t, 34)
	}
	subtitle := "Compose a prompt and choose agent profile, project & directory"
	if strings.TrimSpace(promptText) != "" {
		subtitle = truncateTitle(strings.TrimSpace(promptText), 60)
	}
	a.openPromptLaunchDialog(form.LaunchAsk{
		Title:    title,
		Subtitle: subtitle,
		Prompt:   promptText,
		PromptPreview: func(in form.LaunchPreviewInput) string {
			return appendLaunchOffLimitsNote(strings.TrimSpace(in.Prompt), cmp.Or(in.Harness, harnessHint, a.ui.defaultHarness()), "", offLimitsNote)
		},
		AllowPromptEdit: true,
		ProfileID:       a.defaultLaunchProfileID(profHint, harnessHint),
		ProjectID:       projID,
		Cwd:             cwd,
	}, func(chosen form.LaunchConfirmed) {
		callArgs := maps.Clone(base)
		a.lib.applyChosenLaunchArgs(callArgs, chosen)
		callArgs["prompt"] = chosen.Prompt
		a.confirmOrRunAction("pane.spawn", callArgs)
	})
}

func (a *App) handleTaskDispatchUI(rec domain.Record, args map[string]any) bool {
	if strings.TrimSpace(domain.FormatValue(args["redispatchMode"])) == "" && a.dispatcher != nil {
		if existing, active := a.dispatcher.ActiveTaskPane(a.ctxBG(), rec.ID); active {
			base := maps.Clone(args)
			a.openPicker("Task Already Dispatched", "Choose how to handle the active agent on "+truncateTitle(rec.Title(), 38),
				promptbank.RedispatchItems(cmp.Or(existing.Title, existing.Harness)), func(chosen picker.Item) {
					callArgs := maps.Clone(base)
					if callArgs == nil {
						callArgs = map[string]any{}
					}
					callArgs["id"], callArgs["redispatchMode"] = rec.ID, chosen.ID
					if chosen.ID == "spawn" && a.ui.promptLaunchPickerEnabled() && strings.TrimSpace(domain.FormatValue(callArgs["profileId"])) == "" {
						a.launchDialogForTaskDispatch(rec, callArgs)
						return
					}
					a.confirmOrRunAction("task.dispatch_agent", callArgs)
				})
			return true
		}
	}
	if a.ui.promptLaunchPickerEnabled() && strings.TrimSpace(domain.FormatValue(args["profileId"])) == "" {
		a.launchDialogForTaskDispatch(rec, args)
		return true
	}
	return false
}

func (a *App) launchDialogForTaskDispatch(rec domain.Record, args map[string]any) {
	base := maps.Clone(args)
	if base == nil {
		base = map[string]any{}
	}
	base["id"] = rec.ID
	harnessHint := cmp.Or(domain.FormatValue(base["harness"]), rec.StringProp("harness"), a.ui.defaultHarness())
	profID := a.defaultLaunchProfileID(domain.FormatValue(base["profileId"]), harnessHint)
	projID := a.lib.resolveLaunchProjectID(domain.FormatValue(base["projectId"]), rec.Ref())
	cwd := cmp.Or(domain.FormatValue(base["cwd"]), rec.StringProp("cwd"))
	promptText := domain.FormatValue(base["prompt"])
	tree := []domain.Record{rec}
	if a.store != nil {
		if fetched, err := a.store.TaskTree(a.ctxBG(), rec.ID); err == nil && len(fetched) > 0 {
			tree = fetched
		}
	}
	var existing mux.PaneInfo
	var hasActive bool
	if a.dispatcher != nil {
		existing, hasActive = a.dispatcher.ActiveTaskPane(a.ctxBG(), rec.ID)
	}
	fallbackProjID, fallbackProjTitle := a.fallbackLaunchProject(projID)
	offLimitsNote := a.launchOffLimitsNote()
	a.openPromptLaunchDialog(form.LaunchAsk{
		Title:    "Dispatch · " + truncateTitle(rec.Title(), 30),
		Subtitle: "Task: " + truncateTitle(rec.Title(), 52),
		Prompt:   promptText,
		PromptPreview: func(in form.LaunchPreviewInput) string {
			pID, pTitle := in.ProjectID, in.ProjectTitle
			if pID == "" && !in.ProjectCleared {
				pID, pTitle = fallbackProjID, fallbackProjTitle
			}
			od := ondone.Resolve(a.ctxBG(), a.store, ondone.Query{
				TaskID:    tree[0].ID,
				LaneID:    tree[0].StringProp("laneId"),
				ProjectID: pID,
				Cwd:       cmp.Or(in.Cwd, cwd),
			})
			prompt, _, _ := redispatch.FormatSpawnPrompt(tree[0], tree, existing, hasActive, strings.TrimSpace(in.Prompt), pID, pTitle, od.Guidance)
			return appendLaunchOffLimitsNote(prompt, cmp.Or(in.Harness, harnessHint), "", offLimitsNote)
		},
		AllowPromptEdit: true,
		ProfileID:       profID,
		ProjectID:       projID,
		Cwd:             cwd,
	}, func(chosen form.LaunchConfirmed) {
		callArgs := maps.Clone(base)
		a.lib.applyChosenLaunchArgs(callArgs, chosen)
		callArgs["prompt"] = chosen.Prompt
		a.confirmOrRunAction("task.dispatch_agent", callArgs)
	})
}

func (a *App) handleChecklistDispatchUI(rec domain.Record, args map[string]any) bool {
	if strings.TrimSpace(domain.FormatValue(args["paneId"])) != "" {
		return false
	}
	if a.ui.promptLaunchPickerEnabled() && strings.TrimSpace(domain.FormatValue(args["profileId"])) == "" {
		a.launchDialogForChecklistDispatch(rec, args)
		return true
	}
	return false
}

func (a *App) launchDialogForChecklistDispatch(rec domain.Record, args map[string]any) {
	base := maps.Clone(args)
	if base == nil {
		base = map[string]any{}
	}
	base["id"] = rec.ID
	harnessHint := cmp.Or(domain.FormatValue(base["harness"]), rec.StringProp("harness"), a.ui.defaultHarness())
	profID := a.defaultLaunchProfileID(domain.FormatValue(base["profileId"]), harnessHint)
	projID := a.lib.resolveLaunchProjectID(domain.FormatValue(base["projectId"]), rec.Ref(), domain.Ref{Kind: "task", ID: rec.StringProp("taskId")})
	cwd := cmp.Or(domain.FormatValue(base["cwd"]), rec.StringProp("cwd"))
	instructions := domain.FormatValue(base["instructions"])
	offLimitsNote := a.launchOffLimitsNote()
	title := cmp.Or(strings.TrimSpace(rec.Title()), "Checklist")
	a.openPromptLaunchDialog(form.LaunchAsk{
		Title:    "Dispatch · " + truncateTitle(title, 30),
		Subtitle: "Checklist: " + truncateTitle(title, 52),
		Prompt:   instructions,
		PromptPreview: func(in form.LaunchPreviewInput) string {
			prompt := dispatch.ChecklistDispatchPrompt(a.ctxBG(), a.store, rec, strings.TrimSpace(in.Prompt))
			return appendLaunchOffLimitsNote(prompt, cmp.Or(in.Harness, harnessHint), "", offLimitsNote)
		},
		AllowPromptEdit: true,
		ProfileID:       profID,
		ProjectID:       projID,
		Cwd:             cwd,
	}, func(chosen form.LaunchConfirmed) {
		callArgs := maps.Clone(base)
		a.lib.applyChosenLaunchArgs(callArgs, chosen)
		callArgs["instructions"] = chosen.Prompt
		a.confirmOrRunAction("checklist.dispatch_agent", callArgs)
	})
}

func (a *App) taskSendPromptWillSpawn(args map[string]any) bool {
	if domain.Truthy(args["spawnNew"]) {
		return true
	}
	if strings.TrimSpace(domain.FormatValue(args["paneId"])) != "" {
		return false
	}
	taskID := strings.TrimSpace(domain.FormatValue(args["id"]))
	if taskID == "" || a.store == nil {
		return false
	}
	tree, err := a.store.TaskTree(context.Background(), taskID)
	if err != nil || len(tree) == 0 {
		return false
	}
	if a.mux == nil {
		return true
	}
	raw := a.mux.List()
	enriched := make([]mux.PaneInfo, len(raw))
	for i, p := range raw {
		enriched[i] = a.lib.enrichPaneInfo(p)
	}
	return dispatch.TaskPromptTarget(tree, enriched) == ""
}

func (a *App) launchDialogForTaskSendPrompt(args map[string]any, origin page.Page) {
	base := maps.Clone(args)
	if base == nil {
		base = map[string]any{}
	}
	taskID := domain.FormatValue(base["id"])
	var taskRec domain.Record
	if a.store != nil && taskID != "" {
		if r, err := a.stored(context.Background(), domain.Ref{Kind: "task", ID: taskID}); err == nil {
			taskRec = r
		}
	}
	harnessHint := cmp.Or(domain.FormatValue(base["harness"]), taskRec.StringProp("harness"), a.ui.defaultHarness())
	profID := a.defaultLaunchProfileID(domain.FormatValue(base["profileId"]), harnessHint)
	projID := a.lib.resolveLaunchProjectID(domain.FormatValue(base["projectId"]), taskRec.Ref())
	cwd := cmp.Or(domain.FormatValue(base["cwd"]), taskRec.StringProp("cwd"))
	text := domain.FormatValue(base["text"])
	title := "Send Task Prompt"
	if taskRec.Title() != "" {
		title = "Send Prompt · " + truncateTitle(taskRec.Title(), 32)
	}
	offLimitsNote := a.launchOffLimitsNote()
	a.openPromptLaunchDialog(form.LaunchAsk{
		Title:    title,
		Subtitle: truncateTitle(strings.TrimSpace(text), 60),
		Prompt:   text,
		PromptPreview: func(in form.LaunchPreviewInput) string {
			return appendLaunchOffLimitsNote(strings.TrimSpace(in.Prompt), cmp.Or(in.Harness, harnessHint), "", offLimitsNote)
		},
		AllowPromptEdit: true,
		PromptRequired:  true,
		ProfileID:       profID,
		ProjectID:       projID,
		Cwd:             cwd,
	}, func(chosen form.LaunchConfirmed) {
		err := a.launchTaskPrompt(taskRec, chosen)
		a.refreshCacheIfNeeded()
		if origin != nil {
			a.do(origin, page.Finished{Action: "task.send_prompt", Text: chosen.Prompt, Err: err})
		}
	})
}

// launchTaskPrompt delegates to task.send_prompt with the chosen profile/project/cwd
// and spawnNew=true so spawning, status transition, and history stay in one backend SSOT.
func (a *App) launchTaskPrompt(task domain.Record, chosen form.LaunchConfirmed) error {
	args := map[string]any{
		"id":       task.ID,
		"text":     chosen.Prompt,
		"spawnNew": true,
	}
	a.lib.applyChosenLaunchArgs(args, chosen)
	return a.runAction("task.send_prompt", args)
}

// handleCatalogLaunchUI is the single data-driven Launch Picker gate for every catalog
// action declaring Launch != "" (plus task.send_prompt when spawning a new pane).
func (a *App) handleCatalogLaunchUI(actionID string, rec domain.Record, ok bool, args map[string]any) bool {
	if actionID == "pane.spawn" {
		a.openSpawnDialogWith(args)
		return true
	}
	if actionID == "task.send_prompt" {
		if a.ui.promptLaunchPickerEnabled() && strings.TrimSpace(domain.FormatValue(args["text"])) != "" && a.taskSendPromptWillSpawn(args) {
			a.launchDialogForTaskSendPrompt(args, nil)
			return true
		}
		return false
	}
	sp, hasSpec := a.catalog.Get(actionID)
	if !hasSpec || sp.Launch == "" {
		return false
	}
	switch actionID {
	case "task.dispatch_agent":
		if ok && rec.Kind == "task" && a.handleTaskDispatchUI(rec, args) {
			return true
		}
		if ok && rec.Kind == "checklist" && a.handleChecklistDispatchUI(rec, args) {
			return true
		}
		return false
	case "checklist.dispatch_agent":
		target, hasTarget := a.resolveLaunchTarget("checklist", rec, ok, args)
		return hasTarget && a.handleChecklistDispatchUI(target, args)
	case "pr.review":
		target, hasTarget := a.resolveLaunchTarget("pr", rec, ok, args)
		if hasTarget && a.ui.promptLaunchPickerEnabled() && strings.TrimSpace(domain.FormatValue(args["profileId"])) == "" {
			a.launchDialogForPRReview(target, args)
			return true
		}
		return false
	case "link.summarize":
		target, hasTarget := a.resolveLaunchTarget("link", rec, ok, args)
		if hasTarget && a.ui.promptLaunchPickerEnabled() && strings.TrimSpace(domain.FormatValue(args["profileId"])) == "" {
			a.launchDialogForLinkSummarize(target, args)
			return true
		}
		return false
	}
	if !a.ui.promptLaunchPickerEnabled() ||
		strings.TrimSpace(domain.FormatValue(args["profileId"])) != "" ||
		strings.TrimSpace(domain.FormatValue(args["paneId"])) != "" {
		return false
	}
	target, hasTarget := a.resolveLaunchTarget(sp.Noun, rec, ok, args)
	if sp.Noun != "" && !hasTarget {
		return false
	}
	a.launchDialogForAction(sp, target, args)
	return true
}

func (a *App) resolveLaunchTarget(kind string, rec domain.Record, ok bool, args map[string]any) (domain.Record, bool) {
	if ok && (kind == "" || rec.Kind == kind) {
		return rec, true
	}
	if id := strings.TrimSpace(domain.FormatValue(args["id"])); id != "" && kind != "" && a.store != nil {
		if fetched, err := a.stored(a.ctxBG(), domain.Ref{Kind: kind, ID: id}); err == nil {
			return fetched, true
		}
	}
	return domain.Record{}, false
}

func launchPromptParam(sp catalog.ActionSpec) (name string, required bool) {
	for _, want := range []string{"question", "instructions", "note", "prompt"} {
		if i := slices.IndexFunc(sp.Params, func(p catalog.ParamSpec) bool { return p.Name == want }); i >= 0 {
			return sp.Params[i].Name, sp.Params[i].Required
		}
	}
	return "", false
}

func (a *App) launchDialogForAction(sp catalog.ActionSpec, rec domain.Record, args map[string]any) {
	base := maps.Clone(args)
	if base == nil {
		base = map[string]any{}
	}
	if !rec.Ref().IsZero() && strings.TrimSpace(domain.FormatValue(base["id"])) == "" {
		base["id"] = rec.ID
	}
	promptKey, promptReq := launchPromptParam(sp)
	profHint := domain.FormatValue(base["profileId"])
	if profHint == "" && rec.Kind == "profile" {
		profHint = rec.ID
	} else if profHint == "" {
		profHint = rec.StringProp("profileId")
	}
	harnessHint := cmp.Or(domain.FormatValue(base["harness"]), rec.StringProp("harness"), a.ui.defaultHarness())
	projID := a.lib.resolveLaunchProjectID(
		domain.FormatValue(base["projectId"]),
		rec.Ref(),
		domain.Ref{Kind: "task", ID: rec.StringProp("taskId")},
		domain.Ref{Kind: "project", ID: rec.StringProp("projectId")},
	)
	cwd := cmp.Or(domain.FormatValue(base["cwd"]), rec.StringProp("cwd"), rec.StringProp("path"))
	title := cmp.Or(sp.Title, sp.ID)
	if recTitle := strings.TrimSpace(rec.Title()); recTitle != "" {
		title = truncateTitle(title, 20) + " · " + truncateTitle(recTitle, 28)
	}
	subtitle := truncateTitle(cmp.Or(rec.Title(), sp.Description), 60)
	offLimitsNote := a.launchOffLimitsNote()
	ask := form.LaunchAsk{
		Title:           title,
		Subtitle:        subtitle,
		AllowPromptEdit: promptKey != "",
		PromptRequired:  promptReq,
		ProfileID:       a.defaultLaunchProfileID(profHint, harnessHint),
		ProjectID:       projID,
		Cwd:             cwd,
	}
	if promptKey != "" {
		ask.Prompt = domain.FormatValue(base[promptKey])
		ask.PromptPreview = func(in form.LaunchPreviewInput) string {
			return appendLaunchOffLimitsNote(strings.TrimSpace(in.Prompt), cmp.Or(in.Harness, harnessHint), "", offLimitsNote)
		}
	} else if rec.Kind == "turn" {
		ask.PromptPreview = a.fixedLaunchPromptPreview(strings.TrimSpace(rec.StringProp("prompt")), harnessHint)
	}
	a.openPromptLaunchDialog(ask, func(chosen form.LaunchConfirmed) {
		callArgs := maps.Clone(base)
		a.lib.applyChosenLaunchArgs(callArgs, chosen)
		if promptKey != "" && (strings.TrimSpace(chosen.Prompt) != "" || promptReq) {
			callArgs[promptKey] = chosen.Prompt
		}
		a.confirmOrRunAction(sp.ID, callArgs)
	})
}

func (a *App) launchDialogForPRReview(rec domain.Record, args map[string]any) {
	base := maps.Clone(args)
	if base == nil {
		base = map[string]any{}
	}
	base["id"] = rec.ID
	harnessHint := cmp.Or(domain.FormatValue(base["harness"]), a.ui.defaultHarness())
	projID := a.lib.resolveLaunchProjectID(domain.FormatValue(base["projectId"]), rec.Ref(), domain.Ref{Kind: "task", ID: rec.StringProp("taskId")})
	cwd := domain.FormatValue(base["cwd"])
	a.openPromptLaunchDialog(form.LaunchAsk{
		Title:         "Review PR #" + cmp.Or(rec.StringProp("number"), rec.ID),
		Subtitle:      truncateTitle(rec.Title(), 60),
		PromptPreview: a.fixedLaunchPromptPreview(dispatch.PRReviewPrompt(rec), harnessHint),
		ProfileID:     a.defaultLaunchProfileID(domain.FormatValue(base["profileId"]), harnessHint),
		ProjectID:     projID,
		Cwd:           cwd,
	}, func(chosen form.LaunchConfirmed) {
		callArgs := maps.Clone(base)
		a.lib.applyChosenLaunchArgs(callArgs, chosen)
		a.confirmOrRunAction("pr.review", callArgs)
	})
}

func (a *App) launchDialogForLinkSummarize(rec domain.Record, args map[string]any) {
	base := maps.Clone(args)
	if base == nil {
		base = map[string]any{}
	}
	base["id"] = rec.ID
	harnessHint := cmp.Or(domain.FormatValue(base["harness"]), a.ui.defaultHarness())
	projID := a.lib.resolveLaunchProjectID(domain.FormatValue(base["projectId"]), rec.Ref(), domain.Ref{Kind: "task", ID: rec.StringProp("taskId")})
	cwd := domain.FormatValue(base["cwd"])
	a.openPromptLaunchDialog(form.LaunchAsk{
		Title:         "Summarize Link · " + truncateTitle(rec.Title(), 28),
		Subtitle:      truncateTitle(rec.StringProp("url"), 60),
		PromptPreview: a.fixedLaunchPromptPreview(dispatch.LinkSummarizePrompt(rec), harnessHint),
		ProfileID:     a.defaultLaunchProfileID(domain.FormatValue(base["profileId"]), harnessHint),
		ProjectID:     projID,
		Cwd:           cwd,
	}, func(chosen form.LaunchConfirmed) {
		callArgs := maps.Clone(base)
		a.lib.applyChosenLaunchArgs(callArgs, chosen)
		a.confirmOrRunAction("link.summarize", callArgs)
	})
}

func (a *App) runPageAction(p page.Page, e page.Run) {
	if e.Action == "task.send_prompt" && a.ui.promptLaunchPickerEnabled() && a.taskSendPromptWillSpawn(e.Args) {
		a.launchDialogForTaskSendPrompt(e.Args, p)
		return
	}
	if sp, ok := a.catalog.Get(e.Action); ok && sp.Launch == "agent" &&
		strings.TrimSpace(domain.FormatValue(e.Args["profileId"])) == "" &&
		strings.TrimSpace(domain.FormatValue(e.Args["harness"])) == "" &&
		strings.TrimSpace(domain.FormatValue(e.Args["paneId"])) == "" {
		rec, hasRec := a.focusedRecord()
		if a.handleCatalogLaunchUI(e.Action, rec, hasRec, e.Args) {
			return
		}
	}
	if e.Action == "lane.archive_finished" || isUndoConfirmAction(e.Action) {
		a.confirmOrRunAction(e.Action, e.Args)
		return
	}
	err := a.runAction(e.Action, e.Args)
	if strings.HasPrefix(e.Action, "audio.") || strings.HasPrefix(e.Action, "media.") {
		a.triggerAudioRefreshNow()
	}
	a.refreshCacheIfNeeded()
	a.do(p, page.Finished{Action: e.Action, Err: err})
}

func (a *App) askPageAction(e page.Ask) {
	if e.Action == "pane.spawn" && a.ui.promptLaunchPickerEnabled() {
		a.launchDialogForSpawn(e.Args)
		return
	}
	a.actionForm(e.Action, e.Args)
}

func (a *App) submitFeedPromptWith(chosen form.LaunchConfirmed) {
	text := strings.TrimSpace(a.stripPromptText(a.composer.Text()))
	if text != "" {
		a.composer.RecordHistory(text)
	}
	prof := a.activeProfile()
	if rec, ok := a.lib.profileByID(chosen.ProfileID); ok {
		prof = rec
	}
	if err := a.offLimits().CheckRecord(prof); err != nil {
		a.saveComposerDraft()
		a.ui.setStatus(err.Error()+" The prompt is kept", true)
		return
	}
	harness := prof.StringProp("harness")
	if harness == "" {
		harness = a.ui.defaultHarness()
	}
	taskID := a.composer.Task()
	fullPrompt := text
	if text != "" && taskID != "" && !strings.EqualFold(harness, "shell") {
		if tree, err := a.store.TaskTree(context.Background(), taskID); err == nil && len(tree) > 0 {
			fullPrompt = text + "\n\n" + store.FormatTaskTreePrompt(tree)
		}
	}
	paneTitle := prof.Title()
	if taskID != "" {
		paneTitle = truncateTitle(a.ui.taskTitleByID(taskID), 24)
	} else if text != "" {
		paneTitle = truncateTitle(text, 24)
	}
	spawnArgs := map[string]any{
		"harness": harness,
		"title":   paneTitle,
		"taskId":  taskID,
		"prompt":  fullPrompt,
	}
	if prof.ID != "" {
		spawnArgs["profileId"] = prof.ID
	}
	if model := prof.StringProp("model"); domain.NamesModel(model) && !strings.EqualFold(harness, "shell") {
		spawnArgs["model"] = model
	}
	if chosen.ProjectCleared {
		spawnArgs["withoutProject"] = true
	} else if chosen.ProjectID != "" {
		spawnArgs["projectId"] = chosen.ProjectID
	} else if activeProj := a.ui.activeProjectID(); activeProj != "" && taskID == "" {
		spawnArgs["projectId"] = activeProj
	}
	if chosen.Cwd != "" {
		spawnArgs["cwd"] = chosen.Cwd
	}
	res, err := a.execute(context.Background(), "pane.spawn", spawnArgs)
	if err != nil {
		a.saveComposerDraft()
		a.ui.setStatus("Agent spawn failed ("+err.Error()+") — prompt kept in composer", true)
		return
	}
	a.composer.ResetAfterSubmit(text != "")
	if text != "" {
		a.saveComposerDraft()
	}
	a.tell(pageFeed, feed.ResetAfterSubmit())
	a.ui.setStatus(res.Message, false)
}
