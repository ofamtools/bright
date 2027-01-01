package app

import (
	"iter"
	"maps"
	"slices"
	"time"
	"unicode/utf8"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/activity"
	"ofam.dev/mabuchii/internal/page/agents"
	"ofam.dev/mabuchii/internal/page/agenttasks"
	"ofam.dev/mabuchii/internal/page/asks"
	"ofam.dev/mabuchii/internal/page/audio"
	"ofam.dev/mabuchii/internal/page/branches"
	"ofam.dev/mabuchii/internal/page/bypane"
	"ofam.dev/mabuchii/internal/page/checklists"
	"ofam.dev/mabuchii/internal/page/checkouts"
	"ofam.dev/mabuchii/internal/page/composer"
	"ofam.dev/mabuchii/internal/page/config"
	"ofam.dev/mabuchii/internal/page/confirm"
	"ofam.dev/mabuchii/internal/page/coordination"
	"ofam.dev/mabuchii/internal/page/custom"
	"ofam.dev/mabuchii/internal/page/dashboard"
	"ofam.dev/mabuchii/internal/page/data"
	"ofam.dev/mabuchii/internal/page/diff"
	"ofam.dev/mabuchii/internal/page/editor"
	"ofam.dev/mabuchii/internal/page/extpage"
	"ofam.dev/mabuchii/internal/page/feed"
	"ofam.dev/mabuchii/internal/page/files"
	"ofam.dev/mabuchii/internal/page/flatbranches"
	"ofam.dev/mabuchii/internal/page/focus"
	"ofam.dev/mabuchii/internal/page/form"
	"ofam.dev/mabuchii/internal/page/helpers"
	"ofam.dev/mabuchii/internal/page/lanes"
	"ofam.dev/mabuchii/internal/page/noise"
	"ofam.dev/mabuchii/internal/page/nouns"
	"ofam.dev/mabuchii/internal/page/onerelease"
	"ofam.dev/mabuchii/internal/page/pages"
	"ofam.dev/mabuchii/internal/page/project"
	"ofam.dev/mabuchii/internal/page/prompts"
	"ofam.dev/mabuchii/internal/page/prs"
	"ofam.dev/mabuchii/internal/page/pull"
	"ofam.dev/mabuchii/internal/page/qareview"
	"ofam.dev/mabuchii/internal/page/queues"
	"ofam.dev/mabuchii/internal/page/releases"
	"ofam.dev/mabuchii/internal/page/releasetiming"
	"ofam.dev/mabuchii/internal/page/replay"
	"ofam.dev/mabuchii/internal/page/result"
	"ofam.dev/mabuchii/internal/page/runs"
	"ofam.dev/mabuchii/internal/page/sandbox"
	"ofam.dev/mabuchii/internal/page/schedules"
	"ofam.dev/mabuchii/internal/page/show"
	"ofam.dev/mabuchii/internal/page/system"
	"ofam.dev/mabuchii/internal/page/tags"
	"ofam.dev/mabuchii/internal/page/tasks"
	"ofam.dev/mabuchii/internal/page/today"
	"ofam.dev/mabuchii/internal/page/topics"
	"ofam.dev/mabuchii/internal/page/undotree"
	"ofam.dev/mabuchii/internal/page/usage"
	"ofam.dev/mabuchii/internal/page/whatsnew"
	"ofam.dev/mabuchii/internal/page/writes"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
)

// pageHost holds the pages that live in their own packages. The shell knows them only by
// the page contract. Every other page is still drawn by App methods.
type pageHost struct {
	dialogs   dialogStack
	pages     map[pageID]page.Page
	keys      map[pageID][]page.Key
	modals    map[overlayKind]page.Page
	modalKeys map[overlayKind][]page.Key
	pageModal pageID          // hosted page rendered inside the single reusable overlayPage modal
	first     map[pageID]bool // pages whose keys win over the shell's
	specs     map[pageID]page.Spec
	queues    queuesHost
	kept      keptPages
	facts     frameFacts
}

