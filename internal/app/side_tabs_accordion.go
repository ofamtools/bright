package app

import (
	"cmp"
	_ "embed"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mattn/go-runewidth"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/optimistic"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/page/list"
	"ofam.dev/mabuchii/internal/page/panenav"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/settings"
	"ofam.dev/o-term/vt"
)

const (
	brandTarget            = "brand:about"
	foldTarget             = "brand:fold"
	pagesAccordionGroup    = "pages_accordion"
	pagesAccordionTarget   = "accordion:pages"
	sideActionTargetPrefix = "action:"
	sideTabsActionsSetting = "ui.side_tabs_actions"
	sideNavItemPrefix      = "sidenav:"
	sideNavHeadPrefix      = "sidenav_head:"
	unreadPanePrefix       = panenav.UnreadPrefix
)

// sideAction describes one focusable, clickable quick-action button in the left nav rail.
type sideAction struct {
	id       string
	label    string
	icon     string
	actionID string
	args     map[string]any
	alert    bool
}

var defaultSideActions = []sideAction{
	{id: "new_pane", label: "New Pane", icon: "+", actionID: "pane.spawn"},
}

func sideActionTarget(id string) string { return sideActionTargetPrefix + id }

func (a *App) sideActionsOn() bool {
	return a.ui.sideTabsOn() && a.ui.settingBool(sideTabsActionsSetting, true)
}

func (a *App) sideActions() []sideAction {
	var out []sideAction
	if _, blocked := a.releaseBlocker(); blocked {
		out = append(out, sideAction{id: "fix_release", label: "Fix Release", icon: "⛔", alert: true})
	}
	if a.sideActionsOn() {
		out = append(out, defaultSideActions...)
	}
	return out
}

func (a *App) sideActionByTarget(target string) (sideAction, bool) {
	id, ok := strings.CutPrefix(target, sideActionTargetPrefix)
	if !ok {
		return sideAction{}, false
	}
	for _, act := range a.sideActions() {
		if act.id == id {
			return act, true
		}
	}
	return sideAction{}, false
}

// runSideAction leaves the left rail (restoring any previewed page) and runs the action.
func (a *App) runSideAction(act sideAction) {
	a.cancelSideTabs()
	if act.id == "fix_release" {
		a.openReleaseBlockerFix()
		return
	}
	a.executeBoundAction(act.actionID, act.args)
}

func sideNavTarget(id string) string { return sideNavItemPrefix + id }

func (u *uiState) unifiedSideNavOn() bool {
	return u.sideTabsOn() && u.settingBool(domain.SideNavPagesAccordionSetting, true)
}

// sideNavActiveFirstOn says whether the nav of this page is above PAGES. The pages that do it are
// in the setting's own list, and an empty list means every page.
func (u *uiState) sideNavActiveFirstOn(pid pageID) bool {
	if !u.unifiedSideNavOn() || !u.settingBool(domain.SideNavActiveFirstSetting, true) {
		return false
	}
	rec, _ := u.setting(domain.SideNavActiveFirstSetting)
	pages := settings.DeclaredPages(rec)
	return len(pages) == 0 || slices.Contains(pages, string(pid))
}

func hasSideNavItems(nav page.SideNav) bool {
	for _, sec := range nav.Sections {
		if len(sec.Items) > 0 {
			return true
		}
	}
	return false
}

func (a *App) unifiedSideNavActive() bool {
	return a.ui.unifiedSideNavOn()
}

// pagesAccordionOpen reports whether the PAGES accordion in the unified left rail is expanded.
// It defaults to expanded and is strictly controlled by the user (never auto-collapsed).
func (a *App) pagesAccordionOpen() bool {
	return !a.unifiedSideNavActive() || a.sideTabs.IsOpen(pagesAccordionGroup)
}

// togglePagesAccordion flips the user-controlled PAGES accordion state.
func (a *App) togglePagesAccordion() {
	if !a.unifiedSideNavActive() {
		return
	}
	a.sideTabs.Toggle(pagesAccordionGroup)
	if a.sideTabs.HasKeys() {
		a.sideTabs.GoTo(pagesAccordionTarget)
	}
}

