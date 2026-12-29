package app

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"bright/internal/catalog"
	"bright/internal/dispatch"
	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/page"
	"bright/internal/page/agents"
	"bright/internal/render"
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

const sideWidth = 3

// sideTabs is the list of pages at the side of this window. What it keeps is its own: folding
// the list here changes no other open window.
type sideTabs struct {
	loaded       bool
	kept         [4]string
	opened       map[string]bool // groups that are not as they are at first
	keys         bool            // the keys are in the list
	at           int
	on           string // the row with the keys
	top          int
	originPage   pageID
	originCustom string
	originTask   string
	previewed    string // shownPageKey produced by our own preview
	wasPreview   bool   // true if traversing the list previewed another page
	drags        bool
	grip         render.HitZone // the row under the pressed button of the mouse
	gripY        int
	pulled       bool // the pointer went to another row since
}

func (t *sideTabs) isLoaded() bool  { return t.loaded }
func (t *sideTabs) row() string     { return t.on }
func (t *sideTabs) goTo(row string) { t.on = row }
func (t *sideTabs) hasKeys() bool   { return t.keys }

// adopt takes what changed from one moment to the other, or everything at first.
func (t *sideTabs) adopt(before, after [4]string) {
	for i := range after {
		if !t.loaded || before[i] != after[i] {
			t.kept[i] = after[i]
		}
	}
	t.loaded = true
}

func (t *sideTabs) keep(i int, value string) { t.kept[i] = value }
func (t *sideTabs) keptFor(i int) string     { return t.kept[i] }

func (t *sideTabs) width() int {
	n, _ := strconv.Atoi(t.kept[sideWidth])
	return max(16, min(cmp.Or(n, 22), 40))
}

func (t *sideTabs) enter(row string, originPage pageID, originCustom, originTask string) {
	t.keys, t.on, t.at = true, row, -1
	t.originPage, t.originCustom, t.originTask = originPage, originCustom, originTask
	t.previewed, t.wasPreview = "", false
}

func (t *sideTabs) leave() {
	t.keys = false
	t.originPage, t.originCustom, t.originTask = "", "", ""
	t.previewed, t.wasPreview = "", false
}

func (t *sideTabs) markPreviewed(shownKey string) {
	t.previewed, t.wasPreview = shownKey, true
}

func (t *sideTabs) isPreviewedKey(shownKey string) bool {
	return t.wasPreview && t.previewed == shownKey
}

func (t *sideTabs) hasPreviewed() bool { return t.wasPreview }

func (t *sideTabs) origin() (pageID, string, string) {
	return t.originPage, t.originCustom, t.originTask
}

// isOpen is whether a group shows its rows. The tasks are closed at first, the others open.
func (t *sideTabs) isOpen(group string) bool { return t.opened[group] == (group == domain.PagesTask) }

func (t *sideTabs) toggle(group string) {
	if t.opened == nil {
		t.opened = map[string]bool{}
	}
	t.opened[group] = !t.opened[group]
}

// place finds the row with the keys. When that row is gone, the one at its place gets them.
func (t *sideTabs) place(targets []string) int {
	if i := slices.Index(targets, t.on); i >= 0 {
		t.at = i
	} else if len(targets) > 0 {
		t.at = clampIdx(t.at, len(targets))
		t.on = targets[t.at]
	}
	return t.at
}

func (t *sideTabs) choose(targets []string, i int) {
	if i >= 0 && i < len(targets) {
		t.at, t.on = i, targets[i]
	}
}

func (t *sideTabs) scroll(delta int) { t.top += delta }

// settleScroll gives the first of n rows to show in h, with row at in sight if it is not -1.
func (t *sideTabs) settleScroll(at, n, h int) int {
	if at >= 0 {
		t.top = max(min(t.top, at), at-h+1)
	}
	t.top = max(0, min(t.top, n-h))
	return t.top
}

func (t *sideTabs) drag(on bool) (was bool) {
	was, t.drags = t.drags, on
	return was
}

// grab takes a row with the mouse. It opens when the button goes up at the same place.
func (t *sideTabs) grab(z render.HitZone, y int) { t.grip, t.gripY, t.pulled = z, y, false }

func (t *sideTabs) dragging() bool { return t.grip.ID != "" }