func newPageHost(comp *composer.Box) *pageHost {
	h := &pageHost{
		pages: map[pageID]page.Page{}, keys: map[pageID][]page.Key{}, first: map[pageID]bool{}, specs: map[pageID]page.Spec{},
		modals: map[overlayKind]page.Page{}, modalKeys: map[overlayKind][]page.Key{},
	}
	focusPage, summaryModal := focus.Specs()
	todayPage, todayModal := today.Specs()
	feedPage, cardModal := feed.Specs(comp)
	tasksPage, tasksModal := tasks.Specs()
	checklistsPage, checklistModal := checklists.Specs()
	filesPage, filesModal := files.Specs()
	worktreesPage, reposPage := checkouts.Specs()
	decisionsPage, minePage := asks.Specs()
	for id, spec := range map[pageID]page.Spec{
		pageAgents:     agents.Spec(),
		pageConfig:     config.Spec(),
		pageData:       data.Spec(),
		pageFeed:       feedPage,
		pageFocus:      focusPage,
		pageQuestions:  decisionsPage,
		pageTasks:      tasksPage,
		pageToday:      todayPage,
		pageSchedules:  schedules.Spec(),
		pageCustom:     custom.Spec(),
		pageExtension:  extpage.Spec(),
		pageDiff:       diff.Spec(),
		pageEditor:     editor.Spec(),
		pageFiles:      filesPage,
		pageReplay:     replay.Spec(),
		pageSandbox:    sandbox.Spec(),
		pageActivity:   activity.Spec(),
		pagePrompts:    prompts.Spec(),
		pageChecklists: checklistsPage,
		pagePipelines:  runs.Spec(),
		pageShow:       show.Spec(),

		pageCoordination:  coordination.Spec(),
		pageWhatsNew:      whatsnew.Spec(),
		pageWorktrees:     worktreesPage,
		pageRepos:         reposPage,
		pageDirty:         checkouts.DirtySpec(),
		pageQueues:        queues.Spec(),
		pageByPane:        bypane.Spec(),
		pagePulls:         prs.Spec(),
		pageNoise:         noise.Spec(),
		pagePull:          pull.Spec(),
		pagePages:         pages.Spec(),
		pageNouns:         nouns.Spec(),
		pageTags:          tags.Spec(),
		pageTopics:        topics.Spec(),
		pageHelpers:       helpers.Spec(),
		pageResult:        result.Spec(),
		pageMyQuestions:   minePage,
		pageSystem:        system.Spec(),
		pageUsage:         usage.Spec(),
		pageAudio:         audio.Spec(),
		pageBranches:      branches.Spec(),
		pageFlatBranches:  flatbranches.Spec(),
		pageUndoTree:      undotree.Spec(),
		pageDashboard:     dashboard.Spec(),
		pageWrites:        writes.Spec(),
		pageLanes:         lanes.Spec(),
		pageReleases:      releases.Spec(),
		pageRelease:       onerelease.Spec(),
		pageReleaseTiming: releasetiming.Spec(),
		pageQAReview:      qareview.Spec(),
		pageAgentTasks:    agenttasks.Spec(),
		pageProject:       project.Spec(),
	} {
		h.pages[id], h.keys[id], h.first[id], h.specs[id] = spec.New(), spec.Keys, spec.KeysFirst, spec
	}
	for kind, spec := range map[overlayKind]page.Spec{
		overlayCard:      cardModal,
		overlaySummary:   summaryModal,
		overlayTasks:     tasksModal,
		overlayChecklist: checklistModal,
		overlayToday:     todayModal,
		overlayFiles:     filesModal,
	} {
		h.modals[kind], h.modalKeys[kind] = spec.New(), spec.Keys
	}
	return h
}

func (h *pageHost) resetDialog(d dialog)                              { h.dialogs.reset(d) }
func (h *pageHost) pushDialog(d dialog, shown overlayKind)            { h.dialogs.push(d, shown) }
func (h *pageHost) popDialog() overlayKind                            { return h.dialogs.pop() }
func (h *pageHost) popDialogEntry() (dialog, overlayKind, bool, bool) { return h.dialogs.popEntry() }
func (h *pageHost) dialogTop(shown overlayKind) (dialog, bool) {
	return h.dialogs.top(shown)
}
func (h *pageHost) dialogAnswer(p page.Page) func(any)           { return h.dialogs.answerOf(p) }
func (h *pageHost) dialogHolds(kind overlayKind) bool            { return h.dialogs.holds(kind) }
func (h *pageHost) dialogOf(kind overlayKind) (page.Page, bool)  { return h.dialogs.find(kind) }
func (h *pageHost) topForm(shown overlayKind) (*form.Page, bool) { return h.dialogs.topForm(shown) }

func (h *pageHost) modal(kind overlayKind) (page.Page, bool) {
	if d, ok := h.dialogs.top(kind); ok {
		return d.page(), true
	}
	return h.standingModal(kind)
}

// spec is what the page was registered with.
func (h *pageHost) spec(id pageID) page.Spec { return h.specs[id] }

func (h *pageHost) keysFirst(id pageID) bool { return h.first[id] }

// key finds the page's own key whose guard holds.
func (h *pageHost) key(id pageID, name, mode string, guards map[string]string) (page.Key, bool) {
	return matchKey(h.keys[id], name, mode, guards)
}

// activeKeys returns the page's own keys whose guard holds in mode, first match per key name.
func (h *pageHost) activeKeys(id pageID, mode string, guards map[string]string) []page.Key {
	facts := domain.Facts{Extra: guards}
	seen := map[string]bool{}
	var out []page.Key
	for _, k := range h.keys[id] {
		if k.Mode != mode || seen[k.Name] || !keymap.EvalWhen(k.When, facts) {
			continue
		}
		seen[k.Name] = true
		out = append(out, k)
	}
	return out
}

func (h *pageHost) modalKey(kind overlayKind, name, mode string, guards map[string]string) (page.Key, bool) {
	if d, ok := h.dialogs.top(kind); ok {
		return matchKey(d.keys(), name, mode, guards)
	}
	if kind == overlayPage && h.pageModal != "" {
		return matchKey(h.keys[h.pageModal], name, mode, guards)
	}
	return matchKey(h.modalKeys[kind], name, mode, guards)
}