// activeSideNav returns the per-page SideNav sections for the committed (non-previewed) page.
func (a *App) activeSideNav() page.SideNav {
	if !a.unifiedSideNavActive() {
		return page.SideNav{}
	}
	if frame, ok := a.drawnRail(); ok {
		return frame.nav
	}
	pid := a.sideNavPage()
	nav := a.providedNav(pid)
	if a.needsUnreadNav(pid, nav) {
		task := ""
		if pid == pageAgents {
			task = a.agentsFacts().Extra["workspace"]
		}
		return a.unreadNav(task)
	}
	return nav
}

func (a *App) sideNavPage() pageID {
	pid := a.ui.currentPage()
	if origin, previews := a.sideTabs.Origin(); previews {
		pid = origin.place.page
	}
	return pid
}

// Page providers own their selection state. Capture their published items once,
// before a worker lays out the rail.
func (a *App) providedNav(pid pageID) page.SideNav {
	snap := newPageSnapshot(a)
	var nav page.SideNav
	if p, ok := a.hosted.page(pid); ok {
		if prov, ok := p.(page.SideNavProvider); ok {
			nav = prov.SideNav(snap)
		}
	}
	if nav.Empty() {
		nav = a.workOrPipelineSideNav(pid)
	}
	return nav
}

func (a *App) needsUnreadNav(pid pageID, nav page.SideNav) bool {
	// Pane providers already included unread items from their own list.
	return nav.Empty() && a.unifiedSideNavActive() &&
		!(a.ui.settingBool(domain.NestedPaneNavSetting, true) && (pid == pageByPane || pid == pageAgents)) &&
		a.ui.settingBool(panenav.SidebarUnreadPanesSetting, true)
}

func (a *App) unreadNav(task string) page.SideNav {
	pal := a.ui.currentPalette()
	list := panenav.Build(a.snapshot(), panenav.Options{StablePanes: true, TaskFilter: task}, pal)
	if sec, ok := panenav.UnreadSection(list, "", pal); ok {
		return page.SideNav{Title: "Unread Panes", Sections: []page.SideNavSection{sec}}
	}
	return page.SideNav{}
}

func paneIDFromSideNav(id string) (string, bool) {
	for _, pfx := range []string{unreadPanePrefix, "unread:", "panes:", "needs:", "working:"} {
		if pid, ok := strings.CutPrefix(id, pfx); ok && pid != "" {
			return pid, true
		}
	}
	return "", false
}

func (a *App) livePaneAutoReadOn() bool {
	return a.ui.settingBool(domain.LivePaneAutoReadSetting, true)
}

func (a *App) viewAutoReadOn() bool {
	return a.ui.settingBool(domain.ViewAutoReadSetting, true)
}

// paneReadChange builds the optimistic write clearing unread finished turns, pane unread flag,
// pane-scoped unread agent_tasks, and pane-scoped unread summary_reports for paneID using only
// in-memory caches (never synchronous database queries).
func (a *App) paneReadChange(paneID string, quiet bool) optimistic.Change {
	if a.store == nil || paneID == "" {
		return optimistic.Change{}
	}
	var change optimistic.Change
	add := func(rec domain.Record, props map[string]any) {
		if quiet {
			if a.refused(rec.Ref()) {
				return
			}
			change = change.Note(rec, props)
			return
		}
		change = change.Set(rec, props)
	}
	read := map[string]any{"unread": false}
	for _, tr := range a.search.findRecords("turn", "") {
		if tr.StringProp("paneId") == paneID && panenav.IsFinishedUnreadTurn(tr) {
			add(tr, read)
		}
	}
	if rec, ok := a.lib.storedRecord(domain.Ref{Kind: "pane", ID: paneID}); ok && rec.BoolProp("unread") {
		add(rec, read)
	}
	for _, rec := range a.search.findRecords("agent_task", "") {
		if !rec.BoolProp("archived") && rec.StringProp("paneId") == paneID && rec.BoolProp("unread") {
			add(rec, read)
		}
	}
	readAt := ""
	for _, rec := range a.search.findRecords("summary_report", "") {
		if domain.IsUnreadPaneSummaryReport(rec, paneID) {
			if readAt == "" {
				readAt = time.Now().UTC().Format(time.RFC3339)
			}
			add(rec, map[string]any{"read": true, "readAt": readAt})
		}
	}
	return change
}