// pull gives the row that is held once the pointer has left its place.
func (t *sideTabs) pull(y int) (target string, ok bool) {
	t.pulled = t.pulled || t.dragging() && y != t.gripY
	return rowOfZone(t.grip), t.pulled
}

func (t *sideTabs) letGo() (z render.HitZone, pulled bool) {
	z, pulled = t.grip, t.pulled
	t.grip, t.pulled = render.HitZone{}, false
	return z, pulled
}

// sideRow is a line of the list: a page, a task, or the head of a group.
type sideRow struct {
	page   domain.PageRow
	target string
	head   bool
	rows   int  // of the group of a head
	closed bool // the group shows only its head
	line   bool // the group has no name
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
	if !a.sideTabs.isLoaded() {
		a.sideTabs.adopt([4]string{}, a.ui.savedSideTabs())
	}
	if a.ui.zoomCoversTabs() && (a.ui.onPage(pageAgents) && a.agentsZoomed() || a.prototypeFullStage()) {
		return domain.SideTabsHidden
	}
	return cmp.Or(a.sideTabs.keptFor(a.ui.windowSize(sw)), domain.SideTabsOpen)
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

// hideNestedPaneRail is true while single-rail mode is active and Level 0 (sideTabs) is
// currently occupying the single left rail slot, so By pane and Agents hide their Level 1
// rail and show only their stage preview.
func (a *App) hideNestedPaneRail() bool {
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

// sideTabsWidth is the room that the list takes from the page. In single-rail nested pane nav,
// Level 0 yields column 0 to the Level 1 pane rail whenever Level 0 is not focused.
func (a *App) sideTabsWidth(sw int) int {
	if !a.ui.sideTabsOn() {
		return 0
	}
	if a.nestedPaneNavSingleRail() && !a.sideTabsFocused() {
		return 0
	}
	switch a.sideTabsState(sw) {
	case domain.SideTabsOpen:
		return min(a.sideTabs.width(), sw/2)
	case domain.SideTabsFolded:
		if a.nestedPaneNavSingleRail() {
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
		return min(a.sideTabs.width(), max(0, sw-1))
	}
	return 0
}

// pageRows is the list of pages from top to bottom, as page.tabs gives it to agents.
func (a *App) pageRows() []domain.PageRow { return a.pageLayout().Rows() }

// listedPages are the pages of the list in Bright's own order. The titles of the tasks are only
// looked up while that group is open.
func (a *App) listedPages() []domain.PageRow {
	here := a.openPageID()
	if a.sideTabs.hasKeys() {
		_, here, _ = a.sideTabs.origin()
	}
	in := domain.PageListInput{
		Pages: a.search.findRecords("page", ""), Asks: a.lib.openAgentQuestionCount(), NewAsks: a.newDecisions().many(), Runs: a.runsThatNeedYou(), Dirty: a.dirtyCount(),
		Now: time.Now(), Keep: a.ui.pageTabsKeep(), NewTabs: a.ui.pageTabsOn(),
		Here: here, Reading: a.pageTabs.reading(),
	}
	in.Pulls, in.NewPulls = a.ui.pullCounts()
	in.Wants, in.NewWants = a.ui.wantCounts()
	pins := a.ui.pinnedPageTokens()
	in.Main, in.Pinned = domain.ListedPages(pins, func(id string) bool { return a.ui.settingBool(id, true) })
	if !a.ui.sideTabsOn() {
		domain.SortAsPinned(in.Pinned, pins)
	}
	for i := range in.Main {
		if in.Main[i].ID == domain.NoisePage {
			in.Main[i].Title = a.ui.noiseTitle()
		}
	}
	tasks := a.sideTabs.isOpen(domain.PagesTask)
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
	return domain.PageList(in)
}

// sideRows are the lines of the list: the pages, and the heads of the groups.
func (a *App) sideRows() []sideRow { return a.sideRowsOf(a.pageLayout()) }

func (a *App) sideRowsOf(l domain.PageLayout) []sideRow {
	var rows []sideRow
	view, tasks := a.pageOrderView(), a.sideTabs.isOpen(domain.PagesTask)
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

// sideTargets are the rows that the keys can be on. With the fixed order of Bright they pass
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
		return topTab{id: pageCustom, customID: p.ID, label: p.Title, pinned: true, sign: p.Sign}, true
	case "builtin":
		return topTab{id: pageID(p.ID), num: p.Key, label: p.Title, pinned: p.Token != ""}, true
	}
	return topTab{}, false
}

// showsTask is whether a row is the task that Agents shows now.
func (a *App) showsTask(row sideRow) bool {
	return row.page.Kind == "task" && a.ui.onPage(pageAgents) && a.agentsFacts().Extra["workspace"] == row.page.ID
}

func (a *App) sideTabsMotion() motionTarget {
	targets := a.ui.sideTargets(a.sideRows())
	w, h := a.screen.Size()
	if !a.ui.sideTabsOn() { // a line of tabs: h and l go along it
		return motionTarget{
			get: func() int { return a.sideTabs.place(targets) }, set: func(i int) { a.sideTabs.choose(targets, i) },
			size: len(targets), rows: 1, cols: max(1, len(targets)), viewBottom: max(0, len(targets)-1), hasViewport: w > 0,
		}
	}
	return motionTarget{
		get: func() int { return a.sideTabs.place(targets) },
		set: func(i int) {
			a.sideTabs.choose(targets, i)
			a.previewSideTab(a.sideTabs.row())
		},
		size: len(targets), rows: max(1, h-6), cols: 1,
		viewTop: 0, viewBottom: max(0, len(targets)-1), hasViewport: true,
	}
}

// sideTabsFocused is whether the next key goes to the list. A picker or a question that was
// opened from a row stands before it, and is still about that row.
func (a *App) sideTabsFocused() bool { return a.sideTabs.hasKeys() && !a.ui.hasOverlay() }

// sideTabsFacts are what the keys of the list can depend on.
func (a *App) sideTabsFacts() map[string]string {
	facts := map[string]string{"sideTabs": "keys", "tabsAt": domain.TabsAtTop, "tabsRow": "page"}
	if a.ui.sideTabsOn() {
		facts["tabsAt"] = domain.TabsAtSide
	}
	if a.ui.ownPageOrder() {
		facts["ownOrder"] = "true"
	}
	if target := a.sideTabs.row(); strings.HasPrefix(target, groupTarget) {
		facts["tabsRow"] = "head"
	} else if strings.HasPrefix(target, taskTarget) {
		facts["tabsRow"] = "task"
	}
	return facts
}

// sideTabRecord is the record that the row with the keys stands for: a page that was made in
// Bright, or a task. The pages of Bright itself have none.
func (a *App) sideTabRecord() (domain.Record, bool) {
	target := a.sideTabs.row()
	if id, ok := strings.CutPrefix(target, "page:"); ok {
		return a.search.pageByID(id)
	}
	if id, ok := strings.CutPrefix(target, taskTarget); ok && target != allPanes {
		return a.recordByRef(domain.Ref{Kind: "task", ID: id})
	}
	return domain.Record{}, false
}

// sideTabTakes handles an action that would reach past the list, into the page beside it, and
// one that needs a record when the row has none.
func (a *App) sideTabTakes(actionID string, args map[string]any) bool {
	if !a.sideTabs.hasKeys() || a.ui.inlineModalOpen() {
		return false
	}
	spec, _ := a.catalog.Get(actionID)
	_, hasRecord := a.sideTabRecord()
	needs := spec.Noun == "record" && domain.FormatValue(args["id"]) == "" &&
		slices.ContainsFunc(spec.Params, func(p catalog.ParamSpec) bool { return p.Name == "id" && p.Required })
	switch {
	case actionID == "ui.page.pin":
		a.ui.setStatus(a.pinSideTab(a.sideTabs.row()).Message, false)
	case strings.HasPrefix(actionID, "task.hub_"), slices.Contains([]string{"record.create", "record.paste", "view.open", "view.use", "pane.copy_mode"}, actionID):
		a.ui.setStatus(cmp.Or(spec.Title, actionID)+" is about the page, not the list: esc goes back to it", false)
	case needs && !hasRecord:
		a.ui.setStatus("Nothing to do here: this row has no record", false)
	default:
		return false
	}
	return true
}

// focusSideTabs puts the keys on the row of the page that is open.
func (a *App) focusSideTabs() {
	originTask := ""
	if a.ui.onPage(pageAgents) {
		originTask = a.agentsFacts().Extra["workspace"]
	}
	a.sideTabs.enter(a.currentSideRow(a.pageRows()), a.ui.currentPage(), a.openPageID(), originTask)
}

// previewSideTab renders target in the main content area without committing selection, pushing
// nav history, or clearing unread status.
func (a *App) previewSideTab(target string) {
	if !a.ui.sideTabsOn() || !a.ui.settingBool(domain.SideTabsPreviewSetting, true) {
		return
	}
	if target == "" || strings.HasPrefix(target, groupTarget) {
		return
	}
	if id, ok := strings.CutPrefix(target, "page:"); ok {
		if a.store == nil {
			return
		}
		rec, err := a.store.Get(context.Background(), domain.Ref{Kind: "page", ID: id})
		if err != nil {
			return
		}
		a.ui.standOn(pageCustom)
		a.tellShown(page.Show{Record: rec})
		a.sideTabs.markPreviewed(a.shownPageKey())
		return
	}
	if id, ok := strings.CutPrefix(target, taskTarget); ok {
		if target == allPanes {
			id = ""
		}
		a.ui.standOn(pageAgents)
		a.tell(pageAgents, agents.Workspace(id))
		a.sideTabs.markPreviewed(a.shownPageKey())
		return
	}
	dst := a.ui.shownPage(a.frontTab(pageID(target)))
	a.ui.standOn(dst)
	a.sideTabs.markPreviewed(a.shownPageKey())
}

// cancelSideTabs leaves the list and restores the committed origin page if traversing previewed
// another page, leaving any previewed unread items untouched.
func (a *App) cancelSideTabs() {
	if !a.sideTabs.hasPreviewed() {
		a.sideTabs.leave()
		return
	}
	originPage, originCustom, originTask := a.sideTabs.origin()
	a.sideTabs.leave()
	switch {
	case originPage == pageCustom && originCustom != "":
		if a.store != nil {
			if rec, err := a.store.Get(context.Background(), domain.Ref{Kind: "page", ID: originCustom}); err == nil {
				a.ui.standOn(pageCustom)
				a.tellShown(page.Show{Record: rec})
			}
		}
	case originPage == pageAgents:
		a.ui.standOn(pageAgents)
		a.tell(pageAgents, agents.Workspace(originTask))
	case originPage != "":
		a.ui.standOn(originPage)
	}
}

// sideTabsKey handles a key while the list has the keys. Everything but the ways out goes
// through the bindings, and acts on the record of the row.
func (a *App) sideTabsKey(k keymap.Key) {
	switch {
	case a.ui.isWinPrefixPending():
		a.resetPrefixes()
		if slices.Contains([]string{"l", "right", "w", "ctrl+w"}, k.Name) {
			if a.sideTabs.hasPreviewed() {
				a.openSideTab(a.sideTabs.row())
			} else {
				a.sideTabs.leave()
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
		a.focusSideTabs()
	}
}

// settleSideTabs runs after every key and click. A setting that was changed in this window
// counts here at once, and the keys leave the list when the page or the mode is another one.
func (a *App) settleSideTabs(saved [4]string, shown string) {
	a.holdPageNumbers()
	if a.sideTabs.isLoaded() {
		a.sideTabs.adopt(saved, a.ui.savedSideTabs())
	}
	defer func() {
		if !a.sideTabs.hasKeys() && !a.sideTabs.dragging() {
			a.saveMove()
		}
	}()
	if !a.sideTabs.hasKeys() {
		return
	}
	switch {
	case !a.ui.sideTabsOn() && !a.ui.ownPageOrder():
		a.sideTabs.leave()
	case a.shownPageKey() != shown && !a.sideTabs.isPreviewedKey(a.shownPageKey()):
		a.sideTabs.leave()
	case a.ui.hasOverlay(): // it is about the row, which must stay the same
	case a.inputMode() != "normal":
		a.sideTabs.leave()
	default:
		a.sideTabs.place(a.ui.sideTargets(a.sideRows()))
	}
}

func (a *App) shownPageKey() string { return string(a.ui.currentPage()) + ":" + a.openPageID() }

// keepSideTabs changes what this window keeps and what a new window starts with.
func (a *App) keepSideTabs(i int, value string) {
	a.sideTabs.keep(i, value)
	if rec, ok := a.ui.setting(sideTabsKept[i]); ok {
		if err := a.store.KeepChosen(context.Background(), rec.ID, value); err != nil {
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
		a.sideTabs.place(a.ui.sideTargets(a.sideRows()))
		tab = a.sideTabs.row()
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
		if a.sideTabs.hasKeys() {
			a.cancelSideTabs()
			return dispatch.Result{Message: "The keys are in the page"}
		}
		a.focusSideTabs()
		if !a.ui.sideTabsOn() {
			return dispatch.Result{Message: "h l go · H L move · N group · e name · - hide · + hidden · u take back · enter open · esc back"}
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
	a.openSideTab(tab)
	return dispatch.Result{}
}

// openSideTab selects what a row stands for, marking unread items read on commit.
// On By pane and Agents with nested pane nav enabled, selecting drills the single left rail
// into Level 1 (the list of panes) instead of jumping straight into the main content area.
func (a *App) openSideTab(target string) {
	if strings.HasPrefix(target, groupTarget) {
		a.toggleSideGroup(target)
		return
	}
	wasPreview := a.sideTabs.hasPreviewed()
	originPage, originCustom, _ := a.sideTabs.origin()
	a.sideTabs.leave()
	if id, ok := strings.CutPrefix(target, "page:"); ok {
		if wasPreview && (originPage != pageCustom || originCustom != id) && originPage != "" {
			a.trail.push(navEntry{page: originPage, customPageID: originCustom})
		}
		a.openCustomPage(id)
	} else if id, ok := strings.CutPrefix(target, taskTarget); ok {
		if target == allPanes {
			id = ""
		}
		if wasPreview && originPage != pageAgents && originPage != "" {
			a.trail.push(navEntry{page: originPage, customPageID: originCustom})
		}
		a.switchPage(pageAgents)
		a.tell(pageAgents, agents.Workspace(id))
		if a.nestedPaneNavActive() {
			a.tellShown(page.Command{Name: "nested_nav_focus"})
		}
	} else if target != "" {
		dst := a.ui.shownPage(a.frontTab(pageID(target)))
		if wasPreview && (originPage != dst || originCustom != "") && originPage != "" {
			a.trail.push(navEntry{page: originPage, customPageID: originCustom})
		}
		a.switchPage(dst)
		if a.nestedPaneNavActive() {
			a.tellShown(page.Command{Name: "nested_nav_focus"})
		}
	}
}

// toggleSideGroup shows or hides the group of a row. On Agents these are its tasks.
func (a *App) toggleSideGroup(target string) dispatch.Result {
	row, _ := a.sideRowOf(target)
	key := row.page.Group
	if target == string(pageAgents) || key == domain.PagesTask {
		a.sideTabs.toggle(domain.PagesTask)
		a.sideTabs.goTo(string(pageAgents))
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
	if err := a.store.KeepChosen(context.Background(), domain.PageGroupsClosedSetting, strings.Join(closed, "\n")); err != nil {
		a.ui.setStatus(err.Error(), true)
		return dispatch.Result{}
	}
	a.refreshCacheIfNeeded()
	a.sideTabs.goTo(head.target)
	if !a.ui.ownPageOrder() && head.closed { // the keys pass an open head
		for _, row := range a.sideRows() {
			if !row.head && row.page.Group == key {
				a.sideTabs.goTo(row.target)
				break
			}
		}
	}
	return dispatch.Result{}
}

func (a *App) pinSideTab(target string) dispatch.Result {
	if row, ok := a.sideRowOf(target); ok && a.ui.ownPageOrder() {
		a.saveMove()
		return dispatch.Result{Message: a.pinOwnTab(row)}
	}
	for _, row := range a.sideRows() {
		if row.target != target || row.page.Token == "" {
			continue
		}
		if row.page.From == domain.PagesMain {
			break
		}
		_, msg, err := a.togglePinPage(row.page.Token)
		if err != nil {
			a.ui.setStatus(err.Error(), true)
			return dispatch.Result{}
		}
		return dispatch.Result{Message: msg}
	}
	return dispatch.Result{Message: "Only new and pinned pages can be pinned here. The main pages are always in the list"}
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
	a.lib.closePageTab(id)
	a.refreshCacheIfNeeded()
	return dispatch.Result{Message: "Closed the tab of " + rec.Title() + ". The page is still in g v"}
}