func matchKey(keys []page.Key, name, mode string, guards map[string]string) (page.Key, bool) {
	facts := domain.Facts{Extra: guards}
	for _, k := range keys {
		if k.Name == name && k.Mode == mode && keymap.EvalWhen(k.When, facts) {
			return k, true
		}
	}
	return page.Key{}, false
}

// pageSnapshot is the page.Snapshot over the app's cache. Its time stands still: all that one
// frame draws, and all that one key does, happens at one moment.
type pageSnapshot struct {
	app    *App
	ui     *uiState
	lib    *library
	guide  *actionGuide
	search *searching
	mail   *mail
	over   *overlays
	now    time.Time
}

// The page packages ask for these by type, so a method that went missing would go unnoticed.
var _ interface {
	page.Snapshot
	page.KeyLookup
	agents.Tiling
	page.PaneFamily
	page.PaneTurns
	page.PaneUnreadTurns
	page.RecordCounter
	page.NounVersions
	page.StoredSteps
	page.UnifiedSideNavHost
	page.UndoTreeSource
	feed.TurnReads
} = pageSnapshot{}

func newPageSnapshot(a *App) pageSnapshot { return a.snapshot() }

func (a *App) snapshot() pageSnapshot {
	return pageSnapshot{app: a, ui: a.ui, lib: a.lib, guide: a.guide, search: a.search, mail: a.mail, over: a.over, now: a.frameTime()}
}

func (d pageSnapshot) Now() time.Time                 { return d.now }
func (d pageSnapshot) Starred(rec domain.Record) bool { return d.ui.isRecordStarred(rec) }
func (d pageSnapshot) TaskTitle(id string) string     { return d.ui.taskTitleByID(id) }
func (d pageSnapshot) PaneTitle(id string) string     { return d.app.paneTitleByID(id) }
func (d pageSnapshot) Search() string                 { return d.ui.pageSearch() }

func (d pageSnapshot) ProjectMark(rec domain.Record) page.ProjectMark {
	return d.lib.projectMark(rec)
}

func (d pageSnapshot) Current(ref domain.Ref) (domain.Record, bool) { return d.app.shownRecordFor(ref) }

func (d pageSnapshot) Dots(rec domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return d.app.dotStrip(rec, true)
}

func (d pageSnapshot) FocusedDot() (domain.DotSpec, bool) { return d.app.focusedDot() }

func (d pageSnapshot) Pages() iter.Seq2[string, string] {
	return func(yield func(string, string) bool) {
		for _, p := range d.app.pageRows() {
			if p.Key != "" && !yield(p.Key, p.Title) {
				return
			}
		}
	}
}

func (d pageSnapshot) KeyForMode(action, mode string) string { return d.app.keyForMode(action, mode) }
func (d pageSnapshot) PageKey(id string) string              { return d.app.wayToPage(pageID(id)) }
func (d pageSnapshot) MuxLeader() string                     { return d.ui.muxLeader() }

func (d pageSnapshot) Records(kind string) iter.Seq[domain.Record] {
	return d.app.withRevealed(kind, d.lib.cachedRecords(kind))
}

func (d pageSnapshot) LivePanes() iter.Seq[domain.Record]  { return d.app.livePanes() }
func (d pageSnapshot) Workspace(taskID string) []page.Pane { return d.app.workspace(taskID) }
func (d pageSnapshot) PaneLayout() string                  { return d.ui.paneLayout() }

func (d pageSnapshot) Artifacts(paneID, taskID string) []domain.Record {
	return d.lib.artifactsForPaneOrTask(paneID, taskID)
}

func (d pageSnapshot) Record(ref domain.Ref) (domain.Record, bool) {
	return d.app.shownRecord(ref)
}

func (d pageSnapshot) Latest(kind string, limit int) []domain.Record {
	return d.lib.latestRecords(kind, limit)
}

func (d pageSnapshot) Find(kind, search string) []domain.Record {
	return d.search.findRecords(kind, search)
}
func (d pageSnapshot) Schemas() []domain.NounSchema { return d.ui.nounSchemas() }
func (d pageSnapshot) Count(kind string) int        { return d.ui.countRecords(kind) }
func (d pageSnapshot) RecordCount(kind string) int  { return d.ui.countRecords(kind) }

func (d pageSnapshot) Text(rec domain.Record, prop string) string {
	return d.lib.propertyText(rec, prop, false)
}

func (d pageSnapshot) Style(kind string) (icon, color string) {
	icon, _, color = d.ui.nounStyle(kind, render.Palette{})
	return icon, color
}

func (d pageSnapshot) Flag(setting string, fallback bool) bool {
	return d.ui.settingBool(setting, fallback)
}

func (d pageSnapshot) HideNestedRail() bool { return d.app.hideNestedPaneRail() }
func (d pageSnapshot) UnifiedSideNav() bool { return d.app.unifiedSideNavActive() }