// markPaneRead clears unread status on completed non-shell turns, pane-level unread flag,
// pane-scoped agent_tasks, and pane-scoped summary_reports for paneID.
func (a *App) markPaneRead(paneID string) {
	if change := a.paneReadChange(paneID, false); !change.Empty() {
		a.saveSoon(change, nil, func(error) {})
	}
}

func (a *App) markLivePaneRead(paneID string) {
	if !a.livePaneAutoReadOn() {
		return
	}
	a.markPaneRead(paneID)
}

// settlePaneRead clears pane unread state asynchronously using noteSoon so it is safe to invoke
// inside renderFrame without synchronous database reads.
func (a *App) settlePaneRead(paneID string) {
	if change := a.paneReadChange(paneID, true); !change.Empty() {
		if err := a.noteSoon(change); err == nil {
			a.markDirty()
		}
	}
}

// settleLivePaneRead keeps the actively attached live pane clear of newly finished unread turns,
// pane unread flags, pane-scoped agent tasks, and pane-scoped summary reports while the owner is
// chatting inside it.
func (a *App) settleLivePaneRead() {
	if !a.livePaneAutoReadOn() || !a.ui.inTerminal() || a.navPreviewing() {
		return
	}
	if paneID := a.ui.attachedPane(); paneID != "" {
		a.settlePaneRead(paneID)
	}
}

func (a *App) detachLivePane() {
	if paneID := a.ui.attachedPane(); paneID != "" {
		a.markLivePaneRead(paneID)
	}
	a.ui.detachTerminal()
}

func (a *App) workOrPipelineSideNav(pid pageID) page.SideNav {
	switch pid {
	case pagePipelines, pageLanes, pageHelpers, pageReleases:
		items := a.pipelineSideNavItems(pid)
		if len(items) == 0 {
			return page.SideNav{}
		}
		return page.SideNav{
			Title: "Pipelines",
			Sections: []page.SideNavSection{
				{ID: "pipelines", Title: "PIPELINES", Tone: "cyan", Count: len(items), Items: items},
			},
		}
	}
	if a.ui.onWorkTab() >= 0 && pid == a.ui.currentPage() || isWorkTabID(pid) && a.ui.settingBool(domain.WorkPageSetting, true) {
		tabs := a.ui.shownWorkTabs()
		if len(tabs) == 0 {
			return page.SideNav{}
		}
		items := make([]page.SideNavItem, 0, len(tabs))
		for _, t := range tabs {
			items = append(items, page.SideNavItem{
				ID:     "work:" + string(t.id),
				Label:  a.tabLabel(t),
				Icon:   workTabIcon(t.id),
				Tone:   "cyan",
				Active: t.id == pid,
			})
		}
		return page.SideNav{
			Title: "Work",
			Sections: []page.SideNavSection{
				{ID: "work", Title: "WORK", Tone: "cyan", Count: len(items), Items: items},
			},
		}
	}
	return page.SideNav{}
}

func isWorkTabID(pid pageID) bool {
	for _, t := range workTabs {
		if t.id == pid {
			return true
		}
	}
	return false
}

func (a *App) pipelineSideNavItems(pid pageID) []page.SideNavItem {
	type entry struct {
		id      pageID
		label   string
		icon    string
		enabled bool
	}
	entries := []entry{
		{id: pagePipelines, label: "Pipelines", icon: "⚡", enabled: true},
		{id: pageLanes, label: "Lanes", icon: "⇢", enabled: true},
		{id: pageQueues, label: "Queues", icon: "≡", enabled: a.ui.settingBool("ui.queues_page", true)},
		{id: pageHelpers, label: a.helpersTab(), icon: "✦", enabled: a.ui.settingBool(domain.HelpersPageSetting, true)},
		{id: pageReleases, label: "Releases", icon: "◈", enabled: a.ui.settingBool(domain.ReleasesPageSetting, true)},
	}
	var items []page.SideNavItem
	for _, e := range entries {
		if !e.enabled {
			continue
		}
		active := pid == e.id
		items = append(items, page.SideNavItem{
			ID:     "pipe:" + string(e.id),
			Label:  e.label,
			Icon:   e.icon,
			Tone:   "cyan",
			Active: active,
		})
	}
	return items
}

