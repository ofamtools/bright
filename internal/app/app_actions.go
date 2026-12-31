package app

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/actionhistory"
	"ofam.dev/mabuchii/internal/actionhistory/recent"
	"ofam.dev/mabuchii/internal/app/autofill"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/dispatch/stopidle"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/agents"
	"ofam.dev/mabuchii/internal/page/data"
	"ofam.dev/mabuchii/internal/page/input"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/page/sandbox"
	"ofam.dev/mabuchii/internal/page/show"
	"ofam.dev/mabuchii/internal/page/tasks"
	"ofam.dev/mabuchii/internal/pipeline"
)

func (a *App) executeBoundAction(actionID string, staticArgs map[string]any) {
	if a.sideTabTakes(actionID, staticArgs) || a.history().RunLocal(actionID, staticArgs, "tui") {
		return
	}
	rec, ok := a.focusedRecord()
	a.executeActionForTarget(actionID, staticArgs, rec, ok)
}

// presentActionID is the ID that an action has now. A binding can still name the old one.
func (a *App) presentActionID(actionID string) string {
	if spec, ok := a.catalog.Get(actionID); ok {
		return spec.ID
	}
	return actionID
}

func (a *App) executeActionForTarget(actionID string, staticArgs map[string]any, rec domain.Record, ok bool) {
	if a.sideTabTakes(actionID, staticArgs) {
		return
	}
	actionID = a.presentActionID(actionID)
	args := map[string]any{}
	for k, v := range staticArgs {
		args[k] = v
	}
	if ok {
		isFSRecord := rec.Kind == "file" || rec.Kind == "dir"
		recPath := strings.TrimSpace(rec.StringProp("path"))
		if recPath != "" {
			if strings.HasPrefix(actionID, "file.") || strings.HasPrefix(actionID, "dir.") ||
				strings.HasPrefix(actionID, "image.") || strings.HasPrefix(actionID, "clipboard.") ||
				strings.HasPrefix(actionID, "attachment.") || strings.HasPrefix(actionID, "place.") {
				if _, hasPath := args["path"]; !hasPath {
					args["path"] = recPath
				}
				if _, hasProj := args["projectId"]; !hasProj && isFSRecord {
					if pid := a.ui.activeProjectID(); pid != "" {
						args["projectId"] = pid
					}
				}
			} else if isFSRecord {
				switch actionID {
				case "record.open", "record.show":
					a.rememberVirtualFS(rec)
				case "record.copy", "record.copy_title", "record.copy_id", "record.copy_ref", "record.copy_markdown", "record.copy_prop":
					// In-memory only: copy without persisting a SQLite record.
				case "record.delete":
					if a.store != nil {
						if _, err := a.stored(context.Background(), rec.Ref()); err != nil {
							a.ui.setStatus("Not tracked in Mabuchii (in-memory only)", false)
							return
						}
					}
				case "record.set":
					// Only materialize on direct key/value writes; opening the edit form stays
					// in-memory until the user actually commits a field change.
					if strings.TrimSpace(domain.FormatValue(args["key"])) != "" {
						rec = a.ensureFocusedFSRecord(rec)
					} else {
						a.rememberVirtualFS(rec)
					}
				case "record.toggle_star", "record.toggle_pin",
					"record.toggle_mark",
					"relation.add", "tag.set", "project.assign", "project.capture", "task.assign":
					rec = a.ensureFocusedFSRecord(rec)
				}
			}
		}
		spec, hasSpec := a.catalog.Get(actionID)
		directMatch := !hasSpec || spec.Noun == "" || spec.Noun == "record" || spec.Noun == "relation" || spec.Noun == rec.Kind ||
			(spec.Noun == "slack" && rec.Kind == "slack_message")
		composedMatch := hasSpec && !directMatch && a.ui.nounComposes(rec.Kind, spec.Noun)
		hasRefPair := false
		if hasSpec && !directMatch && !composedMatch {
			hasKind, hasID := false, false
			for _, p := range spec.Params {
				if p.Name == "kind" && p.Type == "ref" && p.Required {
					hasKind = true
				}
				if p.Name == "id" && p.Type == "ref" && p.TargetKindFrom == "kind" {
					hasID = true
				}
			}
			hasRefPair = hasKind && hasID
		}
		if directMatch && !isBulkNoFocusIDAction(actionID) {
			if _, has := args["id"]; !has {
				args["id"] = rec.ID
			}
			if _, has := args["kind"]; !has {
				args["kind"] = rec.Kind
			}
		} else if composedMatch || hasRefPair {
			for _, p := range spec.Params {
				if p.Name == "kind" && p.Type == "ref" {
					if _, has := args["kind"]; !has {
						args["kind"] = rec.Kind
					}
				}
				if p.Name == "id" && p.Type == "ref" && (p.TargetKind == "" || p.TargetKind == rec.Kind || p.TargetKindFrom == "kind") {
					if _, has := args["id"]; !has {
						args["id"] = rec.ID
					}
				}
			}
		}
	}

	if a.handleYankAction(actionID, args, rec, ok) {
		return
	}
	// Interactive prompt forms for actions that benefit from quick text entry
	switch actionID {
	case "rule.create_guided":
		a.openGuidedRulePicker()
		return
	case sandbox.BindAction:
		a.openSandboxBindFlow(domain.FormatValue(args["key"]))
		return
	case "record.toggle_mark":
		if strings.TrimSpace(domain.FormatValue(args["id"])) == "" || ok {
			a.toggleFocusedMark()
			return
		}
	case "bulk.apply":
		if strings.TrimSpace(domain.FormatValue(args["operation"])) == "" {
			a.openBulkActionsPicker()
			return
		}
	case "pane.spawn_shell":
		_, _ = a.SpawnCompanionPane(false)
		return
	case "pane.spawn_editor":
		_, _ = a.SpawnCompanionPane(true)
		return
	case "record.show":
		if !a.history().RunLocal(actionID, args, "tui") {
			a.ui.setStatus("No focused record to show", true)
		}
		return
	case showInFinder, readFile:
		a.onPlaces(actionID, args, rec)
		return

	case "view.open", "checklist.new_modal":
		args = staticArgs // not the focused record: it is about what draws that

	case "view.use":
		if a.ui.onPage(pageShow) && domain.FormatValue(args["view"]) == "" {
			a.tell(pageShow, show.PickView())
			return
		}

	case "relation.add":
		if !ok {
			a.ui.setStatus("No focused record to relate", true)
			return
		}
		a.openRelatePicker(rec)
		return

	case "record.restore":
		if rec, ok := a.focusedRecord(); ok && rec.BoolProp("archived") {
			a.runAction("record.restore", map[string]any{"kind": rec.Kind, "id": rec.ID})
			return
		}
		a.openRestorePicker()
		return

	case "record.set":
		if strings.TrimSpace(domain.FormatValue(args["key"])) != "" && strings.TrimSpace(domain.FormatValue(args["id"])) != "" {
			break
		}
		if !ok {
			a.pickRecord()
			return
		}
		a.editRecord(rec)
		return

	case "tag.set":
		if !ok {
			a.ui.setStatus("No focused record to tag", true)
			return
		}
		a.openTagMultiPicker(rec)
		return

	case "project.assign":
		if !ok {
			a.ui.setStatus("No focused record to assign to projects", true)
			return
		}
		a.openProjectAssignPicker(rec)
		return

	case "project.capture":
		if !ok {
			a.ui.setStatus("No focused record to add to project", true)
			return
		}
		a.openAddToProjectModal(rec)
		return

	case "project.add_dir":
		if ok && rec.Kind == "project" {
			a.actionForm(actionID, map[string]any{"id": rec.ID})
			return
		}
		if pid := a.ui.activeProjectID(); pid != "" {
			a.actionForm(actionID, map[string]any{"id": pid})
			return
		}

	case "project.add_context":
		if ok && rec.Kind == "project" {
			a.actionForm(actionID, map[string]any{"id": rec.ID})
			return
		}
		if pid := a.ui.activeProjectID(); pid != "" {
			a.actionForm(actionID, map[string]any{"id": pid})
			return
		}

	case "project.context":
		pid := domain.FormatValue(args["id"])
		if pid == "" && ok && rec.Kind == "project" {
			pid = rec.ID
		}
		if pid == "" {
			pid = a.ui.activeProjectID()
		}
		if pid != "" {
			a.openProjectReview(pid)
			return
		}
		a.openProjectFilterPicker()
		return

	case "task.assign":
		if !ok {
			a.ui.setStatus("No focused record to assign to tasks", true)
			return
		}
		a.openTaskAssignPicker(rec)
		return

	case "project.items":
		pid := strings.TrimSpace(domain.FormatValue(args["id"]))
		var proj domain.Record
		var found bool
		if pid != "" {
			proj, found = a.lib.storedRecord(domain.Ref{Kind: "project", ID: pid})
			if !found && ok && rec.ID == pid {
				proj, found = rec, true
			}
		}
		if !found {
			a.openProjectFilterPicker()
			return
		}
		a.ui.setProjectFilter(proj.ID)
		a.reloadCache()
		a.ui.standOn(pageTasks)
		icon, _, _ := a.projectVisual(proj, a.ui.currentPalette())
		a.ui.setStatus("Scoped to "+icon+" "+proj.Title()+" (g @ to clear)", false)
		return

	case "context.attach":
		a.openContextAttachPicker(rec, ok)
		return

	case "tag.records":
		name := strings.TrimSpace(domain.FormatValue(args["tag"]))
		if name == "" {
			if tid := strings.TrimSpace(domain.FormatValue(args["id"])); tid != "" {
				if tag, found := a.lib.storedRecord(domain.Ref{Kind: "tag", ID: tid}); found {
					name = cmp.Or(tag.StringProp("name"), tag.Title())
				} else if ok && rec.ID == tid {
					name = cmp.Or(rec.StringProp("name"), rec.Title())
				}
			}
		}
		if name == "" {
			a.openTagFilterPicker()
			return
		}
		a.ui.setTagFilter(name)
		a.reloadCache()
		a.ui.standOn(pageTasks)
		a.ui.setStatus("Filtered by #"+name+" (g # to clear)", false)
		return

	case "tag.run_action":
		if !ok || rec.Kind != "tag" {
			a.ui.setStatus("Focus a tag record to run tag actions", true)
			return
		}
		a.openTagRunActionPicker(rec)
		return

	case "record.create":
		if explicitKind := strings.TrimSpace(domain.FormatValue(args["kind"])); explicitKind != "" {
			a.createForm(explicitKind)
			return
		}
		kind := "task"
		if f, _ := a.hostedFacts(); f.NewKind != "" && f.NewKind != "pane" {
			kind = f.NewKind
		} else if f.NewKind == "pane" || a.ui.onPage(pageAgents) {
			a.openSpawnDialog()
			return
		} else if a.ui.onPage(pagePipelines) {
			a.tellShown(page.Command{Name: "add"})
			return
		}
		a.createForm(kind)
		return
	case "pane.pick_layout":
		if l := domain.FormatValue(args["layout"]); l != "" {
			a.ui.setMuxLayout(l)
			a.tell(pageAgents, agents.Unzoom())
			a.runAction("record.set", map[string]any{"kind": "setting", "id": "mux.layout", "key": "value", "value": l})
			a.ui.setStatus("Mux layout -> "+l, false)
			return
		}
		a.openLayoutPicker()
		return
	case "pane.pick":
		if id := domain.FormatValue(args["id"]); id != "" {
			a.jumpToPane(id)
			return
		}
		a.openLivePanePicker()
		return
	case "command.pick":
		a.openStarredCommandsPicker()
		return
	case "command.run":
		id := strings.TrimSpace(domain.FormatValue(args["id"]))
		if id == "" && ok && rec.Kind == "command" {
			id = rec.ID
		}
		if id != "" {
			callArgs := map[string]any{"id": id}
			if cwd := strings.TrimSpace(domain.FormatValue(args["cwd"])); cwd != "" {
				callArgs["cwd"] = cwd
			}
			if tid := strings.TrimSpace(domain.FormatValue(args["taskId"])); tid != "" {
				callArgs["taskId"] = tid
			}
			if pid := strings.TrimSpace(domain.FormatValue(args["parentId"])); pid != "" {
				callArgs["parentId"] = pid
			}
			label := id
			if ok && rec.Kind == "command" && rec.ID == id {
				label = rec.Title()
			}
			a.launchAndFocusShellPane("command.run", callArgs, label)
			return
		}
	case "ui.theme.pick":
		if th := domain.FormatValue(args["theme"]); th != "" {
			a.runAction("ui.theme.pick", map[string]any{"theme": th})
			return
		}
		a.openThemePicker()
		return
	case "ui.time_overlay.pick":
		_, hasProp := args["prop"]
		if hasProp || strings.TrimSpace(domain.FormatValue(args["format"])) != "" {
			a.runAction("ui.time_overlay.pick", args)
			return
		}
		a.openRecordTimeOverlayPicker(rec, ok)
		return
	case "ui.page.pick":
		if pg := domain.FormatValue(args["page"]); pg != "" {
			a.runAction("ui.page.goto", map[string]any{"page": pg})
			return
		}
		a.openPageJumpPicker()
		return
	case "task.cycle_status", "task.mark_today", "checklist_item.cycle_state":
		if ok && strings.TrimSpace(domain.FormatValue(staticArgs["id"])) == "" && a.ui.settingBool(autofill.EmptyRecordNoticeSetting, true) && autofill.IsEmptyTarget(a.lib.storedOf(rec)) {
			a.ui.setStatus(autofill.EmptyRecordSkipStatus, true)
			return
		}
	case "checklist_item.pick_state":
		if !ok || rec.Kind != "checklist_item" {
			a.ui.setStatus("Focus a checklist item to pick its state", true)
			return
		}
		if st := domain.FormatValue(args["state"]); st != "" {
			a.runAction("checklist_item.pick_state", map[string]any{"id": rec.ID, "state": st})
			return
		}
		a.openChecklistItemStatePicker(rec)
		return
	case "task.pick_status":
		if !ok || rec.Kind != "task" {
			a.ui.setStatus("Focus a task to pick its status", true)
			return
		}
		if st := domain.FormatValue(args["status"]); st != "" {
			a.runAction("task.pick_status", map[string]any{"id": rec.ID, "status": st})
			return
		}
		a.openTaskStatusPicker(rec)
		return
	case "task.pick_priority":
		if !ok || rec.Kind != "task" {
			a.ui.setStatus("Focus a task to pick its priority", true)
			return
		}
		if pr := domain.FormatValue(args["priority"]); pr != "" {
			a.runAction("task.pick_priority", map[string]any{"id": rec.ID, "priority": pr})
			return
		}
		a.openTaskPriorityPicker(rec)
		return
	case "pomodoro.pick":
		if st := domain.FormatValue(args["state"]); st != "" {
			a.runAction("pomodoro.pick", args)
			return
		}
		a.openPomodoroPicker()
		return
	case "task.indent", "task.outdent":
		if a.dots.HasFocus() && rec.Ref() != a.dots.Owner() {
			a.runAction(actionID, args)
			return
		}
		outdent := actionID == "task.outdent"
		switch {
		case a.ui.tasksModalOpen() || a.ui.onPage(pageTasks):
			a.tellTasks(tasks.Indent(outdent))
		case ok && rec.Kind == "task":
			a.runAction(actionID, map[string]any{"id": rec.ID})
			a.refreshCacheIfNeeded()
			a.tell(pageTasks, page.Show{Record: rec})
		}
		return

	case "task.move_up", "task.move_down", "task.move_top", "task.move_bottom", "task.move_done":
		if !ok || rec.Kind != "task" {
			a.ui.setStatus("Focus a task to move it", true)
			return
		}
		a.dispatchTaskMoveFromUI(actionID, args, rec)
		return

	case "task.move":
		if !ok || rec.Kind != "task" {
			a.ui.setStatus("Focus a task to move it in the tree", true)
			return
		}
		hasDest := strings.TrimSpace(domain.FormatValue(args["position"])) != "" ||
			strings.TrimSpace(domain.FormatValue(args["parentId"])) != "" ||
			strings.TrimSpace(domain.FormatValue(args["beforeId"])) != "" ||
			strings.TrimSpace(domain.FormatValue(args["afterId"])) != "" ||
			domain.Truthy(args["toRoot"])
		if hasDest {
			callArgs := map[string]any{"id": rec.ID}
			for k, v := range args {
				callArgs[k] = v
			}
			_ = a.runAction("task.move", callArgs)
			a.refreshCacheIfNeeded()
			a.refocusMovedTask(rec.ID)
			return
		}
		a.openTaskMovePicker(rec)
		return

	case "pipeline.attach_step":
		selPipe, found := a.selectedPipeline()
		if !found {
			a.ui.setStatus("No pipelines available", true)
			return
		}
		a.openAttachStepPicker(selPipe)
		return
	case "pipeline.detach_step":
		if pipeID := a.pipelineChoice("pipeline"); pipeID != "" && ok && rec.Kind == "step" {
			a.runAction("pipeline.detach_step", map[string]any{"pipelineId": pipeID, "stepId": rec.ID})
		}
		return
	case "pipeline.pick":
		if id := domain.FormatValue(args["id"]); id != "" {
			for i, pl := range a.ui.listOf("pipeline") {
				if pl.ID == id {
					a.openHostedPage(pagePipelines, page.Command{Name: "pipeline", N: i})
					a.ui.setStatus("Pipeline -> "+pl.Title(), false)
					return
				}
			}
		}
		a.openPipelineJumpPicker()
		return
	case "noun.define":
		a.actionForm(actionID, nil)
		return
	case "link.attach_task":
		if linkID := strings.TrimSpace(domain.FormatValue(args["id"])); linkID != "" && strings.TrimSpace(domain.FormatValue(args["taskId"])) == "" {
			a.openPicker("Attach to task", "Choose task (or type new task title to create & assign)", a.taskPickerItems(false), func(it picker.Item) {
				a.runAction(actionID, map[string]any{"id": linkID, "taskId": it.ID})
			})
			a.enablePickerCreate("task")
			return
		}
	case "prompt.new":
		a.openNewPromptDialog(args)
		return

	case pageCommandAction: // a key of the page: like all of those, it is not in the history
		if domain.FormatValue(args["command"]) != "" {
			if _, err := a.pageCommand(args); err != nil {
				a.ui.setStatus(err.Error(), true)
			}
			return
		}

	case "pane.run_shell":
		if strings.TrimSpace(domain.FormatValue(args["command"])) == "" {
			a.openRunShellDialog()
			return
		}
	case "shell.run":
		if strings.TrimSpace(domain.FormatValue(args["command"])) == "" {
			a.openShellRunnerDialog()
			return
		}

	case "checklist.consolidate_whitespace":
		f, _ := a.hostedFacts()
		if a.ui.checklistModalOpen() { // the checklist in front, not the one of the page below
			f, _ = a.modalFacts(overlayChecklist)
		} else if a.ui.tasksModalOpen() {
			f, _ = a.modalFacts(overlayTasks)
		}
		args["checklistId"] = cmp.Or(strings.TrimSpace(domain.FormatValue(args["checklistId"])), f.Extra["checklistId"])
	case "pane.copy_mode":
		pid := strings.TrimSpace(domain.FormatValue(args["id"]))
		a.openCopyMode(pid, a.ui.inTerminal(), a.ui.showsOverlay(overlayCard))
		return

	case "page.open":
		pid := strings.TrimSpace(domain.FormatValue(args["id"]))
		if pid == "" && ok && rec.Kind == "page" {
			pid = rec.ID
		}
		if pid != "" {
			a.openCustomPage(pid)
			return
		}
		a.openCustomPagesPicker()
		return

	case "web.open":
		a.openWebUI()
		return

	case "web.copy_token":
		a.copyWebToken()
		return

	case "web.show_token":
		copyNow, _ := args["copy"].(bool)
		a.openWebTokenDialog(copyNow)
		return

	case "app.send":
		if hasAppSendInput(args) {
			a.runAction("app.send", args)
			return
		}
		a.openInputDialog("Send Keystrokes", "Key sequence (e.g. j j enter, ctrl+k, esc)", "", func(val string) {
			if strings.TrimSpace(val) == "" {
				return
			}
			a.runAction("app.send", map[string]any{"keys": val})
		})
		return

	case "pane.send":
		if strings.TrimSpace(domain.FormatValue(args["text"])) != "" && strings.TrimSpace(domain.FormatValue(args["id"])) != "" {
			break
		}
		if ok && rec.Kind == "pane" {
			a.startReply(rec)
			return
		}

	case "pane.assign_task":
		if !ok || rec.Kind != "pane" {
			return
		}
		a.openPicker("Assign Task to "+rec.Title(), "Fuzzy search tasks (or type new task title to create & assign)", a.taskPickerItems(false), func(it picker.Item) {
			a.runAction("pane.assign_task", map[string]any{"id": rec.ID, "taskId": it.ID})
		})
		a.enablePickerCreate("task")
		return

	case "turn.reply":
		if domain.FormatValue(args["text"]) == "" && ok && rec.Kind == "turn" {
			a.startReply(rec)
			return
		}

	case "question.answer", "decision.answer":
		if !ok || !page.IsAsk(rec.Kind) {
			return
		}
		a.answerQuestion(rec)
		return
	case "task.add_subtask":
		if !ok || rec.Kind != "task" {
			return
		}
		a.openInputDialog("Add Subtask under "+rec.Title(), "Enter subtask title", "", func(val string) {
			if strings.TrimSpace(val) == "" {
				return
			}
			callArgs := map[string]any{"id": rec.ID, "title": val}
			if td := a.activeTodayFilterDate(); a.markNeeded(td, rec.ID) {
				callArgs["todayDate"] = td
			}
			a.runAction("task.add_subtask", callArgs)
		})
		return

	case "task.run_pipeline":
		if !ok || rec.Kind != "task" {
			return
		}
		pipes := a.ui.listOf("pipeline")
		items := make([]picker.Item, 0, len(pipes))
		for _, p := range pipes {
			steps := pipeline.LoadSteps(context.Background(), a.store, p)
			items = append(items, picker.Item{
				ID:     p.ID,
				Label:  p.Title(),
				Badge:  fmt.Sprintf("%d steps", len(steps)),
				Detail: truncateTitle(p.StringProp("description"), 56),
				Color:  "cyan",
			})
		}
		taskID := rec.ID
		taskTitle := rec.Title()
		a.openPicker("Run Pipeline on "+truncateTitle(taskTitle, 32), "Fuzzy search reusable pipelines (or type new name to create & run)", items, func(chosen picker.Item) {
			if err := a.runAction("task.run_pipeline", map[string]any{"id": taskID, "pipelineId": chosen.ID, "wait": false}); err != nil {
				return
			}
			if !a.stayOnTasksOnSpawn() {
				a.ui.standOn(pagePipelines)
				a.ui.setStatus("Started "+chosen.Label+" on "+truncateTitle(taskTitle, 28), false)
			} else {
				a.ui.setStatus("Started "+chosen.Label+" on "+truncateTitle(taskTitle, 28)+" ("+a.wayToPage(pagePipelines)+": Pipelines)", false)
			}
		})
		a.enablePickerCreate("pipeline")
		return

	case "pipeline.run":
		if id, ok := args["id"].(string); ok && id != "" {
			callArgs := maps.Clone(args)
			if _, hasWait := callArgs["wait"]; !hasWait {
				callArgs["wait"] = false
			}
			a.confirmOrRunAction("pipeline.run", callArgs)
			return
		}

	case "pipeline.advance", "pipeline.cancel", "pipeline.open_pane":
		if _, hasRun := args["runId"]; !hasRun {
			if runID := a.pipelineChoice("run"); runID != "" {
				if args == nil {
					args = map[string]any{}
				}
				args["runId"] = runID
			}
		}
		if actionID == "pipeline.open_pane" {
			res, err := a.execute(actionhistory.WithSurface(context.Background(), "tui"), actionID, args)
			if err != nil {
				a.ui.setStatus(err.Error(), true)
				return
			}
			pid := ""
			if data, ok := res.Data.(map[string]any); ok {
				pid, _ = data["paneId"].(string)
			}
			a.ui.standOn(a.focusPanePage(pid, true))
			a.ui.setStatus(res.Message, false)
			return
		}
	}

	if a.handleCatalogLaunchUI(actionID, rec, ok, args) {
		return
	}
	a.askOrRun(actionID, args)
}