func (d pageSnapshot) StepRecords(pipe domain.Record) []domain.Record { return d.lib.stepRecords(pipe) }
func (d pageSnapshot) Steps(pipe domain.Record) []page.Step           { return d.lib.pipelineSteps(pipe) }
func (d pageSnapshot) Run(run domain.Record) page.RunInfo             { return d.app.runInfo(run) }
func (d pageSnapshot) FilterMode(kind string) domain.FilterModeSpec {
	return d.search.filterModeFor(kind)
}
func (d pageSnapshot) RecentLines(paneID string, n int) []string { return d.app.recentLines(paneID, n) }
func (d pageSnapshot) ChildPanes(paneID string) []domain.Record  { return d.app.childPanesFor(paneID) }
func (d pageSnapshot) PaneAlive(paneID string) bool              { return d.app.isPaneAliveForFeed(paneID) }
func (d pageSnapshot) AlivePanes() []string                      { return d.app.alivePanes() }
func (d pageSnapshot) PaneLatestTurn(paneID string) time.Time    { return d.lib.paneLatestTurn(paneID) }
func (d pageSnapshot) PaneUnreadTurns(paneID string) int         { return d.app.paneUnreadTurns(paneID) }
func (d pageSnapshot) LinkedTasks(ref domain.Ref) []string       { return d.lib.linkedTaskIDs(ref) }
func (d pageSnapshot) TrackedTasks(ref domain.Ref) []string      { return d.ui.trackedTasks(ref) }
func (d pageSnapshot) Relations(edge string) []domain.Relation   { return d.ui.relations(edge) }
func (d pageSnapshot) Replying() (domain.Ref, bool)              { return d.app.replyingThread() }
func (d pageSnapshot) Version() int64                            { return d.lib.dataVersion() }
func (d pageSnapshot) NounVersion(kinds ...string) int64         { return d.ui.nounVersion(kinds...) }
func (d pageSnapshot) RecordsVersion(kind string) int64          { return d.app.recordsVersion(kind) }
func (d pageSnapshot) Epoch() int64                              { return d.lib.dataVersion() }
func (d pageSnapshot) Graph(ref domain.Ref, depth int) page.Graph {
	return d.app.showGraphFor(ref, depth)
}
func (d pageSnapshot) Label(ref domain.Ref) string             { return d.app.labelForRef(ref) }
func (d pageSnapshot) Projects(ref domain.Ref) []domain.Record { return d.lib.projectsForRecord(ref) }
func (d pageSnapshot) MainSize() (w, h, fullW int)             { return d.app.mainSize() }
func (d pageSnapshot) TaskTree() []domain.Record {
	tree := d.ui.taskTreeRecords()
	if _, ok := d.app.revealedOf("task"); !ok {
		return tree
	}
	return slices.Collect(d.app.withRevealed("task", slices.Values(tree)))
}
func (d pageSnapshot) Links(rec domain.Record) []view.Link { return d.app.rawLinks(rec) }
func (d pageSnapshot) UndoTree() domain.UndoTreeSnapshot   { return d.app.undoTreeSnapshot() }

func (l *library) dataVersion() int64 { return l.taskIndex.version() }

func (l *library) storedRecord(ref domain.Ref) (domain.Record, bool) { return l.reads.record(ref) }

func (l *library) latestRecords(kind string, limit int) []domain.Record {
	return l.reads.latest(kind, limit)
}

// hostedFacts describes the current page. It is false for pages drawn by App methods.
func (a *App) hostedFacts() (page.Facts, bool) {
	id, ver := a.ui.currentPage(), a.lib.dataVersion()
	if f, ok, hit := a.hosted.cachedFacts(id, ver); hit {
		return f, ok
	}
	if a.hosted.factsActive(id) {
		return page.Facts{}, false
	}
	f, ok := a.factsOf(id)
	a.hosted.storeFacts(id, ver, f, ok)
	return f, ok
}

func (a *App) factsOf(id pageID) (page.Facts, bool) {
	p, ok := a.hosted.page(id)
	if !ok {
		return page.Facts{}, false
	}
	if !a.hosted.enterFacts(id) {
		return page.Facts{}, false
	}
	defer a.hosted.leaveFacts(id)
	return a.lib.storedFacts(p.Facts(newPageSnapshot(a))), true
}

// tell sends an intent to a page and carries out what it asks for. It is false when no
// hosted page has that id.
func (a *App) tell(id pageID, in page.Intent) bool {
	p, ok := a.hosted.page(id)
	if ok {
		a.do(p, in)
	}
	return ok
}

func (a *App) do(p page.Page, in page.Intent) {
	var beforeSeq uint64
	var beforePage string
	if _, isClick := in.(page.Click); isClick {
		beforeSeq, beforePage = a.recordedSeq, a.currentPageToken()
	}
	a.hosted.invalidateFacts()
	effects := p.Do(in, newPageSnapshot(a))
	a.hosted.invalidateFacts()
	a.applyPageEffects(p, a.hosted.dialogAnswer(p), effects) // capture answer before Close
	a.hosted.invalidateFacts()
	a.afterPageIntent(in, beforeSeq, beforePage)
}