func workTabIcon(id pageID) string {
	switch id {
	case pageCoordination:
		return "⇄"
	case pageQueues:
		return "≡"
	case pageDirty:
		return "!"
	case pageWorktrees:
		return "⌥"
	case pageRepos:
		return "▣"
	case pageWhatsNew:
		return "✦"
	}
	return "·"
}

func (a *App) sideMotionTargets() []string {
	if frame, ok := a.drawnRail(); ok {
		return frame.targets
	}
	return a.unifiedSideTargets(a.sideRows())
}

func (a *App) jumpSideGroup(step int) {
	targets := a.sideMotionTargets()
	if len(targets) == 0 {
		return
	}
	starts := sideGroupStarts(targets, a.sideRows(), a.activeSideNav())
	cur := a.sideTabs.Place(targets)
	next := list.JumpRootIndex(cur, len(targets), step, func(i int) bool { return starts[targets[i]] })
	if next != cur {
		a.sideTabs.Choose(targets, next)
		a.previewSideTab(a.sideTabs.Row())
	}
}

// The main pages have no heading. Other groups start at their heading
// when selectable, or at the first focusable row underneath it.
func sideGroupStarts(targets []string, rows []sideRow, nav page.SideNav) map[string]bool {
	starts := make(map[string]bool, len(targets))
	for i, target := range targets {
		firstAction := strings.HasPrefix(target, sideActionTargetPrefix) && (i == 0 || !strings.HasPrefix(targets[i-1], sideActionTargetPrefix))
		starts[target] = target == brandTarget || firstAction || target == pagesAccordionTarget
	}
	first := true
	for _, row := range rows {
		if row.head {
			first = true
		}
		if _, visible := starts[row.target]; visible && first {
			starts[row.target] = true
			first = false
		}
	}
	for _, section := range nav.Sections {
		if len(section.Items) > 0 {
			starts[sideNavTarget(section.Items[0].ID)] = true
		}
	}
	return starts
}

// unifiedSideTargets returns all keyboard-navigable target IDs in the left rail.
func (a *App) unifiedSideTargets(rows []sideRow) []string {
	return a.ui.sideNavTargets(rows, a.sideActions(), a.pagesAccordionOpen(), a.ui.sideNavActiveFirstOn(a.sideNavPage()), a.activeSideNav())
}

func (u *uiState) sideNavTargets(rows []sideRow, actions []sideAction, open, activeFirst bool, nav page.SideNav) []string {
	header := []string{}
	if u.sideTabsOn() {
		header = []string{brandTarget, foldTarget}
	}
	if !u.unifiedSideNavOn() {
		out := make([]string, 0, len(header)+len(actions)+len(rows))
		out = append(out, header...)
		for _, act := range actions {
			out = append(out, sideActionTarget(act.id))
		}
		return append(out, u.sideTargets(rows)...)
	}
	out := make([]string, 0, len(header)+len(actions)+len(rows)+8)
	out = append(out, header...)
	for _, act := range actions {
		out = append(out, sideActionTarget(act.id))
	}
	if activeFirst && hasSideNavItems(nav) {
		for _, sec := range nav.Sections {
			for _, item := range sec.Items {
				out = append(out, sideNavTarget(item.ID))
			}
		}
		out = append(out, pagesAccordionTarget)
		if open {
			out = append(out, u.sideTargets(rows)...)
		}
		return out
	}
	out = append(out, pagesAccordionTarget)
	if open {
		out = append(out, u.sideTargets(rows)...)
	}
	for _, sec := range nav.Sections {
		for _, item := range sec.Items {
			out = append(out, sideNavTarget(item.ID))
		}
	}
	return out
}