// askOrRun opens the form of an action when something that it needs is missing.
func (a *App) askOrRun(actionID string, args map[string]any) {
	if sp, ok := a.catalog.Get(actionID); ok && needsInput(sp, args) {
		a.actionForm(actionID, args)
		return
	}
	a.confirmOrRunAction(actionID, args)
}

func (a *App) runAction(actionID string, args map[string]any) error {
	return a.runActionWithSurface(actionID, args, "tui")
}

func (a *App) runActionWithSurface(actionID string, args map[string]any, surface string) error {
	actionID = a.presentActionID(actionID)
	if handled, err := a.HandleSafePaneArchive(actionID, args); handled {
		a.history().Record(actionID, args, surface, err)
		return err
	}
	if td := a.activeTodayFilterDate(); td != "" {
		switch actionID {
		case "task.create":
			if strings.TrimSpace(domain.FormatValue(args["todayDate"])) == "" && a.markNeeded(td, domain.FormatValue(args["parentId"])) {
				cloned := make(map[string]any, len(args)+1)
				for k, v := range args {
					cloned[k] = v
				}
				cloned["todayDate"] = td
				args = cloned
			}
		case "record.create":
			if strings.EqualFold(strings.TrimSpace(domain.FormatValue(args["kind"])), "task") {
				props, _ := args["props"].(map[string]any)
				if props == nil {
					props = map[string]any{}
				}
				if strings.TrimSpace(domain.FormatValue(props["todayDate"])) == "" && a.markNeeded(td, domain.FormatValue(props["parentId"])) {
					pClone := make(map[string]any, len(props)+2)
					for k, v := range props {
						pClone[k] = v
					}
					pClone["todayDate"] = td
					pClone["todayHistory"] = []string{td}
					aClone := make(map[string]any, len(args)+1)
					for k, v := range args {
						aClone[k] = v
					}
					aClone["props"] = pClone
					args = aClone
				}
			}
		}
	}
	args = a.stampActiveChecklistArgs(actionID, args)
	if a.systemAway(actionID, args) {
		return nil
	}
	if a.savesSoon(actionID, args, surface) { // also a slow one, when it is known what comes of it
		return nil
	}
	if sp, ok := a.actionSpec(actionID); ok && sp.Slow {
		a.ui.setStatus(sp.Title+"…", false)
		a.runAway(actionID, args, slowActionLimit)
		return nil
	}
	if actionID == "shell.output" { // it can take long, and stops by itself
		a.ui.setStatus("Running…", false)
		a.runAway(actionID, args, time.Hour)
		return nil
	}
	res, err := a.execute(actionhistory.WithSurface(context.Background(), surface), actionID, args)
	if err == nil && (actionID == "task.create" || actionID == "task.add_subtask" || actionID == "record.create") {
		if created, ok := res.Done.(domain.Record); ok && created.Kind == "task" {
			a.applyActiveScopeToTaskRecord(context.Background(), created, domain.Truthy(args["withoutProject"]))
		} else if created, ok := res.Data.(domain.Record); ok && created.Kind == "task" {
			a.applyActiveScopeToTaskRecord(context.Background(), created, domain.Truthy(args["withoutProject"]))
		}
	}
	return a.finished(actionID, args, res, err)
}

