package app

import (
	"context"
	"iter"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"bright/internal/buildinfo"
	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/page"
	"bright/internal/page/activity"
	"bright/internal/page/agents"
	"bright/internal/page/asks"
	"bright/internal/page/branches"
	"bright/internal/page/bypane"
	"bright/internal/page/checklists"
	"bright/internal/page/checkouts"
	"bright/internal/page/composer"
	"bright/internal/page/config"
	"bright/internal/page/confirm"
	"bright/internal/page/coordination"
	"bright/internal/page/custom"
	"bright/internal/page/data"
	"bright/internal/page/diff"
	"bright/internal/page/feed"
	"bright/internal/page/files"
	"bright/internal/page/focus"
	"bright/internal/page/form"
	"bright/internal/page/helpers"
	"bright/internal/page/noise"
	"bright/internal/page/nouns"
	"bright/internal/page/picker"
	"bright/internal/page/pipelines"
	"bright/internal/page/prompts"
	"bright/internal/page/prs"
	"bright/internal/page/pull"
	"bright/internal/page/questions"
	"bright/internal/page/queues"
	"bright/internal/page/replay"
	"bright/internal/page/result"
	"bright/internal/page/runs"
	"bright/internal/page/sandbox"
	"bright/internal/page/schedules"
	"bright/internal/page/show"
	"bright/internal/page/system"
	"bright/internal/page/tasks"
	"bright/internal/page/today"
	"bright/internal/page/topics"
	"bright/internal/page/whatsnew"
	"bright/internal/render"
	"bright/internal/view"
)

// pageHost holds the pages that live in their own packages. The shell knows them only by
// the page contract. Every other page is still drawn by App methods.
type pageHost struct {
	dialogs   dialogStack
	pages     map[pageID]page.Page
	keys      map[pageID][]page.Key
	modals    map[overlayKind]page.Page
	modalKeys map[overlayKind][]page.Key
	first     map[pageID]bool     // pages whose keys win over the shell's
	standIn   func(pageID) pageID // the page that is drawn under this ID
	queues    queuesHost
}

func newPageHost(comp *composer.Box) *pageHost {
	h := &pageHost{
		pages: map[pageID]page.Page{}, keys: map[pageID][]page.Key{}, first: map[pageID]bool{},
		modals: map[overlayKind]page.Page{}, modalKeys: map[overlayKind][]page.Key{},
		standIn: func(id pageID) pageID { return id },
	}
	focusPage, summaryModal := focus.Specs()
	todayPage, todayModal := today.Specs()
	feedPage, cardModal := feed.Specs(comp)
	tasksPage, tasksModal := tasks.Specs()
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
		pageDiff:       diff.Spec(),
		pageFiles:      filesPage,
		pageReplay:     replay.Spec(),
		pageSandbox:    sandbox.Spec(),
		pageActivity:   activity.Spec(),
		pagePrompts:    prompts.Spec(),
		pageChecklists: checklists.Spec(),
		pagePipelines:  runs.Spec(),
		pageShow:       show.Spec(),

		pageCoordination: coordination.Spec(),
		pageWhatsNew:     whatsnew.Spec(),
		pageWorktrees:    worktreesPage,
		pageRepos:        reposPage,
		pageDirty:        checkouts.DirtySpec(),
		pageQueues:       queues.Spec(),
		pageByPane:       bypane.Spec(),
		pagePulls:        prs.Spec(),
		pageNoise:        noise.Spec(),
		pagePull:         pull.Spec(),
		pageNouns:        nouns.Spec(),
		pageTopics:       topics.Spec(),
		pageHelpers:      helpers.Spec(),
		pageResult:       result.Spec(),
		pageMyQuestions:  minePage,
		pageAsksBefore:   questions.Spec(),
		pageSystem:       system.Spec(),
		pageBranches:     branches.Spec(),
		pageLanes:        pipelines.LanesSpec(),

		pagePipelinesBefore: pipelines.Spec(),
	} {
		h.pages[id], h.keys[id], h.first[id] = spec.New(), spec.Keys, spec.KeysFirst
	}
	for kind, spec := range map[overlayKind]page.Spec{
		overlayCard:    cardModal,
		overlaySummary: summaryModal,
		overlayTasks:   tasksModal,
		overlayToday:   todayModal,
		overlayFiles:   filesModal,
	} {
		h.modals[kind], h.modalKeys[kind] = spec.New(), spec.Keys
	}
	return h
}