func (a *App) sideNavItemByID(id string) (page.SideNavItem, bool) {
	for _, sec := range a.activeSideNav().Sections {
		for _, item := range sec.Items {
			if item.ID == id {
				return item, true
			}
		}
	}
	return page.SideNavItem{}, false
}

func unreadSideItem(section, id string) bool {
	return section == "unread" || strings.HasPrefix(id, unreadPanePrefix) || strings.HasPrefix(id, "unread:")
}

//go:embed nav_unread_empty.txt
var navUnreadEmpty string

func (a *App) jumpUnread() string {
	var targets []string
	for _, sec := range a.activeSideNav().Sections {
		for _, item := range sec.Items {
			if unreadSideItem(sec.ID, item.ID) {
				targets = append(targets, sideNavTarget(item.ID))
			}
		}
	}
	if len(targets) == 0 {
		for _, row := range a.sideRows() {
			if !row.head && row.page.Kind == "page" && row.page.Sign != "" {
				targets = append(targets, row.target)
			}
		}
		if len(targets) == 0 {
			return strings.TrimSpace(navUnreadEmpty)
		}
		if !a.pagesAccordionOpen() {
			a.togglePagesAccordion()
		}
	}
	if a.sideTabs.HasKeys() {
		// Moving within the rail must preserve the origin for cancel.
		next := (slices.Index(targets, a.sideTabs.Row()) + 1) % len(targets)
		a.sideTabs.GoTo(targets[next])
	} else {
		a.sideTabs.Enter(targets[0])
	}
	a.previewSideTab(a.sideTabs.Row())
	return ""
}

// Stage entry follows the open page. Only an explicit jump should seek UNREAD.
func (a *App) focusSideTabsFromStage() {
	a.focusSideTabs()
}

// openPaneNeed jumps directly to whatever caused paneID to appear under NEEDS YOU:
// 1. an unanswered decision or question for paneID -> opens it directly;
// 2. waiting/blocked messages for paneID -> opens the unsent-text resolver or message review modal;
// 3. a live terminal waiting for input (needs_input) -> selects the pane on Live tab and attaches.
// Returns true if it navigated directly and handled focus itself.
func (a *App) openPaneNeed(paneID string) bool {
	if paneID == "" {
		return false
	}
	// 1. Open decision or question for this pane (decisions first, then questions; newest first).
	var openAsk domain.Record
	for _, kind := range []string{"decision", "question"} {
		for _, rec := range a.search.findRecords(kind, "") {
			if rec.StringProp("paneId") != paneID || !domain.NeedsAnswer(rec) {
				continue
			}
			if openAsk.ID == "" || rec.UpdatedAt.After(openAsk.UpdatedAt) {
				openAsk = rec
			}
		}
		if openAsk.ID != "" {
			a.deepLinkRecord(openAsk)
			return true
		}
	}
	// 2. Waiting or blocked messages for this pane.
	if recs := a.mail.messagesToReview(paneID); len(recs) > 0 {
		if len(recs) == 1 && recs[0].StringProp("state") == domain.MessageApproved && a.resolveUnsentTextMessages(recs, "") {
			return true
		}
		a.askAboutMessages(paneID, recs, "")
		return true
	}
	// 3. Live terminal waiting for input in the pane itself.
	if a.mux != nil {
		if info, ok := a.livePane(paneID); ok && info.Alive && info.Status == "needs_input" && !domain.IsShellHarness(info.Harness) {
			if a.ui.onPage(pageAgents) {
				a.tell(pageAgents, page.SideNavSelect{ID: "needs:" + paneID, Preview: false})
				a.tell(pageAgents, page.Command{Name: "terminals"})
			} else if a.ui.onPage(pageByPane) {
				a.tell(pageByPane, page.SideNavSelect{ID: "needs:" + paneID, Preview: false})
				a.tell(pageByPane, page.Command{Name: "terminals"})
			} else {
				target := a.ui.panesPage()
				a.switchPage(target)
				a.tell(target, page.SideNavSelect{ID: "needs:" + paneID, Preview: false})
				a.tell(target, page.Command{Name: "terminals"})
			}
			a.attachLivePane(paneID)
			return true
		}
	}
	return false
}

