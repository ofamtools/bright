package app

import (
	"cmp"
	"context"
	"maps"
	"strings"

	"bright/internal/dispatch"
	"bright/internal/domain"
	"bright/internal/mux"
	"bright/internal/page"
	"bright/internal/page/feed"
	"bright/internal/page/form"
	"bright/internal/store"
)

func (a *App) promptLaunchPickerEnabled() bool {
	return a.settingBool(store.SettingPromptLaunchPicker, true)
}

func (a *App) activeLaunchPage() (*form.Launch, bool) {
	if a.ui.currentOverlay() != overlayForm {
		return nil, false
	}
	p, ok := a.hosted.modal(overlayForm)
	if !ok {
		return nil, false
	}
	lp, ok := p.(*form.Launch)
	return lp, ok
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
	defHarness := a.defaultHarness()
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

func (a *App) profileByID(id string) (domain.Record, bool) {
	id = strings.TrimSpace(id)
	if id == "" {
		return domain.Record{}, false
	}
	for _, p := range a.ui.cachedProfiles() {
		if p.ID == id {
			return p, true
		}
	}
	if a.store != nil {
		if rec, err := a.store.Get(context.Background(), domain.Ref{Kind: "profile", ID: id}); err == nil {
			return rec, true
		}
	}
	return domain.Record{}, false
}

func (a *App) resolveLaunchProjectID(explicit string, refs ...domain.Ref) string {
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
		if projs := a.projectsForRecord(ref); len(projs) > 0 {
			return projs[0].ID
		}
	}
	return a.activeProjectID()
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
			a.setStatus("Launch cancelled", false)
		}
	})
}

func (a *App) openLaunchCreateForm(kind, projectID string) {
	switch kind {
	case "profile":
		a.createFormWithCallback("profile", nil, func(rec domain.Record) {
			a.reloadCache()
			a.tellOpenModal(form.SelectLaunchItem("profile", rec.ID))
		})
	case "project":
		a.createFormWithCallback("project", nil, func(rec domain.Record) {
			a.reloadCache()
			a.tellOpenModal(form.SelectLaunchItem("project", rec.ID))
		})
	case "dir":
		fields := []form.Field{
			{Name: "path", Label: "Path", Type: domain.PropPath},
			{Name: "title", Label: "Title", Type: domain.PropString},
			{Name: "description", Label: "Description", Type: domain.PropText},
			{Name: "projectId", Label: "Project", Type: domain.PropRef, TargetKind: "project", Value: projectID},
		}
		a.beginDraft("New Directory (cwd)", fields, map[string]bool{"path": true}, nil, func(values map[string]any) {
			rawPath := strings.TrimSpace(domain.FormatValue(values["path"]))
			if rawPath == "" {
				a.setStatus("Directory path is required", true)
				return
			}
			pid := strings.TrimSpace(domain.FormatValue(values["projectId"]))
			if pid != "" {
				callArgs := map[string]any{"id": pid, "path": rawPath}
				if t := strings.TrimSpace(domain.FormatValue(values["title"])); t != "" {
					callArgs["title"] = t
				}
				if d := strings.TrimSpace(domain.FormatValue(values["description"])); d != "" {
					callArgs["description"] = d
				}
				res, err := a.dispatcher.Execute(context.Background(), "project.add_dir", callArgs)
				if err != nil {
					a.setStatus(err.Error(), true)
					return
				}
				a.reloadCache()
				if dirRec, ok := res.Data.(domain.Record); ok && dirRec.StringProp("path") != "" {
					rawPath = dirRec.StringProp("path")
				}
				a.setStatus(res.Message, false)
				a.tellOpenModal(form.SelectLaunchItem("dir", rawPath))
				return
			}
			props := map[string]any{"path": rawPath}
			if t := strings.TrimSpace(domain.FormatValue(values["title"])); t != "" {
				props["title"] = t
			}
			if d := strings.TrimSpace(domain.FormatValue(values["description"])); d != "" {
				props["description"] = d
			}
			res, err := a.dispatcher.Execute(context.Background(), "record.create", map[string]any{"kind": "dir", "props": props})
			if err != nil {
				a.setStatus(err.Error(), true)
				return
			}
			a.reloadCache()
			a.setStatus(res.Message, false)
			a.tellOpenModal(form.SelectLaunchItem("dir", rawPath))
		})
	}
}