func (h *pageHost) page(id pageID) (page.Page, bool) {
	p, ok := h.pages[h.standIn(id)]
	return p, ok
}

func (h *pageHost) resetDialog(d dialog)                   { h.dialogs.reset(d) }
func (h *pageHost) pushDialog(d dialog, shown overlayKind) { h.dialogs.push(d, shown) }
func (h *pageHost) popDialog() overlayKind                 { return h.dialogs.pop() }
func (h *pageHost) popDialogEntry() (dialog, overlayKind)  { return h.dialogs.popEntry() }
func (h *pageHost) dialogTop(shown overlayKind) (dialog, bool) {
	return h.dialogs.top(shown)
}
func (h *pageHost) dialogAnswer(p page.Page) func(any)           { return h.dialogs.answerOf(p) }
func (h *pageHost) dialogHolds(kind overlayKind) bool            { return h.dialogs.holds(kind) }
func (h *pageHost) topForm(shown overlayKind) (*form.Page, bool) { return h.dialogs.topForm(shown) }

func (h *pageHost) modal(kind overlayKind) (page.Page, bool) {
	if d, ok := h.dialogs.top(kind); ok {
		return d.page(), true
	}
	p, ok := h.modals[kind]
	return p, ok
}

// drawInstead sets which page takes the place of another one.
func (h *pageHost) drawInstead(standIn func(pageID) pageID) { h.standIn = standIn }

func (h *pageHost) keysFirst(id pageID) bool { return h.first[h.standIn(id)] }

// key finds the page's own key whose guard holds.
func (h *pageHost) key(id pageID, name, mode string, guards map[string]string) (page.Key, bool) {
	return matchKey(h.keys[h.standIn(id)], name, mode, guards)
}