// activateSideNavItem applies a SideNav selection (preview or commit) for the active page.
// Returns true when commit navigation jumped directly to a specific destination and owns focus.
func (a *App) activateSideNavItem(id string, preview bool) bool {
	if raw, ok := strings.CutPrefix(id, "work:"); ok {
		if preview {
			return false
		}
		a.openWorkTab(pageID(raw))
		return false
	}
	if raw, ok := strings.CutPrefix(id, "pipe:"); ok {
		if preview {
			return false
		}
		target := pageID(raw)
		if target == pageQueues {
			a.openWorkTab(pageQueues)
			return false
		}
		a.openPipelineTab(target)
		return false
	}
	if paneID, ok := strings.CutPrefix(id, unreadPanePrefix); ok {
		if preview {
			if a.ui.onPage(pageByPane) || a.ui.onPage(pageAgents) {
				a.tellShown(page.SideNavSelect{ID: paneID, Preview: true})
			}
			return false
		}
		if a.viewAutoReadOn() {
			a.markPaneRead(paneID)
		}
		if !a.ui.onPage(pageByPane) && !a.ui.onPage(pageAgents) {
			a.switchPage(pageByPane)
		}
		a.tellShown(page.SideNavSelect{ID: paneID, Preview: false})
		return false
	}
	if !preview {
		if paneID, ok := strings.CutPrefix(id, "needs:"); ok && paneID != "" {
			if a.openPaneNeed(paneID) {
				return true
			}
		}
		if paneID, ok := paneIDFromSideNav(id); ok && a.viewAutoReadOn() {
			a.markPaneRead(paneID)
		}
	}
	a.tellShown(page.SideNavSelect{ID: id, Preview: preview})
	return false
}

// focusMainStage ensures pages whose duplicate inner rail is hidden by the unified left rail
// put focus into their main stage when leaving the left rail.
func (a *App) focusMainStage() {
	if !a.unifiedSideNavActive() {
		return
	}
	f, ok := a.hostedFacts()
	if !ok {
		return
	}
	switch a.ui.currentPage() {
	case pageByPane:
		if f.Extra["side"] == "panes" {
			a.tell(pageByPane, page.Command{Name: "enter_stage"})
		}
	case pageAgents:
		if f.Extra["nestedFocus"] == "nav" {
			a.tell(pageAgents, page.Command{Name: "enter_stage"})
		}
	case pageData:
		if f.Extra["focus"] == "nouns" {
			a.tell(pageData, page.Command{Name: "table"})
		}
	}
}

// drawSideAction renders a focusable, clickable sidebar quick-action button/badge.
func (a *App) drawSideAction(r render.Rect, act sideAction, folded, on bool, pal render.Palette) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	icon := cmp.Or(act.icon, "+")
	keyHint := ""
	if !folded && !act.alert && act.actionID != "" && a.chrome.chromeKeyHintsOn() {
		keyHint = a.chrome.chromeKey(act.actionID)
	}
	if on {
		a.screen.FillRect(r, ' ', pal.Text, pal.FocusBg, vt.AttrBold)
		a.screen.DrawText(r.X, r.Y, 1, "▌", pal.Focus, pal.FocusBg, 0)
		if folded {
			a.screen.DrawText(r.X+2, r.Y, 1, icon, pal.Focus, pal.FocusBg, vt.AttrBold)
		} else {
			a.drawSideActionLabel(render.Rect{X: r.X + 1, Y: r.Y, W: max(1, r.W-2), H: 1}, icon, act.label, keyHint, pal.Focus, pal.Text, pal.FocusBg, pal.SurfaceHi, pal)
		}
	} else if act.alert {
		pill := render.Rect{X: r.X + 1, Y: r.Y, W: max(1, r.W-2), H: 1}
		a.screen.FillRect(pill, ' ', pal.Text, pal.Crimson, vt.AttrBold)
		if folded {
			a.screen.DrawText(pill.X+pill.W/2, r.Y, 1, icon, pal.Text, pal.Crimson, vt.AttrBold)
		} else {
			a.drawSideActionLabel(pill, icon, act.label, "", pal.Text, pal.Text, pal.Crimson, pal.Crimson, pal)
		}
		if edge, _ := a.redGradientEdge(pill.W, pal, time.Now()); edge.Shown() {
			a.screen.FillEdge(pill, edge, pal.Bg, pal.Text)
		}
	} else {
		pill := render.Rect{X: r.X + 1, Y: r.Y, W: max(1, r.W-2), H: 1}
		a.screen.FillRect(pill, ' ', pal.Text, pal.SurfaceHi, vt.AttrBold)
		if folded {
			a.screen.DrawText(pill.X+pill.W/2, r.Y, 1, icon, pal.Accent, pal.SurfaceHi, vt.AttrBold)
		} else {
			a.drawSideActionLabel(pill, icon, act.label, keyHint, pal.Accent, pal.Text, pal.SurfaceHi, pal.Surface, pal)
		}
	}
	a.chrome.sideHit(r, sideActionTarget(act.id))
}