func (a *App) applyPageEffects(p page.Page, answer func(any), effects []page.Effect) {
	for _, effect := range effects {
		switch e := effect.(type) {
		case page.Confirm:
			a.confirmPageEffect(p, answer, e)
		case page.Run:
			a.runPageAction(p, e)
		case page.Undo:
			a.do(p, a.undoChange(e))
		case page.Reapply:
			a.openEditFormFromChange(a.lib.currentRecordForDiff(e.Change), e.Values, e.Focus)
		case page.ShowChange:
			a.openDiffPage(e.Change)
		case page.Back:
			if e.Page != "" {
				from := a.currentPageToken()
				a.ui.standOn(pageID(e.Page))
				if rec, ok := a.lib.storedRecord(e.At); ok {
					a.tellShown(page.Reveal{Record: rec})
				}
				a.recordPageSwitch(from, a.currentPageToken())
				break
			}
			a.goBack(e.Else)
		case page.Mode:
			a.ui.setInsert(e.Insert)
			if a.ui.inlineModalOpen() {
				a.ui.setOverlayInsert(e.Insert)
			}
		case page.Each:
			a.runEach(p, e)
		case page.StopEach:
			a.run.stop()
		case page.Copy:
			a.copyText(e)
		case page.Status:
			a.ui.setStatus(e.Text, e.IsErr)
		case page.Open:
			a.openFromPage(e)
		case page.OpenDot:
			if !e.NoHistory {
				a.pushNavHistory()
			}
			if err := a.openDotTarget(e.Ref); err != nil {
				a.ui.setStatus(err.Error(), true)
			}
		case page.StepDots:
			a.dots.Step(e.Delta)
		case page.OpenModal:
			a.openModal(overlayKind(e.Kind), page.Show{Record: a.lib.storedOf(e.Record)})
		case page.GoTo:
			a.goToFromPage(pageID(e.Page))
		case page.FocusNav:
			a.focusSideTabsFromStage()
		case page.Close:
			a.closeModal()
		case page.Result:
			if answer != nil {
				answer(e.Value)
			}
		case page.Form:
			a.ui.setVimCount(0)
			if !e.Record.Ref().IsZero() {
				a.openRecordForm(e.Record)
			}
		case page.Pick:
			a.openPagePicker(p, e)
		case page.Prompt:
			a.openPagePrompt(p, e)
		case page.Ask:
			a.askPageAction(e)
		case page.UseProfile:
			a.useProfile(e.ID)
		case page.SaveDraft:
			if !a.ui.isPasting() {
				a.saveComposerDraft()
			}
		case page.SubmitPrompt:
			a.submitFeedPrompt()
		case page.PickTask:
			a.openTaskPickerForFeed()
		case page.Reply:
			a.startReply(a.lib.storedOf(e.Record))
		case page.Attach:
			if e.OnAgents {
				a.focusPanePage(e.Pane, true)
				a.runAction("pane.attach", map[string]any{"id": e.Pane})
			} else {
				a.attachLivePane(e.Pane)
			}
		case page.CopyMode:
			a.openCopyMode(e.Pane, false, e.ReturnToCard)
		case page.ScrollPane:
			a.scrollCardPane(e.Pane, e.Delta, e.Full)
		case page.Patch:
			a.applyPagePatch(p, e)
		case page.Change:
			a.changeForPage(e)
		case page.AskFirst:
			a.askFirst(e)
		case page.Delete:
			a.deleteRecordForPage(e.Ref)
		case page.InsertTask:
			a.insertTaskForPage(p, e)
		case page.Create:
			a.createRecordForPage(p, e)
		case page.Bound:
			a.executeBoundAction(e.Action, e.Args)
		case page.ReplaySetup:
			a.openReplaySetupDialog(e)
		case page.ReplaySubmit:
			a.handleReplaySubmit(e)
		case page.ReplayEditStep:
			a.handleReplayEditStep(e)
		case page.ReplayCapture:
			a.handleReplayCapture(e)
		case page.QuickTerminal:
			a.quickSpawnAndAttachTerminal(e.TaskID)
		default:
			a.doForEditor(p, e)
		}
	}
}

func (a *App) openFromPage(e page.Open) { a.openFromPageTracked(e) }

// A page can also be a modal: it is registered under an overlay kind, and ui.overlay says
// which one is open, as for every other overlay. It takes all keys while it is open.

func (a *App) openModal(kind overlayKind, start page.Show) {
	if p, ok := a.hosted.modal(kind); ok {
		a.ui.setOverlay(kind)
		a.ui.setOverlayInsert(false)
		a.hosted.opened(start.Record.Ref())
		a.do(p, start)
	}
}