// finished shows the owner what came of an action that he started. The actions that he waits for
// and those in the background all come here, so nothing that an action answers gets lost.
func (a *App) finished(actionID string, args map[string]any, res dispatch.Result, err error) error {
	if err = a.showOutcome(actionID, args, res, err); err == nil {
		a.warn(actionID, res)
	}
	return err
}

func (a *App) showOutcome(actionID string, args map[string]any, res dispatch.Result, err error) error {
	a.noteOutcome(actionID, args, err)
	if err != nil {
		a.ui.setStatus(err.Error(), true)
		return err
	}
	if actionID == "record.delete" || actionID == "pane.stop" || actionID == "pane.stop_idle" {
		out, _ := res.Done.(stopidle.StopIdleOutcome)
		if target := a.composer.Target(); args["id"] == target || out.Archived(target) {
			a.composer.SetTarget("")
		}
		a.tell(pageAgents, agents.Pane(clampIdx(a.agentPane(), len(a.mux.List()))))
	}
	if res.Message != "" {
		a.ui.setStatus(res.Message, false)
	}
	a.showAnswer(actionID, args, res)
	a.chooseAsker(res)
	a.resolveUnsentTextIfBlocked(res)
	if res.UIEffect == "focus_agents" {
		target := a.ui.panesPage()
		if rec, ok := res.Data.(domain.Record); ok && rec.Kind == "pane" && rec.ID != "" {
			a.tell(target, agents.Jump(rec.ID))
			if target == pageByPane {
				a.tell(target, agents.Terminals())
			}
		}
		if a.stayOnTasksOnSpawn() {
			if res.Message != "" {
				a.ui.setStatus(res.Message+" ("+a.wayToPage(target)+": "+pageName(target)+")", false)
			}
		} else {
			a.ui.standOn(target)
		}
	} else if res.UIEffect == "rule.create_guided" {
		a.openGuidedRulePicker()
	} else if res.UIEffect == "bulk.apply" {
		a.openBulkActionsPicker()
	} else if res.UIEffect == "pane.spawn_shell" {
		_, _ = a.SpawnCompanionPane(false)
	} else if res.UIEffect == "pane.spawn_editor" {
		_, _ = a.SpawnCompanionPane(true)
	} else if res.UIEffect == "prompt.new" {
		a.openNewPromptDialog(args)
	} else if res.UIEffect == "ui.sandbox.open" {
		a.openSandboxPage()
	} else if res.UIEffect == "page.open" {
		pageID := domain.FormatValue(res.Meta["pageId"])
		if rec, ok := res.Data.(domain.Record); ok && rec.ID != "" {
			pageID = rec.ID
		}
		a.openCustomPage(pageID) // without one it opens the picker
	} else if res.UIEffect == "record.show" {
		if rec, ok := res.Data.(domain.Record); ok && !rec.Ref().IsZero() {
			a.rememberVirtualFS(rec)
			a.reloadCache()
			a.openRecordShow(rec.Ref())
		}
	} else if res.UIEffect == "data.apply_query" {
		if rec, ok := res.Data.(domain.Record); ok && !rec.Ref().IsZero() {
			a.reloadCache()
			a.pushNavHistory()
			a.openHostedPage(pageData, data.LoadQuery(rec.ID))
		}
	} else if res.UIEffect == readFile {
		a.openReader(domain.FormatValue(res.Meta["path"]))
	} else if res.UIEffect == "files.open_dir" {
		dirPath := domain.FormatValue(res.Meta["path"])
		if dirPath == "" {
			if rec, ok := res.Data.(domain.Record); ok {
				dirPath = rec.StringProp("path")
			}
		}
		a.openDirInFilesPage(dirPath)
	} else if res.UIEffect == "file.edit" {
		a.openFileEditor(domain.FormatValue(res.Meta["path"]))
	} else if res.UIEffect == "pane.jump" {
		if pid := strings.TrimSpace(domain.FormatValue(res.Meta["paneId"])); pid != "" {
			a.jumpToPane(pid)
		}
	} else if res.UIEffect == "record.copy_prop" {
		if rec, ok := a.focusedRecord(); ok {
			a.openYankPropPicker(rec, domain.FormatValue(res.Meta["register"]))
		}
	}
	return nil
}

