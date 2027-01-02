package app

import (
	"cmp"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/agents"
)

const (
	foldedTabs    = 6
	sideTabsPage  = "side_tabs" // the page name in the facts while the keys are in the list
	groupTarget   = "group:"
	taskTarget    = "task:"
	allPanes      = taskTarget + "all"
	sideTabsFixed = 6 // rows that the list must have left to scroll below the main pages
)

// The three window sizes and the width of the list, in the order in which a window keeps them.
var sideTabsKept = [4]string{domain.SideTabsWideSetting, domain.SideTabsMiddleSetting, domain.SideTabsSmallSetting, domain.SideTabsWidthSetting}

// sideOrigin is the page that is open while the list only previews others.
type sideOrigin struct {
	place     navEntry
	workspace string // the task of Agents: a row of a task previews its own
}

// sideRow is a line of the list: a page, a task, the head of a group, or a page side-nav row.
type sideRow struct {
	page           domain.PageRow
	target         string
	head           bool
	rows           int  // of the group of a head
	closed         bool // the group shows only its head
	line           bool // the group has no name
	navDivider     bool
	pagesAccordion bool
	navHint        string
	navSection     *page.SideNavSection
	navItem        *page.SideNavItem
	subagents      *page.SideNavItem // the line of subagents below this item, which is a pane
}

func sideTarget(p domain.PageRow) string {
	switch p.Kind {
	case "page":
		return "page:" + p.ID
	case "task":
		return taskTarget + p.ID
	}
	return p.ID
}

func (u *uiState) sideTabsOn() bool {
	return u.settingValue(domain.TabsPlaceSetting, domain.TabsAtSide) != domain.TabsAtTop
}

func (u *uiState) savedSideTabs() (saved [4]string) {
	for i, id := range sideTabsKept {
		if rec, ok := u.setting(id); ok {
			saved[i] = domain.SettingChosen(rec)
		}
	}
	return saved
}

// windowSize is the place in sideTabsKept of what holds for a window this wide.
func (u *uiState) windowSize(sw int) int {
	switch {
	case sw >= u.settingInt(domain.SideTabsOpenSetting, 150):
		return 0
	case sw >= u.settingInt(domain.SideTabsFoldSetting, 100):
		return 1
	}
	return 2
}

// zoomCoversTabs is whether something zoomed takes the room of the list of pages too.
func (u *uiState) zoomCoversTabs() bool {
	return u.settingValue(domain.ZoomCoversSetting, domain.ZoomCoversPage) == domain.ZoomCoversWindow
}

// sideTabsState is how the list stands beside the page.
func (a *App) sideTabsState(sw int) string {
	if !a.sideTabs.IsLoaded() {
		a.sideTabs.Adopt([4]string{}, a.ui.savedSideTabs())
	}
	if a.ui.zoomCoversTabs() && a.ui.onPage(pageAgents) && a.agentsZoomed() {
		return domain.SideTabsHidden
	}
	return cmp.Or(a.sideTabs.KeptFor(a.ui.windowSize(sw)), domain.SideTabsOpen)
}

// nestedPaneNavActive is true on By pane and Agents when side tabs and nested pane nav are on.
func (a *App) nestedPaneNavActive() bool {
	return a.ui.sideTabsOn() &&
		a.ui.settingBool(domain.NestedPaneNavSetting, true) &&
		(a.ui.onPage(pageByPane) || a.ui.onPage(pageAgents))
}

// nestedPaneNavSingleRail is true when By pane and Agents use a single left rail
// (Level 0 Pages rail when sideTabs is focused, Level 1 Panes rail otherwise) instead of
// showing both rails side-by-side.
func (a *App) nestedPaneNavSingleRail() bool {
	return a.nestedPaneNavActive() && !a.ui.settingBool(domain.NestedPaneNavDualRailSetting, false)
}

// hideNestedPaneRail is true while the shell's unified left rail owns the pane list on By pane
// and Agents, OR while legacy single-rail mode is active and Level 0 (sideTabs) is focused.
func (a *App) hideNestedPaneRail() bool {
	if a.unifiedSideNavActive() && a.nestedPaneNavActive() {
		return true
	}
	return a.nestedPaneNavSingleRail() && a.sideTabsFocused()
}