// modalKey is false when no hosted modal is open, while a reply box inside it has focus,
// or for modals that use shell bindings.
func (a *App) modalKey(name, mode string) bool {
	kind := a.ui.currentOverlay()
	if a.replyFocused() || kind == overlayTasks || kind == overlayChecklist || kind == overlayPage {
		return false
	}
	p, ok := a.hosted.modal(kind)
	if !ok {
		return false
	}
	guards := a.ui.keyGuards()
	maps.Copy(guards, p.Facts(newPageSnapshot(a)).Extra)
	if a.cardModalLeaderKey(kind, name, mode, guards, p) {
		return true
	}
	if k, ok := a.hosted.modalKey(kind, name, mode, guards); ok {
		a.tellOpenModal(k.Intent)
	} else {
		if guards["leader"] == "true" {
			a.do(p, page.Command{Name: "clear_leader"})
		}
		if !a.over.dialogOpen() && !a.ui.isPasting() {
			a.modalBoundKey(name)
		}
	}
	return true
}

// hostedModalKey dispatches a key to a hosted modal that also uses shell bindings.
func (a *App) hostedModalKey(kind overlayKind, name, mode string) bool {
	p, ok := a.hosted.modal(kind)
	if !ok {
		return false
	}
	guards := a.ui.keyGuards()
	maps.Copy(guards, p.Facts(newPageSnapshot(a)).Extra)
	k, ok := a.hosted.modalKey(kind, name, mode, guards)
	if !ok {
		return false
	}
	if k.EndsCount {
		a.ui.takeVimCount(0)
	}
	a.do(p, k.Intent)
	return true
}

func (a *App) modalMotion(kind overlayKind, boxH int) motionTarget {
	f, ok := a.modalFacts(kind)
	if !ok {
		return motionTarget{}
	}
	return cursorTarget(f.Cursor, boxH, func(i int) { a.tellModal(kind, page.Select{Index: i}) })
}

// confirmBox gives a confirmation the room that its text needs, as far as there is any.
func (u *uiState) confirmBox(r render.Rect, d *confirm.Dialog) render.Rect {
	box := u.modalBox(r)
	h := max(box.H, min(r.H-2, d.Height(box.W)))
	box.Y, box.H = r.Y+(r.H-h)/2, h
	return box
}

// drawHostedModal is false when no hosted modal is open.
func (a *App) drawHostedModal(r render.Rect, pal render.Palette) bool {
	kind := a.ui.currentOverlay()
	if kind == overlayPage {
		return a.drawPageModal(r, pal)
	}
	p, ok := a.hosted.modal(kind)
	if !ok {
		return false
	}
	box := a.cardModalBox(r)
	if kind == overlayTasks || kind == overlayChecklist {
		box = tasks.ModalBox(r, newPageSnapshot(a))
	} else if a.over.dialogOpen() {
		box = a.over.formBox(r, a.ui.dialogBox(r))
		if fp, ok := p.(*form.Page); ok && fp.Flipped() {
			box = a.flipBox(r, box, fp)
		}
		if d, ok := p.(*confirm.Dialog); ok { // what somebody says yes to has to be readable
			box = a.ui.confirmBox(r, d)
			d.Shown(time.Now())
		}
	}
	a.do(p, page.Settle{W: box.W, H: box.H, Scrolloff: a.ui.scrolloff()})
	if !a.ui.showsOverlay(kind) {
		return true // it closed itself
	}
	a.ui.setOverlayRect(box)
	var terminals []render.Rect
	p.Draw(page.Canvas{
		Screen:   a.screen,
		Area:     box,
		Palette:  pal,
		Live:     true,
		Terminal: leftOut(&terminals, func(t page.Terminal) { a.drawModalTerminal(t, pal) }),
		Inset:    a.replyInset(replyInCard, pal),
	}, newPageSnapshot(a))
	if f, ok := a.modalFacts(kind); ok && f.Search != nil {
		a.chrome.markMatches(box, f, terminals, pal)
	}
	if a.over.dialogOpen() && ((kind != overlayForm && kind != overlayConfirm) || a.ui.inPasteMode()) {
		a.drawPrefix(box, pal)
	}
	return true
}

func (a *App) tellShown(in page.Intent) bool { return a.tell(a.ui.currentPage(), in) }

// pageKey offers a key to the current page's own keys.
func (a *App) pageKey(name, mode string) bool {
	f, ok := a.hostedFacts()
	if !ok {
		return false
	}
	guards := a.ui.keyGuards()
	maps.Copy(guards, f.Extra)
	k, ok := a.hosted.key(a.ui.currentPage(), name, mode, guards)
	if !ok {
		return false
	}
	if mode == "normal" {
		switch a.pageMinorOverride(a.ui.currentPage(), name, a.baseFacts) {
		case pageMinorEnabled:
			return false // yield to minor.page.<id> store binding in keymap resolver
		case pageMinorDisabled:
			return true // explicitly disabled in minor.page.<id>: suppress hardcoded Spec().Keys
		}
	}
	in := k.Intent
	if k.EndsCount {
		cnt := a.ui.takeVimCount(0)
		if c, ok := in.(page.Command); ok && c.N == 0 && cnt > 0 {
			c.N = cnt
			in = c
		}
	}
	return a.tellPageKey(in)
}