func (a *App) scanUserPromptText(paneID, taskID, text string) {
	if a.signals == nil || strings.TrimSpace(text) == "" {
		return
	}
	a.signals.ScanUserPrompt(context.Background(), strings.TrimSpace(paneID), strings.TrimSpace(taskID), text)
}

func (a *App) history() recent.Actions {
	return recent.New(a.store, recent.Window{
		Open: a.openPicker, Status: a.ui.setStatus, Local: a.doInWindow, Run: a.runActionWithSurface,
		TitleOf: func(id string) string { sp, _ := a.actionSpec(id); return sp.Title },
		PaneID:  a.ui.attachedPane, ProjectID: a.ui.activeProjectID, Focused: a.focusedRecord,
		Page: func() string { return string(a.ui.currentPage()) }, Mode: a.inputMode,
		Context: a.markContextSnapshot,
		PromptMark: func(title, body, hint string, onSubmit func(string)) {
			if a.ui.inTerminal() {
				a.ui.detachTerminal()
			}
			a.openInput(input.Prompt{Title: title, Body: body, Hint: hint}, a.ui.hasOverlay(), onSubmit, nil)
		},
	})
}

// focusSection names the part of the page that has the focus. An open overlay covers
// it, unless the caller asks for what lies under it. The page is asked itself: f has nothing
// of its lists while an overlay is open.
func (a *App) focusSection(f domain.Facts, includeOverlay bool) string {
	here := a.focusFacts()
	switch {
	case a.ui.inTerminal():
		return "live_terminal"
	case a.sideTabsFocused(), !includeOverlay && a.sideTabs.HasKeys():
		return "side_tabs"
	case f.DotFocused:
		return "dot:" + f.DotKind
	case includeOverlay && f.OverlayOpen:
		return "overlay:" + f.OverlayKind
	case here.Extra["hubFocus"] == "true":
		return "hub_split"
	case here.Extra["dockFocus"] == "true":
		return "panes_dock"
	case here.Guards["tasksList"] != "":
		return "tasks:" + here.Guards["tasksList"]
	}
	return "main"
}