// nestedPaneRailFocused is true when focus is in the Level 1 pane list rail of By pane or Agents.
func (a *App) nestedPaneRailFocused() bool {
	if !a.nestedPaneNavActive() || a.sideTabsFocused() || a.ui.hasOverlay() {
		return false
	}
	f, ok := a.hostedFacts()
	if !ok {
		return false
	}
	if a.ui.onPage(pageByPane) {
		return f.Extra["side"] == "panes"
	}
	if a.ui.onPage(pageAgents) {
		return f.Extra["nestedFocus"] == "nav"
	}
	return false
}

// navPreviewing is true while traversing a left navigation rail (Level 0 pages or Level 1 panes)
// where moving j/k previews content without selecting or clearing unread status.
func (a *App) navPreviewing() bool {
	return a.sideTabsFocused() || a.nestedPaneRailFocused()
}

// sideTabsWidth is the room that the list takes from the page. With unified left rail active,
// the left rail stays visible on every page (including By pane and Agents). In legacy single-rail
// nested pane nav, Level 0 yields column 0 to the Level 1 pane rail whenever Level 0 is not focused.
func (a *App) sideTabsWidth(sw int) int {
	if !a.ui.sideTabsOn() {
		return 0
	}
	if !a.unifiedSideNavActive() && a.nestedPaneNavSingleRail() && !a.sideTabsFocused() {
		return 0
	}
	switch a.sideTabsState(sw) {
	case domain.SideTabsOpen:
		return min(a.sideTabs.Width(), sw/2)
	case domain.SideTabsFolded:
		if !a.unifiedSideNavActive() && a.nestedPaneNavSingleRail() {
			return 0
		}
		return foldedTabs
	}
	return 0
}

// sideTabsOverWidth is the width of the list while it lies over the page: it is not open, but
// has the keys. Otherwise it is 0.
func (a *App) sideTabsOverWidth(sw int) int {
	if !a.ui.sideTabsOn() || !a.sideTabsFocused() {
		return 0
	}
	if a.sideTabsState(sw) != domain.SideTabsOpen {
		return min(a.sideTabs.Width(), max(0, sw-1))
	}
	return 0
}

// pageRows is the list of pages from top to bottom, as page.tabs gives it to agents.
func (a *App) pageRows() []domain.PageRow { return a.pageLayout().Rows() }

// listedPages are the pages of the list in Mabuchii's own order. The titles of the tasks are only
// looked up while that group is open.
func (a *App) listedPages() []domain.PageRow {
	return a.pageListInput(a.sideCounts(), a.sideTabs.IsOpen(domain.PagesTask)).OrderRows()
}

func (a *App) sideCounts() domain.PageListInput {
	here := a.openPageID()
	if open, previews := a.sideTabs.Origin(); previews {
		here = open.place.customPageID
	}
	return domain.PageListInput{
		NewAsks: a.newDecisions().many(), Runs: a.runsThatNeedYou(), Dirty: a.dirtyCount(),
		Now:  a.frameTime(),
		Here: here, Reading: a.pageTabs.reading(),
	}
}

func (a *App) pageListInput(in domain.PageListInput, tasks bool) domain.PageListInput {
	in.Pages, in.Asks = a.search.findRecords("page", ""), a.lib.openAgentQuestionCount()
	in.Keep, in.NewTabs = a.ui.pageTabsKeep(), a.ui.pageTabsOn()
	in.Pulls, in.NewPulls = a.ui.pullCounts()
	in.Wants, in.NewWants = a.ui.wantCounts()
	pins := a.ui.pinnedPageTokens()
	in.Main, in.Pinned = domain.ListedPages(pins, func(id string) bool { return a.ui.settingBool(id, true) })
	in.ConfigureNavigation(pins, func(id string) string { return a.ui.settingValue(id, "") })
	if !a.ui.sideTabsOn() {
		domain.SortAsPinned(in.Pinned, pins)
	}
	for i := range in.Main {
		if in.Main[i].ID == domain.NoisePage {
			in.Main[i].Title = a.ui.noiseTitle()
		}
	}
	if tasks {
		in.TaskTitle = a.ui.taskTitleByID
	}
	if a.mux != nil {
		for _, p := range a.mux.List() {
			if p.Status == "exited" {
				continue
			}
			if tasks {
				p = a.lib.enrichPaneInfo(p)
			}
			in.Panes = append(in.Panes, domain.PaneWork{Task: p.TaskID, Status: p.Status})
		}
	}
	in.NavStatuses = a.computeNavStatuses(in)
	return in
}