// hintBindings are the active bindings that the bottom bar and the inspector name. A key
// that the page shown takes itself is left out: its hint would name what the key does elsewhere.
func (a *App) hintBindings(facts domain.Facts) []keymap.Binding {
	if cached, ok := a.hosted.cachedHints(facts); ok {
		return cached
	}
	all := a.keymap.ActiveBindings(facts)
	f, ok := a.hostedFacts()
	if !ok || facts.OverlayOpen || a.inputMode() != "normal" {
		a.hosted.storeHints(facts, all)
		return all
	}
	guards := a.ui.keyGuards()
	maps.Copy(guards, f.Extra)
	res := slices.DeleteFunc(all, func(b keymap.Binding) bool {
		if keymap.IsPageMinorMode(b.Mode) {
			return false
		}
		_, taken := a.hosted.key(pageID(facts.Page), b.Key, "normal", guards)
		return taken
	})
	a.hosted.storeHints(facts, res)
	return res
}

// pageSearchBox is the current page's own search box. It is false for a page that uses a
// buffer of the shell.
func (a *App) pageSearchBox() (page.SearchBox, bool) {
	f, _ := a.hostedFacts()
	if f.Search == nil {
		return page.SearchBox{}, false
	}
	return *f.Search, true
}

// searchBox is the search text of the current page, wherever it is kept.
func (a *App) searchBox() page.SearchBox {
	if box, ok := a.pageSearchBox(); ok {
		return box
	}
	buf := a.activeSearchBuf()
	return page.SearchBox{Text: buf.String(), Caret: buf.Cursor()}
}

func (a *App) clearSearch() {
	if _, ok := a.pageSearchBox(); ok {
		a.tellShown(page.Search{Op: "clear"})
	} else {
		a.activeSearchBuf().Clear()
	}
}

func (a *App) pasteSearch(text string) {
	if _, ok := a.pageSearchBox(); ok {
		a.tellShown(page.Search{Paste: text})
	} else {
		a.activeSearchBuf().InsertText(text)
	}
}

// pageType and pageEdit send typed text and readline operations to the current page: to
// its search box while that is open, or else to the text it is editing.
func (a *App) pageType(r rune) {
	if a.over.dialogOpen() {
		a.tellOpenModal(page.Type{Rune: r})
		return
	}
	if kind := a.ui.inlineModal(); kind != overlayNone {
		a.tellModal(kind, page.Type{Rune: r})
		return
	}
	if a.pageSearching() {
		a.tellShown(page.Search{Rune: r})
	} else if a.pageEditing() {
		a.tellShown(page.Type{Rune: r})
	}
}

func (a *App) pageEdit(op string) {
	if a.over.dialogOpen() {
		a.tellOpenModal(page.Edit{Op: op})
		return
	}
	if kind := a.ui.inlineModal(); kind != overlayNone {
		a.tellModal(kind, page.Edit{Op: op})
		return
	}
	if a.pageSearching() {
		a.tellShown(page.Search{Op: op})
	} else if a.pageEditing() {
		a.tellShown(page.Edit{Op: op})
	}
}

// pageCaret is the caret in the page's text and the length of that text.
func (a *App) pageCaret() (at, size int, ok bool) {
	if f, open := a.dialogFacts(); open {
		return f.Caret, f.TextLen, f.Editing || f.CaretMotions
	}
	if kind := a.ui.inlineModal(); kind != overlayNone {
		if f, has := a.modalFacts(kind); has && f.Editing {
			return f.Caret, f.TextLen, true
		}
		return 0, 0, false
	}
	if a.pageSearching() {
		box, _ := a.pageSearchBox()
		return box.Caret, utf8.RuneCountInString(box.Text), true
	}
	if a.pageEditing() {
		f, _ := a.hostedFacts()
		return f.Caret, f.TextLen, true
	}
	return 0, 0, false
}

// pageEditing is true while typed text goes to the current page.
func (a *App) pageEditing() bool {
	if !a.ui.pageHasText() {
		return false
	}
	f, _ := a.hostedFacts()
	return f.Editing
}

func (a *App) hostedMotion(body int) motionTarget {
	f, _ := a.hostedFacts()
	return cursorTarget(f.Cursor, body, func(i int) { a.tellShown(page.Select{Index: i}) })
}

// cursorTarget is a page's cursor in a space of body lines.
func cursorTarget(c page.Cursor, body int, set func(int)) motionTarget {
	if c.RowHeight == 0 {
		return motionTarget{}
	}
	return motionTarget{
		get:         func() int { return c.At },
		set:         set,
		size:        c.Size,
		rows:        max(1, (body-c.Chrome)/c.RowHeight),
		cols:        max(1, c.Columns),
		viewTop:     c.ViewTop,
		viewBottom:  c.ViewBottom,
		hasViewport: c.HasViewport,
	}
}

