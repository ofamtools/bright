package app

import (
	"cmp"
	"errors"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/agents"
	"ofam.dev/mabuchii/internal/page/branches"
	"ofam.dev/mabuchii/internal/page/checklists"
	"ofam.dev/mabuchii/internal/page/dashboard"
	"ofam.dev/mabuchii/internal/page/feed"
	"ofam.dev/mabuchii/internal/page/filelist"
	"ofam.dev/mabuchii/internal/page/sandbox"
	"ofam.dev/mabuchii/internal/page/tasks"
	"ofam.dev/mabuchii/internal/page/today"
)

func (a *App) checklistsPageStatus() string {
	return "Page -> Checklists (" + page.JoinHints(
		page.Hint("new", a.commandKey(pageChecklists, "new_list", 0, "N")),
		page.Hint("states", a.commandKey(pageChecklists, "edit_states", 0, "S")),
		page.Hint("item", a.commandKey(pageChecklists, "insert_item_below", 0, "o")),
		page.Hint("cycle", a.commandKey(pageChecklists, "cycle_state", 1, "space")),
	) + ")"
}

func (a *App) handleUIAction(actionID string, args map[string]any) (dispatch.Result, bool, error) {
	switch actionID {
	case "ui.message.review":
		return a.reviewMessages(domain.FormatValue(args["paneId"]))
	case "project.open_review":
		return a.openProjectReview(domain.FormatValue(args["id"])), true, nil
	case "ui.view.change_slot", "ui.view.try_on", "view.edit", "view.open":
		return a.viewAction(actionID, args)
	case "dot.next", "dot.prev":
		if a.ui.dotStyle() == domain.DotStyleOff {
			return dispatch.Result{Message: page.JoinHints("Dots hidden", page.Hint("to change style", a.actionKey("dot.cycle_style", defaultDotStyleKey)))}, true, nil
		}
		if err := a.dots.Error(); err != "" {
			return dispatch.Result{}, true, fmt.Errorf("dots unavailable: %s", err)
		}
		if a.dots.IsLoading() {
			return dispatch.Result{Message: "Loading linked dots…"}, true, nil
		}
		delta := 1
		if actionID == "dot.prev" {
			delta = -1
		}
		if !a.dots.Step(delta) {
			rec, _ := a.focusedRecord()
			return dispatch.Result{Message: "No linked dots on " + rec.Title()}, true, nil
		}
		a.ui.setStatus("", false)
		return dispatch.Result{}, true, nil
	case "dot.clear":
		a.dots.ClearFocus()
		return dispatch.Result{Message: "Cleared dot focus"}, true, nil
	case "record.open":
		ref := domain.Ref{Kind: domain.FormatValue(args["kind"]), ID: domain.FormatValue(args["id"])}
		a.openFromPage(page.Open{Ref: ref})
		return dispatch.Result{}, true, nil
	case "dot.open":
		ref := domain.Ref{Kind: domain.FormatValue(args["kind"]), ID: domain.FormatValue(args["id"])}
		if ref == (domain.Ref{}) {
			dot, ok := a.dots.Focused()
			if !ok {
				return dispatch.Result{Message: "No focused dot"}, true, nil
			}
			ref = dot.Ref
		}
		return dispatch.Result{}, true, a.openDotTarget(ref)
	case "ui.motion", "ui.readline":
		if err := a.dispatcher.ValidateUIInput(actionID, args); err != nil {
			return dispatch.Result{}, true, err
		}
		if actionID == "ui.motion" {
			a.applyMotion(domain.Record{Props: args})
		} else {
			a.applyReadline(domain.FormatValue(args["operation"]))
		}
		return dispatch.Result{}, true, nil
	case "ui.page.prev":
		a.stepPage(-1)
		return dispatch.Result{Message: "Page -> " + string(a.ui.currentPage())}, true, nil
	case "ui.page.next":
		a.stepPage(1)
		return dispatch.Result{Message: "Page -> " + string(a.ui.currentPage())}, true, nil
	case "ui.page.place":
		res, err := a.openPagePlace(domain.FormatValue(args["place"]))
		return res, true, err
	case "ui.page.goto":
		target := string(a.ui.shownPage(pageID(strings.ToLower(domain.FormatValue(args["page"])))))
		for _, p := range pageOrder {
			if string(p.id) == target || p.num == target {
				id, label := p.id, a.ui.mainLabel(p.id, p.label)
				if p.num == target { // the key means the page, a name means that tab
					id = a.frontTab(id)
				}
				if shown := a.ui.shownPage(id); shown != id {
					id, label = shown, pageName(shown)
				} else if id != p.id {
					label += " › " + pageName(id)
				}
				a.switchPage(id)
				return dispatch.Result{Message: "Page -> " + label}, true, nil
			}
		}
		switch pageID(target) {
		case pageFiles:
			a.switchPage(pageFiles)
			return dispatch.Result{Message: "Page -> File Picker Prototypes"}, true, nil
		case pageEditor:
			a.switchPage(pageEditor)
			return dispatch.Result{Message: "Page -> Editor"}, true, nil
		case pageReplay:
			a.switchPage(pageReplay)
			return dispatch.Result{Message: "Page -> Replay Player & Editor"}, true, nil
		case pageActivity:
			a.switchPage(pageActivity)
			return dispatch.Result{Message: "Page -> Activity & Background History"}, true, nil
		case pagePrompts:
			a.switchPage(pagePrompts)
			return dispatch.Result{Message: "Page -> Saved Prompts"}, true, nil
		case pageToday:
			a.switchPage(pageToday)
			return dispatch.Result{Message: "Page -> Today"}, true, nil
		case pageLanes:
			return a.openPipelineTab(pageLanes), true, nil
		case pageCoordination:
			return a.openWorkTab(pageCoordination), true, nil
		case pageQueues, pageDirty, pageWorktrees, pageRepos:
			return a.openWorkTab(pageID(target)), true, nil
		case pageWhatsNew:
			return a.openWhatsNew(), true, nil
		case pageMyQuestions:
			a.switchPage(pageMyQuestions)
			return dispatch.Result{Message: "Page -> My questions"}, true, nil
		case pageByPane:
			return a.openByPane(), true, nil
		case pagePulls:
			return a.openPulls(), true, nil
		case pageNoise:
			return a.openNoise(), true, nil
		case pageNouns:
			return a.openNouns(), true, nil
		case pageTags:
			return a.openTags(), true, nil
		case pageResult:
			a.switchPage(pageResult)
			a.openKept()
			return dispatch.Result{Message: "Page -> Result"}, true, nil
		case pageSystem:
			return a.openSystem(""), true, nil
		case pageWrites:
			res, err := a.writeAction("ui.page.writes", nil)
			return res, true, err
		case pageUsage:
			return a.openUsage(), true, nil
		case pageAudio:
			return a.openAudio(""), true, nil
		case pageHelpers:
			return a.openHelpers(), true, nil
		case pageReleases:
			return a.openReleases(), true, nil
		case pageReleaseTiming:
			return a.openReleaseTiming(), true, nil
		case pageQAReview:
			return a.openQAReview(), true, nil
		case pageAgentTasks:
			return a.openAgentTasks(), true, nil
		case pageProject:
			return a.openProjectReview(domain.FormatValue(args["id"])), true, nil
		case pageBranches:
			return a.openBranches(nil), true, nil
		case pageFlatBranches:
			return a.openFlatBranches(nil), true, nil
		case pageDashboard:
			return a.openDashboard(), true, nil
		case pageUndoTree:
			return a.openUndoTree(), true, nil
		case pageTopics:
			return a.openTopics(), true, nil
		case pageSchedules:
			a.switchPage(pageSchedules)
			return dispatch.Result{Message: "Page -> Schedules"}, true, nil
		case pageChecklists:
			if a.unifiedChecklistsEnabled() {
				return a.openChecklistsPageUnified(), true, nil
			}
			a.switchPage(pageChecklists)
			return dispatch.Result{Message: a.checklistsPageStatus()}, true, nil
		}
		what := strings.TrimSpace(domain.FormatValue(args["page"]))
		if a.openNamedPage(what) {
			return dispatch.Result{Message: "Page -> " + what}, true, nil
		}
		var names []string
		for _, p := range a.pageRows() {
			if p.Kind != "task" {
				names = append(names, p.Title)
			}
		}
		return dispatch.Result{}, true, fmt.Errorf("unknown page %q. The list has: %s", what, strings.Join(names, ", "))
	case "today.open_page":
		a.switchPage(pageToday)
		return dispatch.Result{Message: "Page -> Today (" + a.activeTodayDate() + ")"}, true, nil
	case pickFile:
		return a.openFilePicker(args)
	case "today.open_modal":
		a.openModal(overlayToday, page.Show{})
		return dispatch.Result{Message: "Opened Today modal"}, true, nil
	case "ui.page.coordination":
		return a.openWork(), true, nil
	case "ui.page.dirty", filelist.OpenDiff:
		res, err := a.dirtyAction(actionID, args)
		return res, true, err
	case "ui.files.copy_path":
		return a.fileAction(filelist.CopyPath), true, nil
	case "ui.files.copy_paths":
		return a.fileAction(filelist.CopyPaths), true, nil
	case "ui.page.worktrees":
		return a.openWorkTab(pageWorktrees), true, nil
	case "ui.page.repos":
		return a.openWorkTab(pageRepos), true, nil
	case pageCommandAction:
		res, err := a.pageCommand(args)
		return res, true, err
	case "ui.subtab.cycle", "ui.view.cycle", "ui.split.cycle", "ui.card.flip":
		given := domain.Record{Props: args}
		return a.cycleAction(actionID, given.IntProp("delta"), given.StringProp("scope"))
	case "ui.work.next_tab":
		return a.stepWorkTab(1), true, nil
	case "ui.work.prev_tab":
		return a.stepWorkTab(-1), true, nil
	case "ui.page.whatsnew", "ui.page.release", "ui.change.try", "ui.change.steps_close":
		return a.whatsNewAction(actionID, args)
	case "ui.page.system", "ui.system.measure", "system.ask":
		return a.systemAction(actionID, args)
	case "ui.page.audio", "dictation.open", "ui.dictation.insert_focused", "prompt.send":
		return a.audioAction(actionID, args)
	case "pr.approve.ask":
		return dispatch.Result{}, true, a.askPullApproval(domain.FormatValue(args["id"]))
	case "ui.page.writes", "write.list", "write.open", "write.retry", "write.dismiss":
		res, err := a.writeAction(actionID, args)
		return res, true, err
	case "ui.page.dashboard":
		return a.openDashboard(), true, nil
	case "ui.dashboard.quick_add", "ui.dashboard.open", "ui.dashboard.next_page", "ui.dashboard.prev_page", "ui.dashboard.filter", "ui.dashboard.focus_list", "ui.dashboard.toggle_noise",
		"ui.dashboard.toggle_read", "ui.dashboard.toggle_inspector", "ui.dashboard.inspector_down", "ui.dashboard.inspector_up", "ui.dashboard.prompt_pane", "ui.dashboard.cancel", "ui.dashboard.retry",
		"ui.dashboard.omni_submit", "ui.dashboard.focus_composer":
		return a.dashboardAction(actionID, args), true, nil
	case "ui.page.helpers":
		return a.openHelpers(), true, nil
	case "ui.page.releases":
		return a.openReleases(), true, nil
	case "ui.page.branches":
		return a.openBranches(args), true, nil
	case branches.StepRepo:
		step := 1
		if strings.HasPrefix(domain.FormatValue(args["step"]), "-") {
			step = -1
		}
		return a.stepRepo(step), true, nil
	case branches.CopyCommand:
		return a.branchesCopy("copy command"), true, nil
	case branches.CopyFiles:
		return a.branchesCopy("copy files"), true, nil
	case "ui.page.agent_tasks":
		return a.openAgentTasks(), true, nil
	case "ui.page.topics":
		return a.openTopics(), true, nil
	case "ui.page.by_pane":
		return a.openByPane(), true, nil
	case "ui.page.prs":
		return a.openPulls(), true, nil
	case "ui.page.noise":
		return a.openNoise(), true, nil
	case "ui.page.pull":
		res, err := a.openPull(domain.FormatValue(args["id"]))
		return res, true, err
	case "ui.page.nouns":
		return a.openNouns(), true, nil
	case "ui.page.tags":
		return a.openTags(), true, nil
	case "ui.page.schedules":
		a.switchPage(pageSchedules)
		return dispatch.Result{Message: "Page -> Schedules & Background Monitor"}, true, nil
	case "ui.page.files":
		a.switchPage(pageFiles)
		return dispatch.Result{Message: "Page -> Files (" + page.JoinHints(
			page.Hint("view", a.actionKeyIn("ui.subtab.cycle", "minor.trait.tabs", "tab"), a.commandKey(pageFiles, "proto_next", 0, "v"), "1-5"),
			page.Hint("mabuchii", a.actionKeyIn("file.open_mabuchii", "minor.file", "o")),
			page.Hint("OS", a.actionKeyIn("file.open_os", "minor.file", "O")),
			page.Hint("reveal", a.actionKeyIn("file.reveal", "minor.file", "r")),
			page.Hint("mark", a.commandKey(pageFiles, "mark", 0, "space")),
		) + ")"}, true, nil
	case "ui.page.replay":
		a.switchPage(pageReplay)
		return dispatch.Result{Message: "Page -> Replay Player & Checklist Editor (" + page.JoinHints(
			page.Hint("setup", a.commandKey(pageReplay, "open_setup", 0, "o")),
			page.Hint("checklist", a.commandKey(pageReplay, "open_editor", 0, "e")),
		) + ")"}, true, nil
	case "ui.page.activity":
		a.switchPage(pageActivity)
		return dispatch.Result{Message: "Page -> Activity & Background History (" + page.JoinHints(
			page.Hint("category", a.commandKey(pageActivity, "category", 1, "f"), a.actionKeyIn("ui.subtab.cycle", "minor.trait.tabs", "tab")),
			page.Hint("search", a.actionKey("ui.search.open", "/")),
			page.Hint("show", "enter"),
			page.Hint("refresh", a.commandKey(pageActivity, "refresh", 0, "r")),
		) + ")"}, true, nil
	case "ui.page.prompts":
		a.switchPage(pagePrompts)
		return dispatch.Result{Message: "Page -> Saved Prompts (" + page.JoinHints(
			page.Hint("drill", "l", "enter"),
			page.Hint("back", "h", "bksp"),
			page.Hint("new", a.actionKey("record.create", "n")),
			page.Hint("run", a.commandKey(pagePrompts, "run", 0, "r")),
		) + ")"}, true, nil
	case "ui.page.checklists", "checklist.open_page":
		if a.unifiedChecklistsEnabled() {
			return a.openChecklistsPageUnified(), true, nil
		}
		a.switchPage(pageChecklists)
		return dispatch.Result{Message: a.checklistsPageStatus()}, true, nil
	case "checklist.new_modal":
		return a.openNewChecklistModalAction(args)
	case "ui.page.pin":
		_, msg, err := a.togglePinPage(domain.FormatValue(args["page"]))
		return dispatch.Result{Message: msg}, true, err
	case "ui.tabs.focus", "ui.tabs.fold", "ui.tabs.open", "ui.tabs.pin", "ui.tabs.close", "ui.tabs.group",
		"ui.tabs.move", "ui.tabs.new_group", "ui.tabs.rename", "ui.tabs.hide", "ui.tabs.hidden", "ui.tabs.take_back":
		return a.sideTabsAction(actionID, args), true, nil
	case "ui.page.pins":
		a.openPagePinsEditor()
		return dispatch.Result{Message: "Opened Page Pins & Tailored Editors"}, true, nil
	case "ui.nav.jump_unread":
		return dispatch.Result{Message: a.jumpUnread()}, true, nil
	case "ui.nav.back":
		a.navBack()
		return dispatch.Result{Message: "History back"}, true, nil
	case "ui.nav.forward":
		a.navForward()
		return dispatch.Result{Message: "History forward"}, true, nil
	case "ui.palette.open", "ui.actions.open", "ui.help.open":
		list := strings.Split(actionID, ".")[1]
		a.openCommandList(overlayKind(list))
		return dispatch.Result{Message: "Opened " + list}, true, nil
	case "picker.open", "picker.pick", "picker.cycle_start_mode", "picker.toggle_noun_view":
		return a.pickerAction(actionID, args)
	case "history.pick", "history.replay", "history.mark":
		msg, err := a.history().Do(actionID, args)
		return dispatch.Result{Message: msg}, true, err
	case "ui.sandbox.open", sandbox.BindAction:
		return a.handleSandboxAction(actionID, args)
	case "ui.inspector.toggle":
		a.ui.toggleInspector()
		return dispatch.Result{Message: fmt.Sprintf("Inspector=%v", a.ui.isInspectorOpen())}, true, nil
	case "ui.paste_mode.toggle":
		return a.togglePasteModeAction(args), true, nil
	case "ui.input.submit":
		res, err := a.submitActiveInputAction()
		return res, true, err
	case "ui.inspector.pin":
		if unpin, _ := args["unpin"].(bool); unpin {
			a.ui.unpinInspector()
			return dispatch.Result{Message: "Inspector unpinned (following focus)"}, true, nil
		}
		if k, id := strings.TrimSpace(domain.FormatValue(args["kind"])), strings.TrimSpace(domain.FormatValue(args["id"])); k != "" && id != "" {
			a.ui.pinInspector(domain.Ref{Kind: k, ID: id})
			return dispatch.Result{Message: fmt.Sprintf("Inspector pinned to %s:%s (g i unpin)", k, id)}, true, nil
		}
		if a.ui.isInspectorPinned() {
			a.ui.unpinInspector()
			return dispatch.Result{Message: "Inspector unpinned (following focus)"}, true, nil
		}
		rec, ok := a.focusedRecord()
		if !ok {
			return dispatch.Result{Message: "Nothing focused to pin in Inspector"}, true, nil
		}
		a.rememberVirtualFS(rec)
		a.ui.pinInspector(rec.Ref())
		return dispatch.Result{Message: "Inspector pinned to " + truncateTitle(rec.Title(), 36) + " (g i unpin)"}, true, nil
	case "ui.tasks_drawer.toggle":
		if a.ui.tasksModalOpen() {
			a.closeTasksModal()
			return dispatch.Result{Message: "Tasks modal closed"}, true, nil
		}
		a.openTasksModal()
		return dispatch.Result{Message: "Tasks modal focused (" + page.JoinHints(
			page.Hint("edit", "o", "O", "enter"),
			page.Hint("close", "esc", a.actionKey("ui.tasks_drawer.toggle", "T")),
		) + ")"}, true, nil
	case "ui.search.open":
		a.ui.setSearchEditing(true)
		return dispatch.Result{Message: "Filter mode"}, true, nil
	case "ui.filter_tag":
		if tagArg, ok := args["tag"].(string); ok && strings.TrimSpace(tagArg) != "" {
			a.ui.setTagFilter(domain.NormalizeTagName(tagArg))
			a.reloadCache()
			return dispatch.Result{Message: "Filtered by #" + a.ui.activeTag()}, true, nil
		}
		a.openTagFilterPicker()
		return dispatch.Result{Message: "Tag filter picker"}, true, nil
	case "ui.filter_project":
		if projArg, ok := args["project"].(string); ok && strings.TrimSpace(projArg) != "" {
			a.ui.setProjectFilter(strings.TrimSpace(projArg))
			a.reloadCache()
			if proj, found := a.ui.projectByID(a.ui.activeProject()); found {
				icon, _, _ := a.projectVisual(proj, a.ui.currentPalette())
				return dispatch.Result{Message: "Scoped to " + icon + " " + proj.Title()}, true, nil
			}
			return dispatch.Result{Message: "Scoped to project " + a.ui.activeProject()}, true, nil
		}
		a.openProjectFilterPicker()
		return dispatch.Result{Message: "Project filter picker"}, true, nil
	case "ui.filter_mode.cycle":
		if explicit := strings.TrimSpace(domain.FormatValue(args["mode"])); explicit != "" {
			a.setModalFilterMode(parseFilterMode(explicit))
			return dispatch.Result{Message: a.filterModeMessage()}, true, nil
		}
		if _, on := a.filterKind(); !on {
			return dispatch.Result{Message: "Nothing here filters by a mode"}, true, nil
		}
		a.cycleModalFilterMode()
		return dispatch.Result{Message: a.filterModeMessage()}, true, nil
	case "ui.search_style.toggle":
		return a.runSearchStyle(args), true, nil
	case stepAction:
		return a.stepMatch(args), true, nil
	case "ui.contextual_settings":
		res, err := a.execContextualSettings(args)
		return res, true, err
	case "ui.indicators.help":
		msg, err := a.openIndicatorsModal()
		return dispatch.Result{Message: msg}, true, err
	case "attachment.paste", "clipboard.capture":
		recs, err := a.pasteClipboardAttachment()
		if err != nil {
			return dispatch.Result{}, true, err
		}
		return dispatch.Result{Message: formatAttachmentToast(recs), Done: recs}, true, nil
	case "register.pick":
		if explicit := strings.TrimSpace(domain.FormatValue(args["register"])); explicit != "" {
			if a.inputMode() == "insert" {
				a.insertRegisterIntoActiveTarget(explicit)
			} else {
				rec, ok := a.focusedRecord()
				a.performPaste(explicit, rec, ok)
			}
			msg, _ := a.ui.status()
			return dispatch.Result{Message: msg}, true, nil
		}
		if domain.Truthy(args["quick"]) && a.ui.registersEnabled() && a.inputMode() == "insert" {
			a.closeInputPrefixPopup()
			a.regs.startInsertPrompt()
			return dispatch.Result{}, true, nil
		}
		a.openRegisterPicker(a.inputMode() == "insert")
		if !a.ui.registersEnabled() {
			return dispatch.Result{}, true, nil // it has said what it put in
		}
		return dispatch.Result{Message: "Opened register picker"}, true, nil
	case "input.submode":
		a.enterInputSubmode()
		return dispatch.Result{}, true, nil
	case "input.pick_file":
		a.triggerInputFilePicker()
		return dispatch.Result{Message: "Opened file picker"}, true, nil
	case "input.insert_context":
		a.triggerInputInsertContext()
		return dispatch.Result{Message: "Opened context insert picker"}, true, nil
	case "input.insert_output":
		if command := strings.TrimSpace(domain.FormatValue(args["command"])); command != "" {
			if _, ok := a.activeTextTarget(true); !ok {
				return dispatch.Result{}, true, errors.New("no text field has the focus")
			}
			a.insertCommandOutput(command, a.textPlace())
			return dispatch.Result{Message: "The command runs; its output goes to the cursor"}, true, nil
		}
		a.askInputCommand()
		return dispatch.Result{}, true, nil
	case "input.pick_ref":
		a.openRefPicker(0, strings.TrimSpace(domain.FormatValue(args["kind"])))
		return dispatch.Result{}, true, nil
	case "input.complete_prefix":
		prefix := strings.TrimSpace(domain.FormatValue(args["prefix"]))
		if prefix == "" {
			prefix = string(domain.PrefixPath)
		}
		a.triggerInputPrefix(domain.InputPrefixKind(prefix))
		return dispatch.Result{Message: "Triggered " + prefix + " autocomplete"}, true, nil
	case "scope.pick":
		if id := strings.TrimSpace(domain.FormatValue(args["id"])); id != "" {
			a.switchScope(id)
			return dispatch.Result{Message: "Switched scope -> " + id}, true, nil
		}
		a.openScopePicker()
		return dispatch.Result{Message: "Scope picker"}, true, nil
	case "ui.quit":
		a.quit.Store(true)
		return dispatch.Result{Message: "Quitting mabuchii"}, true, nil
	case "app.about":
		a.openAboutModal()
		return dispatch.Result{Message: "Opened About modal"}, true, nil
	case "app.upgrade":
		msg, err := a.triggerLocalUpgrade()
		return dispatch.Result{Message: msg}, true, err
	case "app.send":
		res, err := a.execAppSend(args)
		return res, true, err
	case "pane.attach":
		target, ok := a.selectedAgentPane()
		if !ok {
			return dispatch.Result{}, true, fmt.Errorf("no live panes to attach (press n to spawn)")
		}
		if id := domain.FormatValue(args["id"]); id != "" {
			if p, ok := a.mux.Get(id); ok {
				target = p
			}
		}
		if !a.revealTerminal(target.ID) {
			return dispatch.Result{}, true, errTerminalHidden
		}
		a.terms.clearScroll(target.ID)
		a.ui.attachTerminal(target.ID)
		a.markLivePaneRead(target.ID)
		return dispatch.Result{Message: "Attached live PTY " + target.Title + " (" + a.ui.muxLeader() + " d to detach)"}, true, nil
	case "pane.detach":
		a.detachLivePane()
		return dispatch.Result{Message: "Detached from live PTY"}, true, nil
	case "pane.cycle_view":
		if a.ui.showsOverlay(overlayCard) {
			a.tellModal(overlayCard, feed.CycleView())
			f, _ := a.modalFacts(overlayCard)
			return dispatch.Result{Message: "Expanded pane view -> " + f.Extra["viewLabel"]}, true, nil
		}
		rec, ok := a.actionRecord(actionID, args)
		if !ok || rec.Kind != "pane" {
			return dispatch.Result{}, true, fmt.Errorf("no focused pane")
		}
		a.tell(pageFeed, feed.CycleCardView(rec))
		return dispatch.Result{Message: "Pane view -> " + a.feedFacts().Extra["lastLabel"]}, true, nil
	case "pane.zoom":
		if a.ui.showsOverlay(overlayCard) {
			a.tellModal(overlayCard, feed.Zoom())
			return dispatch.Result{Message: fmt.Sprintf("Expanded card zoom=%v", a.cardModalZoomed())}, true, nil
		}
		return dispatch.Result{Message: fmt.Sprintf("Pane zoom=%v", a.toggleAgentsZoom())}, true, nil
	case "pane.switch_workspace":
		a.openWorkspacePicker()
		return dispatch.Result{Message: "Choose a task to show its panes"}, true, nil
	case "pane.cycle_layout":
		layouts := []string{"grid", "columns", "stack", "focus"}
		next := layouts[0]
		for i, l := range layouts {
			if l == a.ui.paneLayout() {
				next = layouts[(i+1)%len(layouts)]
				break
			}
		}
		a.ui.setMuxLayout(next)
		return dispatch.Result{Message: "Mux layout -> " + next}, true, nil
	case "turn.cycle_view":
		if a.ui.showsOverlay(overlayCard) {
			a.tellModal(overlayCard, feed.CycleView())
			f, _ := a.modalFacts(overlayCard)
			return dispatch.Result{Message: "Expanded card view -> " + f.Extra["viewLabel"]}, true, nil
		}
		rec, ok := a.actionRecord(actionID, args)
		if !ok || rec.Kind != "turn" {
			return dispatch.Result{}, true, fmt.Errorf("no focused turn")
		}
		if a.ui.onPage(pageTasks) {
			a.tell(pageTasks, tasks.FlipCard(rec.ID)) // the page says which view it shows
			return dispatch.Result{}, true, nil
		}
		a.tell(pageFeed, feed.CycleCardView(rec))
		return dispatch.Result{Message: "Card view -> " + a.feedFacts().Extra["lastLabel"]}, true, nil
	case "turn.toggle_replies", "summary.toggle_replies":
		return a.toggleReplies(a.actionRecord(actionID, args))
	case "turn.toggle_expand", "pane.toggle_expand":
		a.toggleFeedExpand(a.actionRecord(actionID, args))
		return dispatch.Result{Message: "Toggled expanded card modal"}, true, nil
	case "artifacts.browse":
		a.openArtifactsPickerForFocused()
		return dispatch.Result{Message: "Opened artifacts picker"}, true, nil
	case "feed.pick_task":
		a.openTaskPickerForFeed()
		return dispatch.Result{Message: "Opened task picker"}, true, nil
	case "feed.pick_target":
		a.openTargetPickerForFeed()
		return dispatch.Result{Message: "Opened target pane picker"}, true, nil
	case "feed.pick_profile":
		a.openProfilePickerForFeed()
		return dispatch.Result{Message: "Opened model profile picker"}, true, nil
	case "feed.pick_project":
		a.openProjectPickerForFeed()
		return dispatch.Result{Message: "Opened project picker"}, true, nil
	case "feed.pick_cwd":
		a.openCwdPickerForFeed()
		return dispatch.Result{Message: "Opened directory picker"}, true, nil
	case "feed.expand_all":
		a.tell(pageFeed, feed.ExpandAll())
		return dispatch.Result{Message: "Toggled expand all Feed cards"}, true, nil
	case "task.fold":
		return a.foldTask(strings.TrimSpace(domain.FormatValue(args["state"])), strings.TrimSpace(domain.FormatValue(args["id"]))), true, nil
	case "task.toggle_notes":
		if domain.FormatValue(args["global"]) != "true" && (a.ui.tasksModalOpen() || a.ui.onPage(pageTasks)) {
			a.tellTasks(tasks.ToggleNotes(strings.TrimSpace(domain.FormatValue(args["id"]))))
			return dispatch.Result{}, true, nil
		}
	case "task.open_list":
		if a.ui.tasksModalOpen() {
			a.closeTasksModal()
		}
		a.openHostedPage(pageTasks, tasks.OpenList(strings.TrimSpace(domain.FormatValue(args["id"]))))
		return dispatch.Result{}, true, nil
	case "task.leave_list":
		a.tell(pageTasks, tasks.LeaveList())
		return dispatch.Result{}, true, nil
	case "checklist_item.fold":
		return a.foldChecklist(strings.TrimSpace(domain.FormatValue(args["state"])), strings.TrimSpace(domain.FormatValue(args["id"]))), true, nil
	case "ui.tree.fold":
		return a.foldTree(strings.TrimSpace(domain.FormatValue(args["state"])), strings.TrimSpace(domain.FormatValue(args["id"]))), true, nil
	case "feed.toggle_signals":
		a.tell(pageFeed, feed.Filter("signals"))
		return dispatch.Result{Message: fmt.Sprintf("Feed signals view=%s", a.feedFacts().Extra["signals"])}, true, nil
	case "feed.filter_unread":
		a.tell(pageFeed, feed.Filter("unread"))
		return dispatch.Result{Message: fmt.Sprintf("Filter unread=%s", a.feedFacts().Extra["unread"])}, true, nil
	case "feed.filter_starred":
		a.tell(pageFeed, feed.Filter("starred"))
		return dispatch.Result{Message: fmt.Sprintf("Filter starred=%s", a.feedFacts().Extra["starred"])}, true, nil
	case "feed.filter_active":
		a.tell(pageFeed, feed.Filter("active"))
		return dispatch.Result{Message: fmt.Sprintf("Filter active=%s", a.feedFacts().Extra["active"])}, true, nil
	case "feed.filter_live":
		a.tell(pageFeed, feed.Filter("live"))
		return dispatch.Result{Message: fmt.Sprintf("Filter live panes only (hide exited)=%s", a.feedFacts().Extra["liveOnly"])}, true, nil
	case "feed.filter_task":
		a.tell(pageFeed, feed.Filter("task"))
		return dispatch.Result{Message: fmt.Sprintf("Filter this task=%s", a.feedFacts().Extra["taskOnly"])}, true, nil
	case "feed.filter_reset":
		a.tell(pageFeed, feed.Filter("reset"))
		return dispatch.Result{Message: "Cleared all Feed filters"}, true, nil
	case "turn.open_pane":
		rec, ok := a.actionRecord(actionID, args)
		if !ok || rec.Kind != "turn" {
			return dispatch.Result{}, true, fmt.Errorf("no focused turn")
		}
		pid := rec.StringProp("paneId")
		if pid == "" {
			return dispatch.Result{}, true, fmt.Errorf("turn %s has no linked live pane", rec.ID)
		}
		if p, ok := a.mux.Get(pid); ok {
			target := a.ui.panesPage()
			a.openHostedPage(target, agents.Jump(pid))
			if target == pageByPane {
				a.tell(target, agents.Terminals())
			}
			return dispatch.Result{Message: "Opened live pane " + p.Title}, true, nil
		}
		return dispatch.Result{}, true, fmt.Errorf("pane %s is no longer running", pid)
	}
	return dispatch.Result{}, false, nil
}