// sideRows are the lines of the list: the pages, and the heads of the groups.
func (a *App) sideRows() []sideRow {
	if frame, ok := a.drawnRail(); ok {
		return frame.rows
	}
	return a.sideRowsOf(a.pageLayout())
}

func (a *App) sideRowsOf(l domain.PageLayout) []sideRow {
	return planSideRows(l, a.pageOrderView(), a.sideTabs.IsOpen(domain.PagesTask))
}

func planSideRows(l domain.PageLayout, view domain.PageOrderView, tasks bool) []sideRow {
	var rows []sideRow
	for _, g := range l.Groups {
		if g.Key != domain.PagesMain {
			if !g.Shown() {
				continue
			}
			head := sideRow{page: domain.PageRow{Group: g.Key, Title: g.Title}, target: groupTarget + g.Key, head: true, line: g.IsLine(), rows: len(g.Rows), closed: !view.Open(g.Key)}
			if head.closed {
				for _, p := range g.Rows {
					head.page.Sign = cmp.Or(head.page.Sign, p.Sign)
					if p.Kind != "task" {
						head.page.Waiting += p.Waiting
						head.page.Status.Active += p.Status.Active
						head.page.Status.Waiting += p.Status.Waiting
						head.page.Status.Done += p.Status.Done
					}
				}
			}
			rows = append(rows, head)
			if head.closed {
				continue
			}
		}
		for _, p := range g.Rows {
			rows = append(rows, sideRow{page: p, target: sideTarget(p)})
			if p.ID == string(pageAgents) && p.Kind == "builtin" && tasks {
				rows = append(rows, sideRow{page: domain.PageRow{Group: domain.PagesTask, Kind: "task", Title: "All panes"}, target: allPanes})
			}
		}
	}
	return rows
}

// sideTargets are the rows that the keys can be on. With the fixed order of Mabuchii they pass
// the head of an open group.
func (u *uiState) sideTargets(rows []sideRow) []string {
	var out []string
	own := u.ownPageOrder()
	for _, row := range rows {
		if own || !row.head || row.closed {
			out = append(out, row.target)
		}
	}
	return out
}

// sideTabsAsTabs are the pages for [ and ]: every page of the list, in its order.
func (a *App) sideTabsAsTabs() []topTab { return sideTopTabs(a.pageRows()) }

func sideTopTabs(pages []domain.PageRow) []topTab {
	var tabs []topTab
	for _, p := range pages {
		if t, ok := sideTopTab(p); ok {
			tabs = append(tabs, t)
		}
	}
	return tabs
}

// currentSideRow is the target of the one row that is lit: that of the open page, or the head of
// its group while that is closed.
func (a *App) currentSideRow(pages []domain.PageRow) string {
	pages = slices.DeleteFunc(slices.Clone(pages), func(p domain.PageRow) bool { return p.Kind == "task" })
	at := a.ui.currentTab(sideTopTabs(pages), a.openPageID())
	if at < 0 {
		return ""
	}
	p := pages[at]
	if p.Group != domain.PagesMain && !a.groupOpen(p.Group) {
		return groupTarget + p.Group
	}
	return sideTarget(p)
}

// sideTopTab is the tab of a row. A task has none.
func sideTopTab(p domain.PageRow) (topTab, bool) {
	switch p.Kind {
	case "page":
		return topTab{id: pageCustom, customID: p.ID, label: p.Title, pinned: p.Pinned, sign: p.Sign}, true
	case "builtin":
		return topTab{id: pageID(p.ID), num: p.Key, label: p.Title, pinned: p.Pinned}, true
	}
	return topTab{}, false
}

// showsTask is whether a row is the task that Agents shows now.
func (a *App) showsTask(row sideRow) bool {
	return row.page.Kind == "task" && a.ui.onPage(pageAgents) && a.agentsFacts().Extra["workspace"] == row.page.ID
}