func (a *App) drawSideActionLabel(pill render.Rect, icon, label, keyHint string, iconFG, labelFG, bg, keyBG vt.Color, pal render.Palette) {
	iconW := runewidth.StringWidth(icon)
	textW := iconW + 1 + runewidth.StringWidth(label)
	keyW := 0
	if keyHint != "" {
		if kw := runewidth.StringWidth(keyHint) + 2; pill.W >= textW+2+kw+1 {
			keyW = kw
		}
	}
	startX := pill.X + max(1, (pill.W-textW)/2)
	labelEnd := pill.X + pill.W
	if keyW > 0 {
		startX = pill.X + 1
		labelEnd = pill.X + pill.W - keyW - 1
	}
	x := a.screen.DrawText(startX, pill.Y, iconW, icon, iconFG, bg, vt.AttrBold)
	if avail := labelEnd - (x + 1); avail > 0 {
		a.screen.DrawTruncated(x+1, pill.Y, avail, label, labelFG, bg, vt.AttrBold)
	}
	if keyW > 0 {
		kx := pill.X + pill.W - keyW
		a.screen.DrawBadge(kx, pill.Y, pill.X+pill.W, keyHint, pal.Muted, keyBG, false)
	}
}

func (a *App) drawPagesAccordionHeader(r render.Rect, layout domain.PageLayout, keys bool, pal render.Palette) {
	open := a.pagesAccordionOpen()
	on := keys && a.sideTabs.Row() == pagesAccordionTarget
	pageCount, waiting, hasNew := 0, 0, false
	for _, p := range layout.Rows() {
		if p.Kind == "task" {
			continue
		}
		pageCount++
		waiting += p.Waiting
		if p.Sign != "" {
			hasNew = true
		}
	}
	bg, fg := pal.Surface, pal.Muted
	if !open && hasNew {
		fg = pal.Gold
	}
	if on {
		bg, fg = pal.FocusBg, pal.Text
	}
	if bg != pal.Surface {
		a.screen.FillRect(r, ' ', fg, bg, 0)
	}
	if on {
		a.screen.DrawTruncated(r.X, r.Y, 1, "▌", pal.Focus, bg, 0)
	}
	label := "▾ PAGES"
	if !open {
		label = "▸ PAGES"
	}
	right := fmt.Sprintf("(%d)", pageCount)
	rightFG := fg
	if !open && waiting > 0 {
		right = fmt.Sprintf("?%d (%d)", waiting, pageCount)
		rightFG = pal.Amber
	}
	rw := runewidth.StringWidth(right)
	labelW := runewidth.StringWidth(label)
	keyHint := ""
	if a.chrome.chromeKeyHintsOn() {
		keyHint = cmp.Or(a.chrome.chromeKey("ui.tabs.focus"), a.chrome.chromeKey("ui.side_nav.focus"))
	}
	keyW := 0
	if keyHint != "" {
		if kw := runewidth.StringWidth(keyHint) + 2; r.X+r.W-rw-1-kw-1 >= r.X+1+labelW+1 {
			keyW = kw
		}
	}
	if keyW > 0 {
		kx := r.X + r.W - rw - 1 - keyW - 1
		a.screen.DrawTruncated(r.X+1, r.Y, max(1, kx-r.X-2), label, fg, bg, vt.AttrBold)
		keyBG := pal.SurfaceHi
		if on {
			keyBG = pal.Surface
		}
		a.screen.DrawBadge(kx, r.Y, kx+keyW, keyHint, pal.Muted, keyBG, false)
	} else {
		a.screen.DrawTruncated(r.X+1, r.Y, max(1, r.W-rw-2), label, fg, bg, vt.AttrBold)
	}
	a.screen.DrawTruncated(r.X+r.W-rw-1, r.Y, rw, right, rightFG, bg, vt.AttrBold)
	a.chrome.sideHit(r, pagesAccordionTarget)
}