func (a *App) toggleFeedExpand(rec domain.Record, ok bool) {
	if !ok || (rec.Kind != "turn" && rec.Kind != "pane") {
		return
	}
	if a.ui.showsOverlay(overlayCard) && a.cardModalRef() == rec.Ref() {
		a.closeCardModal()
		a.ui.setStatus("Collapsed "+rec.ID, false)
		return
	}
	a.openCardModal(rec)
}

func (a *App) foldTask(state, taskID string) dispatch.Result {
	switch {
	case a.ui.showsOverlay(overlayToday):
		a.tellModal(overlayToday, today.Fold(state, taskID))
	case a.ui.onPage(pageToday) && !a.ui.tasksModalOpen():
		a.tell(pageToday, today.Fold(state, taskID))
	case a.ui.onPage(pageDashboard) && !a.ui.tasksModalOpen():
		a.tell(pageDashboard, dashboard.Fold(state, taskID))
	default:
		a.tellTasks(tasks.Fold(state, taskID))
	}
	return dispatch.Result{}
}

func (a *App) foldChecklist(state, itemID string) dispatch.Result {
	switch {
	case a.ui.checklistModalOpen():
		a.tellModal(overlayChecklist, checklists.Fold(state, itemID))
	case a.ui.tasksModalOpen():
		a.tellModal(overlayTasks, tasks.Fold(state, itemID))
	case a.ui.onPage(pageDashboard):
		a.tell(pageDashboard, dashboard.Fold(state, itemID))
	default:
		a.tell(pageChecklists, checklists.Fold(state, itemID))
	}
	return dispatch.Result{}
}

func (a *App) foldTree(state, id string) dispatch.Result {
	rec, hasFocus := a.focusedRecord()
	switch {
	case a.ui.checklistModalOpen() || a.ui.onPage(pageChecklists):
		return a.foldChecklist(state, id)
	case a.ui.showsOverlay(overlayToday) || a.ui.tasksModalOpen() || a.ui.onPage(pageTasks) || a.ui.onPage(pageToday):
		return a.foldTask(state, id)
	case a.ui.onPage(pageDashboard):
		if hasFocus && rec.Kind == "checklist_item" {
			return a.foldChecklist(state, id)
		}
		return a.foldTask(state, id)
	case hasFocus && rec.Kind == "checklist_item" && !a.ui.onPage(pageData):
		return a.foldChecklist(state, id)
	case hasFocus && rec.Kind == "task" && !a.ui.onPage(pageData):
		return a.foldTask(state, id)
	default:
		a.tellShown(page.Command{Name: "tree_fold", Arg: cmp.Or(state, "toggle")})
		return dispatch.Result{}
	}
}