func (a *App) markContextSnapshot() map[string]any {
	f := a.currentFacts()
	var guardParts []string
	for _, k := range slices.Sorted(maps.Keys(f.Extra)) {
		if v := strings.TrimSpace(f.Extra[k]); v != "" {
			guardParts = append(guardParts, k+"="+v)
		}
	}
	out := map[string]any{
		"page":       f.Page,
		"section":    a.focusSection(f, true),
		"majorMode":  f.MajorMode,
		"minorModes": strings.Join(f.MinorModes, ", "),
		"guards":     strings.Join(guardParts, ", "),
	}
	if rec, ok := a.focusedRecord(); ok {
		out["focusedKind"] = rec.Kind
		out["focusedId"] = rec.ID
		out["focusedTitle"] = rec.Title()
		if rec.Kind == "task" {
			out["taskId"] = rec.ID
		}
	}
	return out
}

func (a *App) doInWindow(actionID string, args map[string]any) bool {
	ref := domain.Ref{Kind: domain.FormatValue(args["kind"]), ID: domain.FormatValue(args["id"])}
	if actionID != "record.show" || ref.Kind == "" || ref.ID == "" {
		return a.hubAction(actionID, args)
	}
	a.openRecordShowWithView(ref, domain.FormatValue(args["view"]))
	return true
}