func (a *App) sideTabsMotion() motionTarget {
	targets := a.sideMotionTargets()
	w, h := a.screen.Size()
	if !a.ui.sideTabsOn() { // a line of tabs: h and l go along it
		return motionTarget{
			get: func() int { return a.sideTabs.Place(targets) }, set: func(i int) { a.sideTabs.Choose(targets, i) },
			size: len(targets), rows: 1, cols: max(1, len(targets)), viewBottom: max(0, len(targets)-1), hasViewport: w > 0,
		}
	}
	return motionTarget{
		get: func() int { return a.sideTabs.Place(targets) },
		set: func(i int) {
			a.sideTabs.Choose(targets, i)
			a.previewSideTab(a.sideTabs.Row())
		},
		size: len(targets), rows: max(1, h-6), cols: 1,
		viewTop: 0, viewBottom: max(0, len(targets)-1), hasViewport: true,
	}
}

// sideTabsFocused is whether the next key goes to the list. A picker or a question that was
// opened from a row stands before it, and is still about that row.
func (a *App) sideTabsFocused() bool { return a.sideTabs.HasKeys() && !a.ui.hasOverlay() }

// sideTabsFacts are what the keys of the list can depend on, plus focused rail row metadata
// (kind, section/group, target, and page minor mode) for the Inspector and contextual overlays.
func (a *App) sideTabsFacts() map[string]string {
	facts := map[string]string{"sideTabs": "keys", "tabsAt": domain.TabsAtTop, "tabsRow": "page"}
	if a.ui.sideTabsOn() {
		facts["tabsAt"] = domain.TabsAtSide
	}
	if a.ui.ownPageOrder() {
		facts["ownOrder"] = "true"
	}
	target := a.sideTabs.Row()
	if target != "" {
		facts["tabsTarget"] = target
	}
	switch {
	case target == brandTarget:
		facts["tabsRow"], facts["tabsKind"], facts["tabsSection"] = "brand", "brand", "rail"
	case target == hiddenTarget:
		facts["tabsRow"], facts["tabsKind"], facts["tabsSection"] = "hidden", "hidden", "pages"
	case target == foldTarget:
		facts["tabsRow"], facts["tabsKind"], facts["tabsSection"] = "fold", "fold", "rail"
	case target == pagesAccordionTarget:
		facts["tabsRow"], facts["tabsKind"], facts["tabsSection"] = "accordion", "accordion", "pages"
	case strings.HasPrefix(target, sideActionTargetPrefix):
		facts["tabsRow"], facts["tabsKind"], facts["tabsSection"] = "action", "action", "rail"
	case strings.HasPrefix(target, groupTarget):
		facts["tabsRow"], facts["tabsKind"] = "head", "group"
		facts["tabsSection"] = strings.TrimPrefix(target, groupTarget)
	case strings.HasPrefix(target, sideNavItemPrefix):
		facts["tabsRow"], facts["tabsKind"] = "sidenav", "sidenav"
		if id, ok := strings.CutPrefix(target, sideNavItemPrefix); ok {
			if sec, _, found := a.sideNavSectionAndItem(id); found {
				facts["tabsSection"] = cmp.Or(sec.ID, sec.Title)
			}
		}
	case strings.HasPrefix(target, taskTarget):
		facts["tabsRow"], facts["tabsKind"], facts["tabsSection"] = "task", "task", domain.PagesTask
	case strings.HasPrefix(target, "page:"):
		facts["tabsKind"] = "page"
		if row, ok := a.sideRowOf(target); ok && row.page.Group != "" {
			facts["tabsSection"] = row.page.Group
		}
	case target != "":
		facts["tabsKind"] = "builtin"
		if row, ok := a.sideRowOf(target); ok && row.page.Group != "" {
			facts["tabsSection"] = row.page.Group
		} else {
			facts["tabsSection"] = domain.PagesMain
		}
	}
	if modeID := a.sideTabPageMinorMode(target); modeID != "" {
		facts["tabsMinorMode"] = modeID
	}
	return facts
}