func (a *App) drawSideNavHead(r render.Rect, sec page.SideNavSection, pal render.Palette) {
	fg := pal.Muted
	if sec.Tone != "" {
		fg = pal.SemanticColor(sec.Tone)
	}
	cnt := sec.Count
	if cnt <= 0 {
		cnt = len(sec.Items)
	}
	right := strconv.Itoa(cnt)
	rw := runewidth.StringWidth(right)
	a.screen.DrawTruncated(r.X+1, r.Y, max(1, r.W-rw-3), strings.ToUpper(sec.Title), fg, pal.Surface, vt.AttrBold)
	a.screen.DrawTruncated(r.X+r.W-rw-1, r.Y, rw, right, fg, pal.Surface, 0)
}

// drawSideSubagents is the line below a pane of the list, clicked as the row above it.
func (a *App) drawSideSubagents(r render.Rect, item page.SideNavItem, on bool, pal render.Palette) {
	a.chrome.sideHit(r, sideNavTarget(item.ID))
	dotstrip.DrawSideSubagents(a.screen, r, item, on, pal, newPageSnapshot(a))
}

func (a *App) drawSideNavItem(r render.Rect, item page.SideNavItem, on bool, pal render.Palette) {
	bg := pal.Surface
	fg, attr := pal.TextDim, vt.Attr(0)
	iconFG := pal.Muted
	if item.Tone != "" {
		iconFG = pal.SemanticColor(item.Tone)
	}
	badgeFG := pal.Muted
	if item.BadgeTone != "" {
		badgeFG = pal.SemanticColor(item.BadgeTone)
	}
	switch {
	case on:
		bg, fg, iconFG, attr = pal.FocusBg, pal.Text, pal.Focus, vt.AttrBold
	case item.Active:
		bg, fg, attr = pal.SurfaceHi, pal.Text, vt.AttrBold
	}
	if bg != pal.Surface {
		a.screen.FillRect(r, ' ', fg, bg, 0)
	}
	if on {
		a.screen.DrawTruncated(r.X, r.Y, 1, "▌", pal.Focus, bg, 0)
	}
	x, end := r.X+1, r.X+r.W-1
	if item.BarTone != "" {
		a.screen.DrawTruncated(x, r.Y, 1, "▎", pal.SemanticColor(item.BarTone), bg, 0)
		x++
	}
	icon := cmp.Or(item.Icon, "·")
	a.screen.DrawTruncated(x, r.Y, 2, icon, iconFG, bg, attr)
	x += 2
	if item.Badge != "" {
		bw := runewidth.StringWidth(item.Badge)
		if end-bw-1 > x {
			a.screen.DrawTruncated(end-bw, r.Y, bw, item.Badge, badgeFG, bg, vt.AttrBold)
			end -= bw + 1
		}
	}
	a.screen.DrawTruncated(x, r.Y, max(1, end-x), item.Label, fg, bg, attr)
	a.chrome.sideHit(r, sideNavTarget(item.ID))
}