func (a *App) drawHostedPage(r render.Rect, pal render.Palette) {
	now := a.frameTime()
	a.feedWork(now)
	a.feedSystem(now)
	a.feedAudio(now)
	a.feedPulls()
	a.feedPull()
	a.feedHelpers(now)
	r, tabbed := a.drawWorkTabs(r, pal)
	if p, ok := a.hosted.page(a.ui.currentPage()); ok {
		at, over := a.ui.currentPage(), a.ui.currentOverlay()
		a.tellShown(page.Settle{W: r.W, H: r.H, Covered: a.ui.inlineModalOpen(), Scrolloff: a.ui.scrolloff()})
		if at != a.ui.currentPage() || over != a.ui.currentOverlay() {
			a.markDirty() // the answer of a tool led elsewhere in the middle of this frame
		}
		var terminals []render.Rect
		p.Draw(page.Canvas{
			Screen: a.screen, Area: r, Palette: pal, Tabbed: tabbed,
			Live: !a.ui.inlineModalOpen() && !a.sideTabsFocused(), Covered: a.ui.inlineModalOpen(),
			Terminal: leftOut(&terminals, func(t page.Terminal) { a.drawPageTerminal(t, pal) }),
			Inset:    a.replyInset(string(a.ui.currentPage()), pal),
		}, newPageSnapshot(a))
		a.hosted.invalidateFacts()
		if f, ok := a.hostedFacts(); ok {
			a.chrome.markMatches(r, f, terminals, pal)
		}
	}
}

// hostedWakeDue reports whether the page on screen asked to be redrawn by now.
func (o *overlays) hostedWakeDue(now time.Time) bool {
	p, ok := o.hosted.page(o.ui.currentPage())
	return ok && wakeDue(p, now)
}

// modalWakeDue reports whether the modal over the page asked to be redrawn by now. It is apart
// from hostedWakeDue because some pages also read git again when their own time has come.
func (o *overlays) modalWakeDue(now time.Time) bool {
	if !o.ui.hasOverlay() {
		return false
	}
	p, ok := o.hosted.modal(o.ui.currentOverlay())
	return ok && wakeDue(p, now)
}

func wakeDue(p page.Page, now time.Time) bool {
	w, ok := p.(page.Waker)
	if !ok {
		return false
	}
	at := w.WakeAt()
	return !at.IsZero() && !now.Before(at)
}

// openHostedPage goes to a page and tells it what to show.
func (a *App) openHostedPage(id pageID, in page.Intent) {
	id = a.ui.shownPage(id)
	if id != pageDashboard {
		a.clearOmniReturnAndPageModal()
	}
	a.ui.standOn(id)
	a.tell(id, in)
}

// cachedRecords is the loaded list of one noun, lazily creating a cache entry on demand
// when a page asks for a noun that is not eagerly preloaded.
func (l *library) cachedRecords(kind string) iter.Seq[domain.Record] {
	list, _ := l.ui.pageList(kind, l.ui.showsProperties())
	return slices.Values(list)
}

// recordFor finds one record for an action, in memory first. What another process has just saved
// counts too, so a frame asks shownRecordFor instead.
func (a *App) recordFor(ref domain.Ref) (domain.Record, bool) {
	return a.recordOr(ref, func() (domain.Record, bool) {
		rec, err := a.stored(a.ctxBG(), ref)
		return rec, err == nil
	})
}

// shownRecordFor finds one record for a frame, only in memory.
func (a *App) shownRecordFor(ref domain.Ref) (domain.Record, bool) {
	return a.recordOr(ref, func() (domain.Record, bool) { return a.reads.record(ref) })
}

func (a *App) recordOr(ref domain.Ref, saved func() (domain.Record, bool)) (domain.Record, bool) {
	if ref.Kind == "pane" {
		if p, ok := a.livePane(ref.ID); ok {
			return a.mail.livePaneRecord(p), true
		}
	}
	if rec, ok := a.ui.loaded(ref); ok {
		return rec, true
	}
	if rec, ok := saved(); ok {
		return rec, true
	}
	return a.virtualFSRecord(ref)
}

func (u *uiState) nounSchemas() []domain.NounSchema { return u.cachedSchemas() }

func (u *uiState) countRecords(kind string) int { return u.countOf(kind) }

func (u *uiState) pageSearch() string { return u.searchBuffer().String() }

func (a *App) useProfile(id string) { a.composer.SetProfile(id) }

// pageSearching is true while typed text goes to the current page's own search box.
func (a *App) pageSearching() bool {
	if a.ui.hasOverlay() || !a.ui.isSearchEditing() {
		return false
	}
	_, own := a.pageSearchBox()
	return own
}

// pageHasText is false while an overlay or the search box takes the text.
func (u *uiState) pageHasText() bool {
	return !u.hasOverlay() && !u.isSearchEditing()
}

// keyGuards are the guard names the shell adds for page keys.
func (u *uiState) keyGuards() map[string]string {
	guards := map[string]string{}
	if u.currentVimCount() > 0 {
		guards["counting"] = "true"
	}
	if u.isPasting() {
		guards["pasting"] = "true"
	}
	return guards
}