// sideTabRecord is the record that the row with the keys stands for: a page (custom or a
// built-in page backed by a first-class `page` record), a task, or a page side-nav item's record.
func (a *App) sideTabRecord() (domain.Record, bool) {
	target := a.sideTabs.Row()
	if target == "" {
		return domain.Record{}, false
	}
	if id, ok := strings.CutPrefix(target, sideNavItemPrefix); ok {
		if item, found := a.sideNavItemByID(id); found && !item.Record.Ref().IsZero() {
			if item.Record.Kind == "pane" {
				if p, live := a.livePane(item.Record.ID); live {
					return a.mail.livePaneRecord(p), true
				}
			}
			return item.Record, true
		}
		if raw, ok := strings.CutPrefix(id, "work:"); ok {
			return a.pageRecordByIDOrSlug(raw)
		}
		if raw, ok := strings.CutPrefix(id, "pipe:"); ok {
			return a.pageRecordByIDOrSlug(raw)
		}
		return domain.Record{}, false
	}
	if id, ok := strings.CutPrefix(target, "page:"); ok {
		return a.pageRecordByIDOrSlug(id)
	}
	if id, ok := strings.CutPrefix(target, taskTarget); ok && target != allPanes {
		return a.recordByRef(domain.Ref{Kind: "task", ID: id})
	}
	if isNonPageSideTarget(target) {
		return domain.Record{}, false
	}
	return a.pageRecordByIDOrSlug(target)
}

// sideTabTakes handles an action that would reach past the list, into the page beside it, and
// one that needs a record when the row has none.
func (a *App) sideTabTakes(actionID string, args map[string]any) bool {
	if !a.sideTabs.HasKeys() || a.ui.inlineModalOpen() {
		return false
	}
	spec, _ := a.catalog.Get(actionID)
	_, hasRecord := a.sideTabRecord()
	needs := spec.Noun == "record" && domain.FormatValue(args["id"]) == "" &&
		slices.ContainsFunc(spec.Params, func(p catalog.ParamSpec) bool { return p.Name == "id" && p.Required })
	switch {
	case actionID == "ui.page.pin":
		a.ui.setStatus(a.pinSideTab(a.sideTabs.Row()).Message, false)
	case strings.HasPrefix(actionID, "task.hub_"), slices.Contains([]string{"record.create", "record.paste", "view.open", "view.use", "pane.copy_mode"}, actionID):
		a.ui.setStatus(cmp.Or(spec.Title, actionID)+" is about the page, not the list: esc goes back to it", false)
	case needs && !hasRecord:
		a.ui.setStatus("Nothing to do here: this row has no record", false)
	default:
		return false
	}
	return true
}

// focusSideTabs puts the keys on the row of the page that is open (or on the PAGES accordion
// header when collapsed in unified left-rail mode).
func (a *App) focusSideTabs() {
	if a.unifiedSideNavActive() && !a.pagesAccordionOpen() {
		a.sideTabs.Enter(pagesAccordionTarget)
		return
	}
	a.sideTabs.Enter(a.currentSideRow(a.pageRows()))
}

// previewSideTab shows what a row stands for while the keys stay in the list. That is no visit:
// it is not in the history, and what is unread stays unread.
func (a *App) previewSideTab(target string) {
	if target == "" || target == brandTarget || target == foldTarget || target == pagesAccordionTarget || strings.HasPrefix(target, sideActionTargetPrefix) || strings.HasPrefix(target, groupTarget) {
		return
	}
	if id, ok := strings.CutPrefix(target, sideNavItemPrefix); ok {
		if origin, previews := a.sideTabs.Origin(); previews {
			a.ui.standOn(origin.place.page)
			if cid := origin.place.customPageID; cid != "" && a.openPageID() != cid {
				a.showPageAgain(cid)
			}
			if a.agentsFacts().Extra["workspace"] != origin.workspace {
				a.tell(pageAgents, agents.Workspace(origin.workspace))
			}
			a.sideTabs.Preview(origin, a.shownPageKey())
		}
		a.activateSideNavItem(id, true)
		return
	}
	if !a.ui.settingBool(domain.SideTabsPreviewSetting, true) {
		return
	}
	origin := sideOrigin{place: a.currentNavEntry(), workspace: a.agentsFacts().Extra["workspace"]}
	if id, ok := strings.CutPrefix(target, "page:"); ok {
		if !a.showPageAgain(id) {
			return
		}
	} else if id, ok := strings.CutPrefix(target, taskTarget); ok {
		a.ui.standOn(pageAgents)
		a.tell(pageAgents, workspaceOf(id))
	} else {
		a.ui.standOn(a.ui.shownPage(a.frontTab(pageID(target))))
	}
	a.sideTabs.Preview(origin, a.shownPageKey())
}