// activeKeys returns the page's own keys whose guard holds in mode, first match per key name.
func (h *pageHost) activeKeys(id pageID, mode string, guards map[string]string) []page.Key {
	facts := domain.Facts{Extra: guards}
	seen := map[string]bool{}
	var out []page.Key
	for _, k := range h.keys[h.standIn(id)] {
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

// pageSnapshot is the page.Snapshot over the app's cache.
type pageSnapshot struct{ app *App }

func newPageSnapshot(a *App) pageSnapshot { return pageSnapshot{app: a} }

func (d pageSnapshot) Now() time.Time                 { return time.Now() }
func (d pageSnapshot) Starred(rec domain.Record) bool { return d.app.isRecordStarred(rec) }
func (d pageSnapshot) TaskTitle(id string) string     { return d.app.taskTitleByID(id) }
func (d pageSnapshot) PaneTitle(id string) string     { return d.app.paneTitleByID(id) }
func (d pageSnapshot) Search() string                 { return d.app.pageSearch() }

func (d pageSnapshot) ProjectTitle(rec domain.Record) string {
	return d.app.projectTitleOf(rec)
}

func (d pageSnapshot) ProjectMark(rec domain.Record) page.ProjectMark {
	return d.app.projectMark(rec)
}

func (d pageSnapshot) Current(ref domain.Ref) (domain.Record, bool) { return d.app.recordFor(ref) }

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

func (d pageSnapshot) WithPageKeys(version, text string) string {
	return domain.PageWords(text, namesFixedNumbers(version), d.wayTo)
}

func (d pageSnapshot) StepsWithPageKeys(version string, steps []domain.ChangeStep) []domain.ChangeStep {
	return domain.PageSteps(steps, namesFixedNumbers(version), d.wayTo)
}

func (d pageSnapshot) wayTo(id string) string { return d.app.wayToPage(pageID(id)) }

func namesFixedNumbers(version string) bool {
	return !buildinfo.Newer(version, domain.FixedNumbersUntil)
}

func (d pageSnapshot) Records(kind string) iter.Seq[domain.Record] {
	return d.app.withRevealed(kind, d.app.cachedRecords(kind))
}

func (d pageSnapshot) LivePanes() iter.Seq[domain.Record]  { return d.app.livePanes() }
func (d pageSnapshot) Workspace(taskID string) []page.Pane { return d.app.workspace(taskID) }
func (d pageSnapshot) PaneLayout() string                  { return d.app.paneLayout() }

func (d pageSnapshot) Artifacts(paneID, taskID string) []domain.Record {
	return d.app.artifactsForPaneOrTask(paneID, taskID)
}

func (d pageSnapshot) Record(ref domain.Ref) (domain.Record, bool) {
	return d.app.shownRecord(ref)
}

func (d pageSnapshot) Latest(kind string, limit int) []domain.Record {
	return d.app.latestRecords(kind, limit)
}

func (d pageSnapshot) Find(kind, search string) []domain.Record {
	return d.app.findRecords(kind, search)
}
func (d pageSnapshot) Schemas() []domain.NounSchema { return d.app.nounSchemas() }
func (d pageSnapshot) Count(kind string) int        { return d.app.countRecords(kind) }

func (d pageSnapshot) Text(rec domain.Record, prop string) string {
	return d.app.propertyText(rec, prop, false)
}

func (d pageSnapshot) Style(kind string) (icon, color string) {
	icon, _, color = d.app.nounStyle(kind, render.Palette{})
	return icon, color
}

func (d pageSnapshot) Flag(setting string, fallback bool) bool {
	return d.app.settingBool(setting, fallback)
}

func (d pageSnapshot) StepRecords(pipe domain.Record) []domain.Record { return d.app.stepRecords(pipe) }
func (d pageSnapshot) Steps(pipe domain.Record) []page.Step           { return d.app.pipelineSteps(pipe) }
func (d pageSnapshot) Run(run domain.Record) page.RunInfo             { return d.app.runInfo(run) }
func (d pageSnapshot) FilterMode(kind string) domain.FilterModeSpec   { return d.app.filterModeFor(kind) }
func (d pageSnapshot) RecentLines(paneID string, n int) []string      { return d.app.recentLines(paneID, n) }
func (d pageSnapshot) ChildPanes(paneID string) []domain.Record       { return d.app.childPanesFor(paneID) }
func (d pageSnapshot) PaneAlive(paneID string) bool                   { return d.app.isPaneAliveForFeed(paneID) }
func (d pageSnapshot) AlivePanes() []string                           { return d.app.alivePanes() }
func (d pageSnapshot) PaneLatestTurn(paneID string) time.Time         { return d.app.paneLatestTurn(paneID) }
func (d pageSnapshot) LinkedTasks(ref domain.Ref) []string            { return d.app.linkedTaskIDs(ref) }
func (d pageSnapshot) TrackedTasks(ref domain.Ref) []string           { return d.app.trackedTasks(ref) }
func (d pageSnapshot) Relations(edge string) []domain.Relation        { return d.app.relations(edge) }
func (d pageSnapshot) Replying() (domain.Ref, bool)                   { return d.app.replyingThread() }
func (d pageSnapshot) Version() int64                                 { return d.app.dataVersion() }
func (d pageSnapshot) RecordsVersion(kind string) int64               { return d.app.recordsVersion(kind) }
func (d pageSnapshot) Epoch() int64                                   { return d.app.dataVersion() }
func (d pageSnapshot) Graph(ref domain.Ref, depth int) page.Graph {
	return d.app.showGraphFor(ref, depth)
}
func (d pageSnapshot) Label(ref domain.Ref) string             { return d.app.labelForRef(ref) }
func (d pageSnapshot) Projects(ref domain.Ref) []domain.Record { return d.app.projectsForRecord(ref) }
func (d pageSnapshot) MainSize() (w, h, fullW int)             { return d.app.mainSize() }
func (d pageSnapshot) TaskTree() []domain.Record {
	tree := d.app.taskTreeRecords()
	if _, ok := d.app.revealedOf("task"); !ok {
		return tree
	}
	return slices.Collect(d.app.withRevealed("task", slices.Values(tree)))
}
func (d pageSnapshot) Links(rec domain.Record) []view.Link { return d.app.rawLinks(rec) }

func (a *App) dataVersion() int64 { return a.taskIndex.version() }

func (a *App) showRef() domain.Ref {
	f, ok := a.factsOf(pageShow)
	if !ok {
		return domain.Ref{}
	}
	return domain.Ref{Kind: f.Extra["refKind"], ID: f.Extra["refId"]}
}

func (a *App) showHasStack() bool {
	f, ok := a.factsOf(pageShow)
	return ok && f.Extra["stack"] != "" && f.Extra["stack"] != "0"
}

func (a *App) storedRecord(ref domain.Ref) (domain.Record, bool) { return a.reads.record(ref) }

func (a *App) latestRecords(kind string, limit int) []domain.Record {
	return a.reads.latest(kind, limit)
}

// hostedFacts describes the current page. It is false for pages drawn by App methods.
func (a *App) hostedFacts() (page.Facts, bool) { return a.factsOf(a.ui.page) }

func (a *App) factsOf(id pageID) (page.Facts, bool) {
	p, ok := a.hosted.page(id)
	if !ok {
		return page.Facts{}, false
	}
	return a.storedFacts(p.Facts(newPageSnapshot(a))), true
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
	answer := a.hosted.dialogAnswer(p) // before Close drops the dialog
	for _, effect := range p.Do(in, newPageSnapshot(a)) {
		switch e := effect.(type) {
		case page.Run:
			err := a.runAction(e.Action, e.Args)
			a.refreshCacheIfNeeded()
			a.do(p, page.Finished{Action: e.Action, Err: err})
		case page.Undo:
			a.do(p, a.undoChange(e))
		case page.Reapply:
			a.openEditFormFromChange(a.currentRecordForDiff(e.Change), e.Values, e.Focus)
		case page.ShowChange:
			a.openDiffPage(e.Change)
		case page.Back:
			if e.Page != "" {
				a.ui.page = pageID(e.Page)
				break
			}
			a.goBack(e.Else)
		case page.Mode:
			a.setInsert(e.Insert)
			if a.tasksModalOpen() {
				a.ui.overlayInsert = e.Insert
			}
		case page.Each:
			a.runEach(p, e)
		case page.StopEach:
			a.run.stop()
		case page.Copy:
			a.copyText(e)
		case page.Status:
			a.setStatus(e.Text, e.IsErr)
		case page.Open:
			a.openFromPage(e)
		case page.Follow:
			e.Record = a.storedOf(e.Record)
			if !e.NoHistory {
				a.ui.vimCount = 0
			}
			if !e.Record.Ref().IsZero() {
				if e.NoHistory && page.IsAsk(e.Record.Kind) {
					a.openQuestionsPageFor(e.Record)
				} else {
					a.deepLinkRecord(e.Record)
				}
			}
		case page.OpenDot:
			if !e.NoHistory {
				a.pushNavHistory()
			}
			if err := a.openDotTarget(e.Ref); err != nil {
				a.setStatus(err.Error(), true)
			}
		case page.StepDots:
			a.stepDots(e.Delta)
		case page.OpenModal:
			a.openModal(overlayKind(e.Kind), page.Show{Record: a.storedOf(e.Record)})
		case page.GoTo:
			a.pushNavHistory()
			a.ui.page = pageID(e.Page)
		case page.Close:
			a.closeModal()
		case page.Result:
			if answer != nil {
				answer(e.Value)
			}
		case page.Form:
			a.ui.vimCount = 0
			if !e.Record.Ref().IsZero() {
				a.openRecordForm(e.Record)
			}
		case page.Pick:
			a.openPagePicker(p, e)
		case page.Prompt:
			a.openPagePrompt(p, e)
		case page.Ask:
			a.actionForm(e.Action, e.Args)
		case page.UseProfile:
			a.useProfile(e.ID)
		case page.SaveDraft:
			if !a.ui.pasting {
				a.saveComposerDraft()
			}
		case page.SubmitPrompt:
			a.submitFeedPrompt()
		case page.PickTask:
			a.openTaskPickerForFeed()
		case page.Reply:
			a.startReply(a.storedOf(e.Record))
		case page.Attach:
			if e.OnAgents {
				a.tell(pageAgents, agents.Jump(e.Pane))
				a.runAction("pane.attach", map[string]any{"id": e.Pane})
			} else {
				a.attachLivePane(e.Pane)
			}
		case page.CopyMode:
			a.openCopyMode(e.Pane, false, e.ReturnToCard)
		case page.ScrollPane:
			a.scrollCardPane(e.Pane, e.Delta, e.Full)
		case page.Patch:
			_, err := a.store.Patch(context.Background(), e.Ref, e.Props)
			if err != nil && e.Status {
				a.setStatus(a.store.NotSaved(context.Background(), e.Ref, err).Error(), true)
			}
			a.refreshCacheIfNeeded()
			if e.Action != "" {
				a.do(p, page.Finished{Action: e.Action, Err: err})
			}
		case page.Delete:
			_ = a.store.Delete(context.Background(), e.Ref)
			a.refreshCacheIfNeeded()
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
		}
	}
}

func (a *App) openFromPage(e page.Open) {
	if !e.NoHistory {
		a.pushNavHistory()
	}
	if e.Missing != nil {
		if _, err := a.store.Get(a.ctxBG(), e.Ref); err != nil {
			_, _ = a.store.Upsert(a.ctxBG(), e.Ref.Kind, e.Ref.ID, e.Missing)
		}
	}
	a.openHomeRef(e.Ref)
}

func (a *App) openPagePicker(p page.Page, e page.Pick) {
	items := make([]picker.Item, len(e.Choices))
	for i, c := range e.Choices {
		items[i] = picker.Item{ID: c.ID, Label: c.Label, Detail: c.Detail, Badge: c.Badge, Color: c.Color}
	}
	choose := func(id string) {
		if e.Action == "" {
			a.do(p, page.Command{Name: e.Arg, Arg: id})
			return
		}
		args := make(map[string]any, len(e.Args)+1)
		for k, v := range e.Args {
			args[k] = v
		}
		args[e.Arg] = id
		a.runAction(e.Action, args)
	}
	if e.Many {
		selected := map[string]bool{}
		for _, id := range e.Selected {
			selected[id] = true
		}
		ask := form.DropdownAsk{FieldIdx: -1, Title: e.Title, MultiSelect: true, Items: items, Selected: selected, Everything: e.Everything}
		a.openDropdownDialog(ask, false, func(ids []string) { choose(strings.Join(ids, ",")) }, nil, nil)
		return
	}
	a.openPicker(e.Title, e.Hint, items, func(item picker.Item) { choose(item.ID) })
	a.enablePickerCreate(e.Create)
}

// A page can also be a modal: it is registered under an overlay kind, and ui.overlay says
// which one is open, as for every other overlay. It takes all keys while it is open.

func (a *App) openModal(kind overlayKind, start page.Show) {
	if p, ok := a.hosted.modal(kind); ok {
		a.ui.overlay = kind
		a.ui.overlayInsert = false
		a.do(p, start)
	}
}

// modalKey is false when no hosted modal is open, while a reply box inside it has focus,
// or for modals that use shell bindings.
func (a *App) modalKey(name, mode string) bool {
	if a.replyFocused() {
		return false
	}
	kind := a.ui.overlay
	if kind == overlayTasks {
		return false
	}
	p, ok := a.hosted.modal(kind)
	if !ok {
		return false
	}
	guards := a.keyGuards()
	maps.Copy(guards, p.Facts(newPageSnapshot(a)).Extra)
	if k, ok := a.hosted.modalKey(kind, name, mode, guards); ok {
		a.tellOpenModal(k.Intent)
	} else if guards["leader"] == "true" {
		a.do(p, page.Command{Name: "clear_leader"})
	}
	return true
}

// hostedModalKey dispatches a key to a hosted modal that also uses shell bindings.
func (a *App) hostedModalKey(kind overlayKind, name, mode string) bool {
	p, ok := a.hosted.modal(kind)
	if !ok {
		return false
	}
	guards := a.keyGuards()
	maps.Copy(guards, p.Facts(newPageSnapshot(a)).Extra)
	k, ok := a.hosted.modalKey(kind, name, mode, guards)
	if !ok {
		return false
	}
	if k.EndsCount {
		a.takeVimCount(0)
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
func (a *App) confirmBox(r render.Rect, d *confirm.Dialog) render.Rect {
	box := a.modalBox(r)
	h := max(box.H, min(r.H-2, d.Height(box.W)))
	box.Y, box.H = r.Y+(r.H-h)/2, h
	return box
}

// drawHostedModal is false when no hosted modal is open.
func (a *App) drawHostedModal(r render.Rect, pal render.Palette) bool {
	kind := a.ui.overlay
	p, ok := a.hosted.modal(kind)
	if !ok {
		return false
	}
	box := a.cardModalBox(r)
	if kind == overlayTasks {
		box = tasks.ModalBox(r, newPageSnapshot(a))
	} else if a.dialogOpen() {
		box = a.formBox(r, a.modalBox(r))
		if d, ok := p.(*confirm.Dialog); ok { // what somebody says yes to has to be readable
			box = a.confirmBox(r, d)
			d.Shown(time.Now())
		}
	}
	a.do(p, page.Settle{W: box.W, H: box.H, Scrolloff: a.scrolloff()})
	if a.ui.overlay != kind {
		return true // it closed itself
	}
	a.ui.overlayRect = box
	p.Draw(page.Canvas{
		Screen:   a.screen,
		Area:     box,
		Palette:  pal,
		Live:     true,
		Terminal: func(t page.Terminal) { a.drawModalTerminal(t, pal) },
		Inset:    a.replyInset(replyInCard, pal),
	}, newPageSnapshot(a))
	if a.dialogOpen() && kind != overlayForm && kind != overlayConfirm {
		a.drawPrefix(box, pal)
	}
	return true
}

func (a *App) tellShown(in page.Intent) bool { return a.tell(a.ui.page, in) }

// pageKey offers a key to the current page's own keys.
func (a *App) pageKey(name, mode string) bool {
	f, ok := a.hostedFacts()
	if !ok {
		return false
	}
	guards := a.keyGuards()
	maps.Copy(guards, f.Extra)
	k, ok := a.hosted.key(a.ui.page, name, mode, guards)
	if !ok {
		return false
	}
	in := k.Intent
	if k.EndsCount {
		cnt := a.takeVimCount(0)
		if c, ok := in.(page.Command); ok && c.N == 0 && cnt > 0 {
			c.N = cnt
			in = c
		}
	}
	return a.tellShown(in)
}

// hintBindings are the active bindings that the bottom bar and the inspector name. A key
// that the page shown takes itself is left out: its hint would name what the key does elsewhere.
func (a *App) hintBindings(facts domain.Facts) []keymap.Binding {
	all := a.keymap.ActiveBindings(facts)
	f, ok := a.hostedFacts()
	if !ok || facts.OverlayOpen || a.inputMode() != "normal" {
		return all
	}
	guards := a.keyGuards()
	maps.Copy(guards, f.Extra)
	return slices.DeleteFunc(all, func(b keymap.Binding) bool {
		_, taken := a.hosted.key(pageID(facts.Page), b.Key, "normal", guards)
		return taken
	})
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
	if a.dialogOpen() {
		a.tellOpenModal(page.Type{Rune: r})
		return
	}
	if a.ui.overlay == overlayTasks {
		a.tellModal(overlayTasks, page.Type{Rune: r})
		return
	}
	if a.pageSearching() {
		a.tellShown(page.Search{Rune: r})
	} else if a.pageEditing() {
		a.tellShown(page.Type{Rune: r})
	}
}

func (a *App) pageEdit(op string) {
	if a.dialogOpen() {
		a.tellOpenModal(page.Edit{Op: op})
		return
	}
	if a.ui.overlay == overlayTasks {
		a.tellModal(overlayTasks, page.Edit{Op: op})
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
	if a.ui.overlay == overlayTasks {
		if f, has := a.modalFacts(overlayTasks); has && f.Editing {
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
	if !a.pageHasText() {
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
	a.feedWork(time.Now())
	a.feedSystem(time.Now())
	a.feedPulls()
	a.feedPull()
	a.feedHelpers(time.Now())
	r, tabbed := a.drawWorkTabs(r, pal)
	if p, ok := a.hosted.page(a.ui.page); ok {
		a.tellShown(page.Settle{W: r.W, H: r.H, Covered: a.tasksModalOpen(), Scrolloff: a.scrolloff()})
		p.Draw(page.Canvas{
			Screen: a.screen, Area: r, Palette: pal, Live: !a.tasksModalOpen(), Tabbed: tabbed,
			Terminal: func(t page.Terminal) { a.drawPageTerminal(t, pal) },
			Inset:    a.replyInset(string(a.ui.page), pal),
		}, newPageSnapshot(a))
	}
}

// hostedWakeDue reports whether the page on screen asked to be redrawn by now.
func (a *App) hostedWakeDue(now time.Time) bool {
	p, ok := a.hosted.page(a.ui.currentPage())
	if !ok {
		return false
	}
	w, ok := p.(page.Waker)
	if !ok {
		return false
	}
	at := w.WakeAt()
	return !at.IsZero() && !now.Before(at)
}

// openHostedPage goes to a page and tells it what to show.
func (a *App) openHostedPage(id pageID, in page.Intent) {
	id = a.shownPage(id)
	a.ui.page = id
	a.tell(id, in)
}

// The rest reads uiState directly, which the encapsulation gate counts as debt, until the
// shell's own state is split out of it.

// cachedRecords is the loaded list of one noun. Add a noun here when a page needs it.
func (a *App) cachedRecords(kind string) iter.Seq[domain.Record] {
	c := a.ui.cache
	switch kind {
	case "context":
		return slices.Values(c.contextList())
	case "dir":
		return slices.Values(c.dirList())
	case "file":
		return slices.Values(c.fileList())
	case "document":
		return slices.Values(c.documents)
	case domain.CodeFileKind:
		return slices.Values(c.codeFileList())
	case "lane":
		return slices.Values(c.lanes)
	case "link":
		return slices.Values(c.links)
	case "pane":
		return slices.Values(c.savedPanes)
	case "pipeline":
		return slices.Values(c.pipelines)
	case "pomodoro":
		return slices.Values(c.pomodoros)
	case "pr":
		return slices.Values(c.prs)
	case "question":
		return slices.Values(c.questions)
	case "decision":
		return slices.Values(c.decisions)
	case "run":
		return slices.Values(c.runs)
	case "schedule":
		return slices.Values(c.schedules)
	case "service":
		return slices.Values(c.services)
	case "setting":
		return slices.Values(c.settings)
	case "slack_message":
		return slices.Values(c.slackMsgs)
	case "snippet":
		return slices.Values(c.snippets)
	case "summary_report":
		return slices.Values(c.summaryReports)
	case "tag":
		return slices.Values(c.tags)
	case "task":
		return slices.Values(c.tasks)
	case "turn":
		return slices.Values(c.turnList(a.showsProperties()))
	case "mode":
		return slices.Values(c.modes)
	case "binding":
		return slices.Values(c.bindings)
	case "theme":
		return slices.Values(c.themes)
	case "profile":
		return slices.Values(c.profiles)
	case "harness":
		return slices.Values(c.harnessList())
	case "video":
		return slices.Values(c.videos)
	case "worktree":
		return slices.Values(c.worktrees)
	case "view":
		return slices.Values(c.viewList())
	case "prompt":
		return slices.Values(c.promptList())
	case "scope":
		return slices.Values(c.scopeList())
	case "checklist":
		return slices.Values(c.checklistList())
	case "checklist_item":
		return slices.Values(c.checklistItemList())
	}
	panic("page snapshot: no cached list for noun " + kind)
}

// recordFor finds one record, in memory first.
func (a *App) recordFor(ref domain.Ref) (domain.Record, bool) {
	if a.mux != nil && ref.Kind == "pane" {
		if p, ok := a.mux.Get(ref.ID); ok {
			return a.livePaneRecord(p), true
		}
	}
	if rec, ok := a.ui.cache.dotRecords[ref]; ok {
		return rec, true
	}
	rec, err := a.store.Get(a.ctxBG(), ref)
	return rec, err == nil
}

func (a *App) livePanes() iter.Seq[domain.Record] {
	return func(yield func(domain.Record) bool) {
		if a.mux == nil {
			return
		}
		for _, p := range a.mux.List() {
			if !yield(paneToRecord(p)) {
				return
			}
		}
	}
}

func (a *App) nounSchemas() []domain.NounSchema { return a.ui.cache.schemas }

func (a *App) countRecords(kind string) int { return a.ui.cache.counts[kind] }

func (a *App) pageSearch() string { return a.ui.searchBuf.String() }

func (a *App) useProfile(id string) { a.composer.SetProfile(id) }

// pageSearching is true while typed text goes to the current page's own search box.
func (a *App) pageSearching() bool {
	if a.ui.overlay != overlayNone || !a.ui.searchEditing {
		return false
	}
	_, own := a.pageSearchBox()
	return own
}

func (a *App) setInsert(on bool) {
	a.ui.majorMode = "normal"
	if on {
		a.ui.majorMode = "insert"
	}
}

// pageHasText is false while an overlay or the search box takes the text.
func (a *App) pageHasText() bool {
	u := a.ui
	return u.overlay == overlayNone && !u.searchEditing
}

// keyGuards are the guard names the shell adds for page keys.
func (a *App) keyGuards() map[string]string {
	guards := map[string]string{}
	if a.ui.vimCount > 0 {
		guards["counting"] = "true"
	}
	if a.ui.pasting {
		guards["pasting"] = "true"
	}
	return guards
}