func (a *App) applyChosenLaunchArgs(dst map[string]any, chosen form.LaunchConfirmed) {
	if chosen.ProfileID != "" {
		dst["profileId"] = chosen.ProfileID
		if prof, ok := a.profileByID(chosen.ProfileID); ok {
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
	if chosen.ProjectID != "" {
		dst["projectId"] = chosen.ProjectID
	}
	if chosen.Cwd != "" {
		dst["cwd"] = chosen.Cwd
	}
}

func (a *App) launchDialogForSpawn(preset map[string]any) {
	base := maps.Clone(preset)
	if base == nil {
		base = map[string]any{}
	}
	profHint := domain.FormatValue(base["profileId"])
	harnessHint := domain.FormatValue(base["harness"])
	projID := a.resolveLaunchProjectID(domain.FormatValue(base["projectId"]))
	cwd := domain.FormatValue(base["cwd"])
	promptText := domain.FormatValue(base["prompt"])
	title := "Spawn Agent Pane"
	if t := strings.TrimSpace(domain.FormatValue(base["title"])); t != "" {
		title = "Launch · " + truncateTitle(t, 36)
	}
	subtitle := "Select agent profile, project & working directory"
	if strings.TrimSpace(promptText) != "" {
		subtitle = truncateTitle(strings.TrimSpace(promptText), 60)
	}
	a.openPromptLaunchDialog(form.LaunchAsk{
		Title:           title,
		Subtitle:        subtitle,
		Prompt:          promptText,
		AllowPromptEdit: true,
		ProfileID:       a.defaultLaunchProfileID(profHint, harnessHint),
		ProjectID:       projID,
		Cwd:             cwd,
	}, func(chosen form.LaunchConfirmed) {
		callArgs := maps.Clone(base)
		a.applyChosenLaunchArgs(callArgs, chosen)
		if strings.TrimSpace(chosen.Prompt) != "" {
			callArgs["prompt"] = chosen.Prompt
		}
		a.confirmOrRunAction("pane.spawn", callArgs)
	})
}

func (a *App) launchDialogForTaskDispatch(rec domain.Record, args map[string]any) {
	base := maps.Clone(args)
	if base == nil {
		base = map[string]any{}
	}
	base["id"] = rec.ID
	harnessHint := cmp.Or(domain.FormatValue(base["harness"]), rec.StringProp("harness"), a.defaultHarness())
	profID := a.defaultLaunchProfileID(domain.FormatValue(base["profileId"]), harnessHint)
	projID := a.resolveLaunchProjectID(domain.FormatValue(base["projectId"]), rec.Ref())
	cwd := cmp.Or(domain.FormatValue(base["cwd"]), rec.StringProp("cwd"))
	promptText := domain.FormatValue(base["prompt"])
	a.openPromptLaunchDialog(form.LaunchAsk{
		Title:           "Dispatch Agent · " + truncateTitle(rec.Title(), 30),
		Subtitle:        "Task: " + truncateTitle(rec.Title(), 52),
		Prompt:          promptText,
		AllowPromptEdit: true,
		ProfileID:       profID,
		ProjectID:       projID,
		Cwd:             cwd,
	}, func(chosen form.LaunchConfirmed) {
		callArgs := maps.Clone(base)
		a.applyChosenLaunchArgs(callArgs, chosen)
		if strings.TrimSpace(chosen.Prompt) != "" {
			callArgs["prompt"] = chosen.Prompt
		}
		a.confirmOrRunAction("task.dispatch_agent", callArgs)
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
		enriched[i] = a.enrichPaneInfo(p)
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
		if r, err := a.store.Get(context.Background(), domain.Ref{Kind: "task", ID: taskID}); err == nil {
			taskRec = r
		}
	}
	harnessHint := cmp.Or(domain.FormatValue(base["harness"]), taskRec.StringProp("harness"), a.defaultHarness())
	profID := a.defaultLaunchProfileID(domain.FormatValue(base["profileId"]), harnessHint)
	projID := a.resolveLaunchProjectID(domain.FormatValue(base["projectId"]), taskRec.Ref())
	cwd := cmp.Or(domain.FormatValue(base["cwd"]), taskRec.StringProp("cwd"))
	text := domain.FormatValue(base["text"])
	title := "Send Task Prompt"
	if taskRec.Title() != "" {
		title = "Send Prompt · " + truncateTitle(taskRec.Title(), 32)
	}
	a.openPromptLaunchDialog(form.LaunchAsk{
		Title:           title,
		Subtitle:        truncateTitle(strings.TrimSpace(text), 60),
		Prompt:          text,
		AllowPromptEdit: true,
		ProfileID:       profID,
		ProjectID:       projID,
		Cwd:             cwd,
	}, func(chosen form.LaunchConfirmed) {
		callArgs := maps.Clone(base)
		a.applyChosenLaunchArgs(callArgs, chosen)
		if strings.TrimSpace(chosen.Prompt) != "" {
			callArgs["text"] = chosen.Prompt
		}
		err := a.runAction("task.send_prompt", callArgs)
		a.refreshCacheIfNeeded()
		if origin != nil {
			a.do(origin, page.Finished{Action: "task.send_prompt", Err: err})
		}
	})
}

func (a *App) launchDialogForPRReview(rec domain.Record, args map[string]any) {
	base := maps.Clone(args)
	if base == nil {
		base = map[string]any{}
	}
	base["id"] = rec.ID
	harnessHint := cmp.Or(domain.FormatValue(base["harness"]), a.defaultHarness())
	projID := a.resolveLaunchProjectID(domain.FormatValue(base["projectId"]), rec.Ref(), domain.Ref{Kind: "task", ID: rec.StringProp("taskId")})
	cwd := domain.FormatValue(base["cwd"])
	a.openPromptLaunchDialog(form.LaunchAsk{
		Title:     "Review PR #" + cmp.Or(rec.StringProp("number"), rec.ID),
		Subtitle:  truncateTitle(rec.Title(), 60),
		ProfileID: a.defaultLaunchProfileID(domain.FormatValue(base["profileId"]), harnessHint),
		ProjectID: projID,
		Cwd:       cwd,
	}, func(chosen form.LaunchConfirmed) {
		callArgs := maps.Clone(base)
		a.applyChosenLaunchArgs(callArgs, chosen)
		a.confirmOrRunAction("pr.review", callArgs)
	})
}

func (a *App) launchDialogForLinkSummarize(rec domain.Record, args map[string]any) {
	base := maps.Clone(args)
	if base == nil {
		base = map[string]any{}
	}
	base["id"] = rec.ID
	harnessHint := cmp.Or(domain.FormatValue(base["harness"]), a.defaultHarness())
	projID := a.resolveLaunchProjectID(domain.FormatValue(base["projectId"]), rec.Ref(), domain.Ref{Kind: "task", ID: rec.StringProp("taskId")})
	cwd := domain.FormatValue(base["cwd"])
	a.openPromptLaunchDialog(form.LaunchAsk{
		Title:     "Summarize Link · " + truncateTitle(rec.Title(), 28),
		Subtitle:  truncateTitle(rec.StringProp("url"), 60),
		ProfileID: a.defaultLaunchProfileID(domain.FormatValue(base["profileId"]), harnessHint),
		ProjectID: projID,
		Cwd:       cwd,
	}, func(chosen form.LaunchConfirmed) {
		callArgs := maps.Clone(base)
		a.applyChosenLaunchArgs(callArgs, chosen)
		a.confirmOrRunAction("link.summarize", callArgs)
	})
}

func (a *App) runPageAction(p page.Page, e page.Run) {
	if e.Action == "task.send_prompt" && a.promptLaunchPickerEnabled() && strings.TrimSpace(domain.FormatValue(e.Args["profileId"])) == "" && a.taskSendPromptWillSpawn(e.Args) {
		a.launchDialogForTaskSendPrompt(e.Args, p)
		return
	}
	err := a.runAction(e.Action, e.Args)
	a.refreshCacheIfNeeded()
	a.do(p, page.Finished{Action: e.Action, Err: err})
}

func (a *App) askPageAction(e page.Ask) {
	if e.Action == "pane.spawn" && a.promptLaunchPickerEnabled() {
		a.launchDialogForSpawn(e.Args)
		return
	}
	a.actionForm(e.Action, e.Args)
}

func (a *App) submitFeedPromptWith(profileID, projectID, cwd string) {
	text := strings.TrimSpace(a.composer.Text())
	if text != "" {
		a.composer.RecordHistory(text)
	}
	prof := a.activeProfile()
	if profileID != "" {
		if chosen, ok := a.profileByID(profileID); ok {
			prof = chosen
		}
	}
	if err := a.offLimits().CheckRecord(prof); err != nil {
		a.saveComposerDraft()
		a.setStatus(err.Error()+" The prompt is kept", true)
		return
	}
	harness := prof.StringProp("harness")
	if harness == "" {
		harness = a.defaultHarness()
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
		paneTitle = truncateTitle(a.taskTitleByID(taskID), 24)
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
	if projectID != "" {
		spawnArgs["projectId"] = projectID
	} else if activeProj := a.activeProjectID(); activeProj != "" && taskID == "" {
		spawnArgs["projectId"] = activeProj
	}
	if cwd != "" {
		spawnArgs["cwd"] = cwd
	}
	res, err := a.dispatcher.Execute(context.Background(), "pane.spawn", spawnArgs)
	if err != nil {
		a.saveComposerDraft()
		a.setStatus("Agent spawn failed ("+err.Error()+") — prompt kept in composer", true)
		return
	}
	a.composer.ResetAfterSubmit(text != "")
	if text != "" {
		a.saveComposerDraft()
	}
	a.tell(pageFeed, feed.ResetAfterSubmit())
	a.setStatus(res.Message, false)
}