// workspaceOf shows the panes of the task of a row, or all of them.
func workspaceOf(id string) page.Intent {
	if taskTarget+id == allPanes {
		id = ""
	}
	return agents.Workspace(id)
}

// showPageAgain stands on a page that was made in Mabuchii, without a visit.
func (a *App) showPageAgain(id string) bool {
	rec, ok := a.lib.storedRecord(domain.Ref{Kind: "page", ID: id})
	if ok {
		a.ui.standOn(a.ui.pageFor(rec))
		a.tellShown(page.Show{Record: rec})
	}
	return ok
}

// cancelSideTabs leaves the list, and goes back to the page that was open before a preview.
func (a *App) cancelSideTabs() {
	origin, previews := a.sideTabs.Origin()
	a.sideTabs.Leave()
	if !previews {
		return
	}
	a.ui.standOn(origin.place.page)
	if id := origin.place.customPageID; id != "" && a.openPageID() != id {
		a.showPageAgain(id)
	}
	if a.agentsFacts().Extra["workspace"] != origin.workspace {
		a.tell(pageAgents, agents.Workspace(origin.workspace))
	}
}

// sideTabsKey handles a key while the list has the keys. Everything but the ways out goes
// through the bindings, and acts on the record of the row.
func (a *App) sideTabsKey(k keymap.Key) {
	switch {
	case a.ui.isWinPrefixPending():
		a.resetPrefixes()
		if slices.Contains([]string{"l", "right", "w", "ctrl+w"}, k.Name) {
			row := a.sideTabs.Row()
			if _, previews := a.sideTabs.Origin(); previews && row != brandTarget && row != foldTarget && row != pagesAccordionTarget && !strings.HasPrefix(row, sideActionTargetPrefix) && !strings.HasPrefix(row, sideNavItemPrefix) {
				a.openSideTab(row)
			} else {
				a.cancelSideTabs()
				a.focusMainStage()
			}
		}
	case k.Name == "esc":
		if !a.dots.leave() && a.keymap.Pending() == "" {
			a.cancelSideTabs()
		}
		a.resetPrefixes()
	case k.Name == "ctrl+w":
		a.resetPrefixes()
		a.ui.setWinPrefix(true)
	case k.Name == "backspace" || k.Name == "ctrl+o":
		a.navBack()
	default:
		if !a.resolveKey(k) {
			a.ui.setStatus(k.Name+" does nothing on this row of the list", false)
		}
	}
}

// windowLeft is ctrl+w h: the page goes one part to the left, and from its left edge the keys
// go into the list.
func (a *App) windowLeft() {
	if !a.tellMoves(page.Window{Step: -1}) && a.ui.sideTabsOn() {
		a.focusSideTabsFromStage()
	}
}

// settleSideTabs runs after every key and click. A setting that was changed in this window
// counts here at once, and the keys leave the list when the page or the mode is another one.
func (a *App) settleSideTabs(saved [4]string, shown string) {
	a.holdPageNumbers()
	if a.sideTabs.IsLoaded() {
		a.sideTabs.Adopt(saved, a.ui.savedSideTabs())
	}
	defer func() {
		if !a.sideTabs.HasKeys() && !a.sideTabs.Dragging() {
			a.saveMove()
		}
	}()
	if !a.sideTabs.HasKeys() {
		return
	}
	switch {
	case !a.ui.sideTabsOn() && !a.ui.ownPageOrder():
		a.sideTabs.Leave()
	case a.shownPageKey() != shown && !a.sideTabs.Previews(a.shownPageKey()):
		a.sideTabs.Leave()
	case a.ui.hasOverlay(): // it is about the row, which must stay the same
	case a.inputMode() != "normal":
		a.sideTabs.Leave()
	default:
		a.sideTabs.Place(a.sideMotionTargets())
	}
}

func (a *App) shownPageKey() string { return string(a.ui.currentPage()) + ":" + a.openPageID() }

// keepSideTabs changes what this window keeps and what a new window starts with.
func (a *App) keepSideTabs(i int, value string) {
	a.sideTabs.Keep(i, value)
	if rec, ok := a.ui.setting(sideTabsKept[i]); ok {
		if err := a.store.KeepChosen(a.writeOriginCtx(), rec.ID, value); err != nil {
			a.ui.setStatus(err.Error(), true)
		}
	}
}

// foldSideTabs folds an open list, or hides it where hidden is what the setting says, and opens
// it otherwise.
func (a *App) foldSideTabs(state string) {
	sw, _ := a.screen.Size()
	if state == "" {
		state = domain.SideTabsOpen
		if a.sideTabsState(sw) == domain.SideTabsOpen {
			state = domain.SideTabsFolded
			if a.ui.settingValue(sideTabsKept[a.ui.windowSize(sw)], "") == domain.SideTabsHidden {
				state = domain.SideTabsHidden
			}
		}
	}
	a.keepSideTabs(a.ui.windowSize(sw), state)
}

func (a *App) sideTabsAction(actionID string, args map[string]any) dispatch.Result {
	if !a.ui.sideTabsOn() && (!a.ui.ownPageOrder() || actionID == "ui.tabs.fold") {
		return dispatch.Result{Message: "The tabs are at the top. The setting “Place of the Tabs” puts them at the side"}
	}
	tab := strings.TrimSpace(domain.FormatValue(args["tab"]))
	if tab == "" {
		a.sideTabs.Place(a.sideMotionTargets())
		tab = a.sideTabs.Row()
	}
	switch actionID {
	case "ui.tabs.move", "ui.tabs.new_group", "ui.tabs.rename", "ui.tabs.hide", "ui.tabs.hidden", "ui.tabs.take_back":
		row, ok := a.sideRowOf(tab)
		if !ok && actionID != "ui.tabs.hidden" && actionID != "ui.tabs.take_back" {
			return dispatch.Result{Message: "No row of the list is called " + tab}
		}
		return a.pageOrderAction(actionID, row, args)
	}
	a.saveMove()
	switch actionID {
	case "ui.tabs.focus":
		if a.sideTabs.HasKeys() {
			a.cancelSideTabs()
			return dispatch.Result{Message: "The keys are in the page"}
		}
		a.focusSideTabs()
		if !a.ui.sideTabsOn() {
			return dispatch.Result{Message: page.JoinHints(
				page.HintWith(" ", "go", "h", "l"),
				page.HintWith(" ", "move", "H", "L"),
				page.Hint("group", a.actionKeyIn("ui.tabs.new_group", "minor.side_tabs", "N")),
				page.Hint("name", a.actionKeyIn("ui.tabs.rename", "minor.side_tabs", "e")),
				page.Hint("hide", a.actionKeyIn("ui.tabs.hide", "minor.side_tabs", "-")),
				page.Hint("hidden", a.actionKeyIn("ui.tabs.hidden", "minor.side_tabs", "+")),
				page.Hint("take back", a.actionKeyIn("ui.tabs.take_back", "minor.side_tabs", "u")),
				page.Hint("open", a.actionKeyIn("ui.tabs.open", "minor.side_tabs", "enter")),
				page.Hint("back", "esc"),
			)}
		}
		return dispatch.Result{Message: "The keys are in the list of pages"}
	case "ui.tabs.fold":
		a.foldSideTabs(domain.FormatValue(args["state"]))
		sw, _ := a.screen.Size()
		return dispatch.Result{Message: "List of pages: " + a.sideTabsState(sw)}
	case "ui.tabs.group":
		return a.toggleSideGroup(tab)
	case "ui.tabs.pin":
		return a.pinSideTab(tab)
	case "ui.tabs.close":
		return a.closeSideTab(tab)
	}
	if tab == brandTarget {
		a.cancelSideTabs()
		a.openAboutModal()
		return dispatch.Result{}
	}
	if tab == foldTarget {
		a.foldSideTabs("")
		sw, _ := a.screen.Size()
		return dispatch.Result{Message: "List of pages: " + a.sideTabsState(sw)}
	}
	if act, ok := a.sideActionByTarget(tab); ok {
		a.runSideAction(act)
		return dispatch.Result{}
	}
	a.openSideTab(tab)
	return dispatch.Result{}
}

// openSideTab opens what a row stands for and gives the keys back to the page: on By pane and
// Agents with legacy nested pane nav to their list of panes, or with unified left rail to the
// main stage. It starts from the page that was open before a preview, so that the history gets
// that one and never a previewed page.
func (a *App) openSideTab(target string) {
	if target == brandTarget || target == foldTarget || strings.HasPrefix(target, sideActionTargetPrefix) {
		a.cancelSideTabs()
		a.focusMainStage()
		return
	}
	if target == pagesAccordionTarget {
		a.togglePagesAccordion()
		return
	}
	if id, ok := strings.CutPrefix(target, sideNavItemPrefix); ok {
		a.cancelSideTabs()
		if !a.activateSideNavItem(id, false) {
			a.focusMainStage()
		}
		return
	}
	if strings.HasPrefix(target, groupTarget) {
		a.toggleSideGroup(target)
		return
	}
	a.cancelSideTabs()
	if id, ok := strings.CutPrefix(target, "page:"); ok {
		a.openCustomPage(id)
		return
	}
	if id, ok := strings.CutPrefix(target, taskTarget); ok {
		a.switchPage(pageAgents)
		a.tell(pageAgents, workspaceOf(id))
	} else if target != "" {
		a.switchPage(a.frontTab(pageID(target)))
	}
	if a.unifiedSideNavActive() {
		a.focusMainStage()
	} else if target != "" && a.nestedPaneNavActive() {
		a.tellShown(page.Command{Name: "nested_nav_focus"})
	}
}

// toggleSideGroup shows or hides the group of a row. On Agents these are its tasks.
func (a *App) toggleSideGroup(target string) dispatch.Result {
	if target == brandTarget {
		a.cancelSideTabs()
		a.openAboutModal()
		return dispatch.Result{}
	}
	if target == foldTarget {
		a.foldSideTabs("")
		sw, _ := a.screen.Size()
		return dispatch.Result{Message: "List of pages: " + a.sideTabsState(sw)}
	}
	if act, ok := a.sideActionByTarget(target); ok {
		a.runSideAction(act)
		return dispatch.Result{}
	}
	if target == pagesAccordionTarget {
		a.togglePagesAccordion()
		return dispatch.Result{}
	}
	if strings.HasPrefix(target, sideNavItemPrefix) {
		return dispatch.Result{}
	}
	row, _ := a.sideRowOf(target)
	key := row.page.Group
	if target == string(pageAgents) || key == domain.PagesTask {
		a.sideTabs.Toggle(domain.PagesTask)
		a.sideTabs.GoTo(string(pageAgents))
		return dispatch.Result{}
	}
	if key == "" || key == domain.PagesMain {
		return dispatch.Result{Message: "This row has no group: space works on Agents and on every group"}
	}
	head, _ := a.sideRowOf(groupTarget + key)
	if head.line {
		return dispatch.Result{Message: "A line has nothing to close. e gives it a name"}
	}
	closed := a.pageOrderView().Closed
	if head.closed {
		closed = slices.DeleteFunc(closed, func(g string) bool { return g == key })
	} else {
		closed = append(closed, key)
	}
	if err := a.store.KeepChosen(a.writeOriginCtx(), domain.PageGroupsClosedSetting, strings.Join(closed, "\n")); err != nil {
		a.ui.setStatus(err.Error(), true)
		return dispatch.Result{}
	}
	a.refreshCacheIfNeeded()
	a.sideTabs.GoTo(head.target)
	if !a.ui.ownPageOrder() && head.closed { // the keys pass an open head
		for _, row := range a.sideRows() {
			if !row.head && row.page.Group == key {
				a.sideTabs.GoTo(row.target)
				break
			}
		}
	}
	return dispatch.Result{}
}

func (a *App) pinSideTab(target string) dispatch.Result {
	if row, ok := a.sideRowOf(target); ok && (row.page.Kind == "page" || row.page.Kind == "builtin") {
		a.saveMove()
		return dispatch.Result{Message: a.pinOwnTab(row)}
	}
	return dispatch.Result{}
}

func (a *App) closeSideTab(target string) dispatch.Result {
	id, ok := strings.CutPrefix(target, "page:")
	rec, found := a.search.pageByID(id)
	switch {
	case !ok || !found:
		return dispatch.Result{Message: "Only the tabs of pages of agents can be closed"}
	case rec.BoolProp("pinned"):
		return dispatch.Result{Message: rec.Title() + " is pinned: p takes its pin off"}
	}
	a.closePageTab(id)
	a.refreshCacheIfNeeded()
	return dispatch.Result{Message: "Closed the tab of " + rec.Title() + ". The page is still in g v"}
}
