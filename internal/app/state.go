package app

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/appstate"
	"ofam.dev/mabuchii/internal/cache"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/list"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-edit/textedit"
	"ofam.dev/o-tui/motion"
)

type pageID string

const (
	pageFocus      pageID = "focus"
	pageFeed       pageID = "feed"
	pageAgents     pageID = "agents"
	pageTasks      pageID = "tasks"
	pagePipelines  pageID = "pipelines"
	pageData       pageID = "data"
	pageConfig     pageID = "config"
	pageQuestions  pageID = "questions"
	pageToday      pageID = "today"
	pageSchedules  pageID = "schedules"
	pageShow       pageID = "show"
	pageCustom     pageID = "custom_page"
	pageExtension  pageID = "extension_page"
	pageDiff       pageID = "diff"
	pageFiles      pageID = "files"
	pageReplay     pageID = "replay"
	pageActivity   pageID = "activity"
	pagePrompts    pageID = "prompts"
	pageChecklists pageID = "checklists"
)

type mainPage struct {
	id    pageID
	num   string
	label string
}

var pageOrder = mainPages()

func mainPages() []mainPage {
	var out []mainPage
	for _, p := range domain.MainPages() {
		out = append(out, mainPage{id: pageID(p.ID), num: p.Key, label: p.Title})
	}
	return out
}

type overlayKind string

const (
	overlayNone      overlayKind = ""
	overlayPalette   overlayKind = "palette"
	overlayActions   overlayKind = "actions"
	overlayHelp      overlayKind = "help"
	overlayInput     overlayKind = "input"
	overlayPicker    overlayKind = "picker"
	overlayForm      overlayKind = "form"
	overlayConfirm   overlayKind = "confirm"
	overlayCard      overlayKind = "card"
	overlaySummary   overlayKind = "summary"
	overlayToday     overlayKind = "today"
	overlayAbout     overlayKind = "about"
	overlayTasks     overlayKind = "tasks"
	overlayChecklist overlayKind = "checklist"
	overlayFiles     overlayKind = "files"
	overlayReader    overlayKind = "reader"
	overlayCopyMode  overlayKind = "copy_mode"
	overlayMessages  overlayKind = "messages"
	overlayPage      overlayKind = "page"
)

type dataCache struct {
	lists              *cache.EpochCache // every list of records that pages show: see cachedLists
	lazyKinds          map[string]bool   // nouns lazily cached on demand in lists
	stored             *store.Window
	from               listInputs               // what the lists were made with, besides the records
	belongs            func(domain.Record) bool // whether a record shows with the project of from; nil without one
	listed             map[string]int64         // the load that last made the list of a noun, "" for all
	viewed             int64                    // how often the lists became others without a write: another filter, search or project
	reworded           int64                    // how often the copies of turns for reading became others without a write
	keys               []domain.Record          // what the keymap has
	marked             int                      // how many active warm records in stored are marked
	dotRels            []domain.Relation
	dotLoadErr         string
	epoch              int64
	labels             map[domain.Ref]string
	schemas            []domain.NounSchema
	composedByKind     map[string][]string
	counts             map[string]int
	projectSet         map[string]map[domain.Ref]bool
	tracks             map[domain.Ref][]string
	artifacts          map[string][]domain.Record
	artifactsEpoch     int64
	artifactsCodeFiles bool
	pipeSteps          pipeStepCache
	mainSearch         listSearch
	projectFilter      string
	themeProjectID     string
	palette            render.Palette
	undoTreeEpoch      int64
	undoTreePending    <-chan *domain.UndoTreeSnapshot
	undoTreeRequested  bool
	undoTreeLoaded     bool
	undoTree           domain.UndoTreeSnapshot

	// The lists of the same nouns. Only the locked tests read them here: everything else asks list.
	tasks, pipelines []domain.Record
}

// uiState holds all private mutable UI state owned exclusively by App's event loop.
// Zero exported fields.
type uiState struct {
	session             appstate.AppState // focus, scope, regions and what is open over the page
	page                pageID
	leaveTool           func() // ends the program and the socket of the extension page
	majorMode           string // normal, insert, terminal, command, search
	inspectorOpen       bool
	inspectorPinned     bool
	inspectorPinRef     domain.Ref
	yankRec             *domain.Record
	yankText            string
	kept                *ranAction // an answer that waits for the owner to open the Result page
	warned              warnings   // they wait for the same
	statusRoom          int        // cells that the bottom line has for a message
	winPrefixPending    bool
	searchBuf           *textedit.Buffer
	searchEditing       bool
	activeTagFilter     string
	activeProjectFilter string
	statusMsg           string
	statusIsErr         bool
	leaderPending       bool
	vimCount            int

	// Live terminal attachment
	activeTermPaneID string // explicit pane ID when attached from Feed/modal PTY view
	drawn            drawnTerminals
	pasteBracketed   bool
	pasteManual      bool
	pastePriorMode   string
	pastingAt        time.Time
	overlayDrafts    map[string]string

	// Per-frame overlay occlusion tracking
	overlayRect render.Rect

	// Terminal layout
	muxLayout string // grid, columns, stack, focus

	// The top overlay. Only showOverlays sets it, together with the session; the locked tests read and set it.
	overlay           overlayKind
	overlayBuf        *textedit.Buffer
	overlayIdx        int
	overlayInsert     bool
	modalPageID       pageID // hosted page shown inside the reusable overlayPage modal
	modalPageTitle    string // header title for overlayPage
	omniReturnPending bool   // auto-return focus to Dashboard Omni-Composer when current modal closes

	// Cached snapshot data reloaded when store epoch advances
	cache       dataCache
	lastFrameUs int64
	frameCount  uint64
}

func newUIState(session appstate.AppState) *uiState {
	return &uiState{
		session:       session,
		page:          pageFocus,
		majorMode:     "normal",
		inspectorOpen: true,
		searchBuf:     textedit.New(""),
		overlayBuf:    textedit.New(""),
		overlayDrafts: map[string]string{},
		muxLayout:     "grid",
		cache: dataCache{
			lists:   newWindowLists(),
			epoch:   -1,
			palette: render.DefaultPalette(),
			counts:  map[string]int{},
		},
	}
}

func (c *dataCache) schemaList() []domain.NounSchema { return c.schemas }
func (c *dataCache) currentPalette() render.Palette  { return c.palette }
func (c *dataCache) projectMembers(id string) map[domain.Ref]bool {
	return c.projectSet[id]
}

// settingValue is like settingString, but an empty value is a choice of the user.
func (c *dataCache) settingValue(id, missing string) string {
	if s, ok := c.setting(id); ok {
		return strings.TrimSpace(s.StringProp("value"))
	}
	return missing
}

func (c *dataCache) find(key cache.CacheKey, id string) (domain.Record, bool) {
	list := c.list(key)
	if i := slices.IndexFunc(list, func(rec domain.Record) bool { return rec.ID == id }); i >= 0 {
		return list[i], true
	}
	return domain.Record{}, false
}

// setting is one of the list of settings, without looking through the list.
func (c *dataCache) setting(id string) (domain.Record, bool) {
	if c.stored == nil {
		return domain.Record{}, false
	}
	return c.stored.Setting(id)
}

func (c *dataCache) theme(id string) (domain.Record, bool) { return c.find("theme", id) }

func (c *dataCache) loadedEpoch() int64 { return c.epoch }
func (c *dataCache) markedRecords() int { return c.marked }

func (c *dataCache) records(kind string, keep func(domain.Record) bool) []domain.Record {
	if c.stored == nil {
		return nil
	}
	return c.stored.ShownActiveOf(kind, keep)
}

func (c *dataCache) forEachActive(kind string, fn func(domain.Record)) {
	if c.stored != nil {
		c.stored.ForEachShownActive(kind, fn)
	}
}

// storedList is every record of a noun that is not archived, whatever the search and the project are.
func (c *dataCache) storedList(kind string) []domain.Record {
	if c.stored == nil {
		return nil
	}
	return c.stored.List(domain.Query{Kind: kind})
}

func (c *dataCache) settingString(id, fallback string) string {
	return cmp.Or(c.settingValue(id, ""), fallback)
}

// label is the name of a record that was looked up since the last load.
func (c *dataCache) label(ref domain.Ref) (string, bool) {
	label, ok := c.labels[ref]
	return label, ok
}

func (c *dataCache) setLabel(ref domain.Ref, label string) {
	if c.labels == nil {
		c.labels = map[domain.Ref]string{}
	}
	c.labels[ref] = label
}

// loaded is a record from memory, whatever the filters of the lists.
func (c *dataCache) loaded(ref domain.Ref) (domain.Record, bool) {
	if c.stored == nil {
		return domain.Record{}, false
	}
	return c.stored.ShownActive(ref)
}

func (c *dataCache) loadError() string                         { return c.dotLoadErr }
func (c *dataCache) countOf(kind string) int                   { return c.counts[kind] }
func (c *dataCache) recordCounts() map[string]int              { return c.counts }
func (c *dataCache) tracksOf(ref domain.Ref) []string          { return c.tracks[ref] }
func (u *uiState) label(ref domain.Ref) (string, bool)         { return u.cache.label(ref) }
func (u *uiState) setLabel(ref domain.Ref, label string)       { u.cache.setLabel(ref, label) }
func (u *uiState) loaded(ref domain.Ref) (domain.Record, bool) { return u.cache.loaded(ref) }
func (u *uiState) loadError() string                           { return u.cache.loadError() }
func (u *uiState) countOf(kind string) int                     { return u.cache.countOf(kind) }
func (u *uiState) recordCounts() map[string]int                { return u.cache.recordCounts() }
func (u *uiState) tracksOf(ref domain.Ref) []string            { return u.cache.tracksOf(ref) }
func (u *uiState) lists() *dataCache                           { return &u.cache }
func (u *uiState) forgetLoaded()                               { u.cache.invalidateEpoch() }

func (u *uiState) activeProject() string { return u.activeProjectFilter }
func (u *uiState) onPage(id pageID) bool { return u.page == id }
func (u *uiState) currentPage() pageID   { return u.page }
func (u *uiState) typing() bool {
	return u.majorMode == "insert" || (u.majorMode == domain.PasteModeID && u.pastePriorMode == "insert")
}
func (u *uiState) cachedProjects() []domain.Record { return u.listOf(projectsKey) }
func (u *uiState) cachedTasks() []domain.Record    { return u.listOf("task") }
func (u *uiState) cachedTaskTree() []domain.Record { return u.listOf(taskTreeKey) }

func (u *uiState) currentVimCount() int             { return u.vimCount }
func (u *uiState) setVimCount(n int)                { u.vimCount = n }
func (u *uiState) isLeaderPending() bool            { return u.leaderPending }
func (u *uiState) setLeaderPending(on bool)         { u.leaderPending = on }
func (u *uiState) setSearchEditing(on bool)         { u.searchEditing = on }
func (u *uiState) searchBuffer() *textedit.Buffer   { return u.searchBuf }
func (u *uiState) activeTag() string                { return u.activeTagFilter }
func (u *uiState) paneLayout() string               { return u.muxLayout }
func (u *uiState) setStatus(msg string, isErr bool) { u.statusMsg, u.statusIsErr = msg, isErr }
func (u *uiState) isInspectorOpen() bool            { return u.inspectorOpen }
func (u *uiState) isInspectorPinned() bool          { return u.inspectorPinned }
func (u *uiState) toggleInspector()                 { u.inspectorOpen = !u.inspectorOpen }
func (u *uiState) unpinInspector()                  { u.inspectorPinned, u.inspectorPinRef = false, domain.Ref{} }
func (u *uiState) pinInspector(ref domain.Ref) {
	u.inspectorOpen, u.inspectorPinned, u.inspectorPinRef = true, true, ref
}

func (u *uiState) countFrame(took time.Duration) {
	u.lastFrameUs = took.Microseconds()
	u.frameCount++
}
func (u *uiState) frameMillis() float64 { return float64(u.lastFrameUs) / 1000 }

// openCommandList shows the palette or the actions list. A hosted modal it was opened from
// stays underneath, and comes back when the list closes.
func (u *uiState) openCommandList(kind overlayKind) {
	under := overlayNone
	if isPreservedModal(u.overlay) {
		under = u.overlay
	} else if u.showsCommandList() {
		under = u.overlayUnder()
	}
	if under == overlayNone {
		u.showOverlays(kind)
	} else {
		u.showOverlays(under, kind)
	}
	u.overlayBuf.Clear()
	u.overlayIdx = 0
	u.overlayInsert = true
}

// focusModal is the modal whose record has the focus, also while a command list is over it.
func (u *uiState) focusModal() (overlayKind, bool) {
	kind := u.overlay
	if u.showsCommandList() {
		kind = u.overlayUnder()
	}
	return kind, kind == overlayTasks || kind == overlayToday || kind == overlaySummary || kind == overlayChecklist || kind == overlayPage
}
func (u *uiState) takeOverlayUnder() overlayKind {
	k := u.overlayUnder()
	if k != overlayNone {
		u.showOverlays(u.overlay)
	}
	return k
}

func (u *uiState) showsCommandList() bool {
	return u.overlay == overlayPalette || u.overlay == overlayActions || u.overlay == overlayHelp
}
func (u *uiState) cachedContexts() []domain.Record    { return u.listOf("context") }
func (u *uiState) cachedDirs() []domain.Record        { return u.listOf("dir") }
func (u *uiState) cachedSchemas() []domain.NounSchema { return u.cache.schemaList() }
func (u *uiState) currentPalette() render.Palette     { return u.cache.currentPalette() }
func (u *uiState) projectMembers(id string) map[domain.Ref]bool {
	return u.cache.projectMembers(id)
}
func (u *uiState) settingString(id, fallback string) string {
	return u.cache.settingString(id, fallback)
}
func (u *uiState) settingValue(id, missing string) string  { return u.cache.settingValue(id, missing) }
func (u *uiState) setting(id string) (domain.Record, bool) { return u.cache.setting(id) }
func (u *uiState) setWinPrefix(on bool)                    { u.winPrefixPending = on }
func (u *uiState) theme(id string) (domain.Record, bool)   { return u.cache.theme(id) }
func (u *uiState) cacheEpoch() int64                       { return u.cache.loadedEpoch() }
func (u *uiState) cachedRecords(kind string, keep func(domain.Record) bool) []domain.Record {
	return u.cache.records(kind, keep)
}
func (u *uiState) forEachActive(kind string, fn func(domain.Record)) {
	u.cache.forEachActive(kind, fn)
}
func (u *uiState) attachTerminal(paneID string) {
	u.pasteManual = false
	u.pastePriorMode = ""
	u.activeTermPaneID, u.majorMode = paneID, "terminal"
}

// drawnTerminals are the terminals that the last frame showed, and what it showed them on.
type drawnTerminals struct {
	shown   map[string]bool
	focused string
	on      pageID
	under   overlayKind
}

func (d drawnTerminals) has(paneID string, on pageID, under overlayKind) bool {
	return d.shown[paneID] && d.on == on && d.under == under
}
func (d drawnTerminals) focusedPane() string { return d.focused }

func (u *uiState) drewTerminals(shown map[string]bool, focused string) {
	u.drawn = drawnTerminals{shown: shown, focused: focused, on: u.page, under: u.overlay}
}

// drewTerminal is whether the last frame showed the terminal of a pane on this page. What an
// earlier page or overlay showed does not count.
func (u *uiState) drewTerminal(on pageID, paneID string) bool {
	return u.drawn.has(paneID, on, u.overlay)
}
func (u *uiState) focusedTerminal() string { return u.drawn.focusedPane() }
func (u *uiState) attachedPane() string    { return u.activeTermPaneID }
func (u *uiState) inTerminal() bool        { return u.majorMode == "terminal" }

// setInsert goes to insert mode or back to normal mode.
func (u *uiState) setInsert(on bool) {
	if u.majorMode == domain.PasteModeID {
		if on {
			u.pastePriorMode = "insert"
		} else {
			u.pastePriorMode = "normal"
		}
		return
	}
	if u.majorMode = "normal"; on {
		u.majorMode = "insert"
	}
}
func (u *uiState) attachedTerminal() (string, bool) {
	return u.activeTermPaneID, u.majorMode == "terminal"
}
func (u *uiState) detachTerminal() {
	u.majorMode = "normal"
	u.activeTermPaneID = ""
	u.leaderPending = false
}

func (u *uiState) hasOverlay() bool                   { return u.overlay != overlayNone }
func (u *uiState) showsOverlay(kind overlayKind) bool { return u.overlay == kind }
func (u *uiState) currentOverlay() overlayKind        { return u.overlay }
func (u *uiState) currentOverlayRect() render.Rect    { return u.overlayRect }
func (u *uiState) setOverlayInsert(on bool)           { u.overlayInsert = on }
func (u *uiState) setYank(rec *domain.Record, text string) {
	if rec != nil {
		cp := rec.Clone()
		u.yankRec = &cp
	} else {
		u.yankRec = nil
	}
	u.yankText = text
}
func (u *uiState) clearOverlay() {
	u.showOverlays()
	u.overlayInsert = false
}
func (u *uiState) exitTransientModes() {
	u.exitPasteMode()
	u.detachTerminal()
	u.searchEditing = false
	if u.majorMode == "insert" {
		u.majorMode = "normal"
	}
}
func (u *uiState) isSearchEditing() bool           { return u.searchEditing }
func (c *dataCache) invalidateEpoch()              { c.epoch = -1 }
func (u *uiState) isWinPrefixPending() bool        { return u.winPrefixPending }
func (u *uiState) cachedLanes() []domain.Record    { return u.listOf("lane") }
func (u *uiState) cachedPulls() []domain.Record    { return u.listOf("pr") }
func (u *uiState) cachedProfiles() []domain.Record { return u.listOf("profile") }
func (u *uiState) cachedTags() []domain.Record     { return u.listOf("tag") }
func (u *uiState) resetOverlayScroll()             { u.scrollOverlay(0) }

func (u *uiState) scrollPastEnd() bool { return u.settingBool(domain.ScrollPastEndSetting, true) }

func (u *uiState) settleOverlayScroll(cur, n, visible, scrolloff int) (top, bottom int) {
	if n <= 0 {
		u.scrollOverlay(0)
		return 0, 0
	}
	vis := max(1, visible)
	top = list.ClampTopOpt(u.overlayTop(), cur, n, vis, scrolloff, u.scrollPastEnd())
	u.scrollOverlay(top)
	return top, min(n-1, top+vis-1)
}

func (u *uiState) activeProjectID() string {
	if p := strings.TrimSpace(u.activeProject()); p != "" {
		return p
	}
	return strings.TrimSpace(u.settingString("project.active", ""))
}

// activeSearchBuf is the search text of a page that does not keep its own: see searchBox.
func (a *App) activeSearchBuf() *textedit.Buffer {
	return a.ui.searchBuffer()
}

func (u *uiState) modalCapturesFocus() bool {
	_, ok := u.focusModal()
	return ok
}

func (a *App) focusedRecord() (domain.Record, bool) {
	if a.sideTabs.HasKeys() && !a.ui.modalCapturesFocus() {
		return a.sideTabRecord()
	}
	return a.pageRecord()
}

// pageRecord is the record that has the focus in the page, also while the keys are in the list
// of pages beside it.
func (a *App) pageRecord() (domain.Record, bool) {
	f := a.focusFacts()
	return f.Focused, f.HasFocused
}

// focusFacts are those of the page, or of a hosted task/preview modal over it.
func (a *App) focusFacts() page.Facts {
	if kind, on := a.ui.focusModal(); on {
		if f, ok := a.modalFacts(kind); ok {
			return f
		}
	}
	f, _ := a.hostedFacts()
	return f
}

func (a *App) currentFacts() domain.Facts {
	facts := a.baseFacts()
	var pos, n int
	if buf := a.inputBuffer(); buf != nil && facts.MajorMode == "insert" {
		pos, n = buf.Cursor(), buf.Len()
	} else if a.replyFocused() {
		pos, n = a.reply.Caret()
	} else if at, size, ok := a.pageCaret(); ok && (facts.MajorMode == "insert" || a.over.dialogOpen()) {
		pos, n = at, size
	} else if t := a.motionTarget(facts); motionTargetHasCursor(t) {
		pos, n = motionTargetPos(t), t.size
	}
	facts.Empty = n == 0
	facts.AtTop = pos <= 0
	facts.AtBottom = pos >= n-1
	return facts
}

func (a *App) baseFacts() domain.Facts {
	here := a.focusFacts()
	rec, hasFocus := here.Focused, here.HasFocused
	if a.sideTabs.HasKeys() && !a.ui.modalCapturesFocus() {
		rec, hasFocus = a.sideTabRecord()
	}
	dot, focused := a.dots.Focused()
	f := domain.Facts{
		DotFocused: focused, DotCount: a.dots.Count(), DotKind: dot.Kind, DotID: dot.Ref.ID,
		Page:             string(a.ui.currentPage()),
		MajorMode:        a.inputMode(),
		FocusedKind:      rec.Kind,
		FocusedID:        rec.ID,
		FocusedProps:     nonEmptyProps(rec, hasFocus),
		FocusedPropTypes: a.ui.nonEmptyPropTypes(rec, hasFocus),
		HasFocus:         hasFocus,
		OverlayOpen:      a.ui.hasOverlay(),
		OverlayKind:      string(a.ui.currentOverlay()),
		LiveAttach:       a.ui.inTerminal(),
		Filtering:        a.searchBox().Text != "" || a.ui.isSearchEditing(),
	}
	if _, _, at := a.ui.tabRow(); at >= 0 {
		f.Extra = map[string]string{"workTab": "true"}
	}
	if on, ok := a.hostedFacts(); ok && on.Extra["file"] != "" {
		f.Extra = maps.Clone(f.Extra)
		if f.Extra == nil {
			f.Extra = map[string]string{}
		}
		f.Extra["changedFile"] = "true"
	}
	f.Extra = a.ui.withPlace(f.Extra, rec, here.Places)
	if (here.HasFocused || len(here.Guards) > 0) && !f.OverlayOpen {
		if f.Extra == nil {
			f.Extra = map[string]string{}
		}
		maps.Copy(f.Extra, here.Guards)
		// A page record, distinct from focus in an overlay or the side tabs.
		if here.HasFocused {
			f.Extra["hasFocused"] = "true"
		}
	}
	if a.sideTabsFocused() {
		// The list has only its own mode. The modes of the record of a row are in its actions (;).
		f.Page, f.Extra = sideTabsPage, a.sideTabsFacts()
		if a.ui.inPasteMode() {
			if f.Extra == nil {
				f.Extra = map[string]string{}
			}
			f.Extra["pasting"] = "true"
			if a.ui.isPasteManual() {
				f.Extra["pasteSource"] = "manual"
			} else {
				f.Extra["pasteSource"] = "bracketed"
			}
		}
		list := f
		list.HasFocus, list.FocusedKind, list.FocusedID = false, "", ""
		list.FocusedProps = nil
		list.FocusedPropTypes = nil
		f.MinorModes = a.ui.minorModesForFacts(list)
		return f
	}
	if !f.OverlayOpen && !f.Filtering {
		// no filter is open
	} else if _, on := a.filterKind(); on {
		if f.Extra == nil {
			f.Extra = map[string]string{}
		}
		f.Extra["filterByMode"] = "true"
		if a.finding() {
			f.Extra["finding"] = "true"
		}
	}
	if !f.OverlayOpen && !a.ui.isSearchEditing() && !a.replyFocused() && here.Editing {
		if f.Extra == nil {
			f.Extra = map[string]string{}
		}
		f.Extra["pageEditing"] = "true"
	}
	if a.ui.settingBool(store.PageMinorModesSetting, true) {
		if modeID := "minor.page." + f.Page; a.ui.isPageMinorModeDisabled(modeID) {
			if f.Extra == nil {
				f.Extra = map[string]string{}
			}
			f.Extra["pageModeOff"] = modeID
		}
	}
	if f.MajorMode == "normal" && !f.OverlayOpen && !f.LiveAttach {
		f.Extra = a.withCycleFacts(f.Extra, here)
	}
	if a.ui.inPasteMode() {
		if f.Extra == nil {
			f.Extra = map[string]string{}
		}
		f.Extra["pasting"] = "true"
		if a.ui.isPasteManual() {
			f.Extra["pasteSource"] = "manual"
		} else {
			f.Extra["pasteSource"] = "bracketed"
		}
	}
	f.TermVisible = a.focusedTerminalVisible(rec, here)
	f.MinorModes = a.ui.minorModesForFacts(f)
	f.AddMinorModes(here.MinorModes...)
	if df, open := a.dialogFacts(); open {
		if len(df.Guards) > 0 {
			if f.Extra == nil {
				f.Extra = map[string]string{}
			}
			maps.Copy(f.Extra, df.Guards)
		}
		for _, mm := range df.MinorModes {
			if !a.ui.isModeDisabled(mm) {
				f.AddMinorModes(mm)
			}
		}
	} else if a.ui.hasOverlay() {
		if mf, ok := a.modalFacts(a.ui.currentOverlay()); ok {
			if len(mf.Guards) > 0 {
				if f.Extra == nil {
					f.Extra = map[string]string{}
				}
				maps.Copy(f.Extra, mf.Guards)
			}
			for _, mm := range mf.MinorModes {
				if !a.ui.isModeDisabled(mm) {
					f.AddMinorModes(mm)
				}
			}
		}
	}
	return f
}

func clampIdx(idx, n int) int { return motion.Clamp(idx, n) }

// minorModesOf returns the minor modes rec would have if it had the focus.
func (a *App) minorModesOf(rec domain.Record) []string {
	return a.ui.minorModesForFacts(domain.Facts{
		Page:             string(a.ui.currentPage()),
		MajorMode:        a.inputMode(),
		FocusedKind:      rec.Kind,
		FocusedID:        rec.ID,
		FocusedProps:     nonEmptyProps(rec, true),
		FocusedPropTypes: a.ui.nonEmptyPropTypes(rec, true),
		HasFocus:         true,
		OverlayOpen:      a.ui.hasOverlay(),
		OverlayKind:      string(a.ui.currentOverlay()),
		LiveAttach:       a.ui.inTerminal(),
	})
}

// nonEmptyProps returns the sorted non-empty property names present on rec.
func nonEmptyProps(rec domain.Record, hasFocus bool) []string {
	if !hasFocus || len(rec.Props) == 0 {
		return nil
	}
	var out []string
	for k, v := range rec.Props {
		if v == nil {
			continue
		}
		if s, ok := v.(string); ok && strings.TrimSpace(s) == "" {
			continue
		}
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// nonEmptyPropTypes returns the sorted unique schema PropertyType strings for every
// property declared on rec's NounSchema that carries a non-empty value on rec.
func (u *uiState) nonEmptyPropTypes(rec domain.Record, hasFocus bool) []string {
	if !hasFocus || rec.Kind == "" || len(rec.Props) == 0 {
		return nil
	}
	sc := u.schemaFor(rec.Kind)
	if len(sc.Properties) == 0 {
		return nil
	}
	seen := make(map[string]bool)
	var out []string
	add := func(pt string) {
		if pt != "" && !seen[pt] {
			seen[pt] = true
			out = append(out, pt)
		}
	}
	for _, ps := range sc.Properties {
		v, ok := rec.Props[ps.Name]
		if !ok || v == nil {
			continue
		}
		if s, isStr := v.(string); isStr && strings.TrimSpace(s) == "" {
			continue
		}
		if ss, isSlice := v.([]string); isSlice && len(ss) == 0 {
			continue
		}
		if aa, isSlice := v.([]any); isSlice && len(aa) == 0 {
			continue
		}
		add(string(ps.Type))
		if ps.ListOf == domain.ListOfFolders {
			add(string(domain.PropDir))
		}
	}
	slices.Sort(out)
	return out
}

func (c *dataCache) rebuildComposedKinds() {
	byKind := make(map[string]domain.NounSchema, len(c.schemas))
	for _, sc := range c.schemas {
		byKind[sc.Kind] = sc
	}
	composed := make(map[string][]string, len(c.schemas))
	for _, sc := range c.schemas {
		composed[sc.Kind] = computeComposedKinds(sc.Kind, byKind)
	}
	c.composedByKind = composed
}

func (c *dataCache) composedKindsFor(kind string) []string {
	kind = strings.TrimSpace(kind)
	if kind == "" {
		return nil
	}
	if c.composedByKind != nil {
		if got, ok := c.composedByKind[kind]; ok {
			return got
		}
		return []string{kind}
	}
	byKind := make(map[string]domain.NounSchema, len(c.schemas))
	for _, sc := range c.schemas {
		byKind[sc.Kind] = sc
	}
	return computeComposedKinds(kind, byKind)
}

func computeComposedKinds(kind string, byKind map[string]domain.NounSchema) []string {
	seen := map[string]bool{kind: true}
	out := []string{kind}
	for i := 0; i < len(out); i++ {
		sc, ok := byKind[out[i]]
		if !ok {
			continue
		}
		for _, also := range sc.Also {
			also = strings.TrimSpace(also)
			if also == "" || seen[also] {
				continue
			}
			seen[also] = true
			out = append(out, also)
		}
	}
	return out
}

// composedKinds walks kind and its NounSchema.Also graph in specificity order
// (own noun first, then composed nouns breadth-first, cycle-safe).
func (u *uiState) composedKinds(kind string) []string {
	return u.cache.composedKindsFor(kind)
}

// nounComposes reports whether recKind is or composes targetKind via NounSchema.Also.
func (u *uiState) nounComposes(recKind, targetKind string) bool {
	if recKind == "" || targetKind == "" {
		return false
	}
	return slices.Contains(u.composedKinds(recKind), targetKind)
}

func (u *uiState) minorModesForFacts(f domain.Facts) []string {
	modes := u.listOf("mode")
	var minors []string
	seen := map[string]bool{}
	add := func(id string) {
		if id != "" && !seen[id] {
			seen[id] = true
			minors = append(minors, id)
		}
	}
	if f.HasFocus && f.FocusedKind != "" {
		for _, kind := range u.composedKinds(f.FocusedKind) {
			for _, m := range modes {
				if !m.BoolProp("enabled") {
					continue
				}
				if strings.TrimSpace(m.StringProp("targetKind")) != kind {
					continue
				}
				if whenExpr := strings.TrimSpace(m.StringProp("when")); whenExpr != "" && !keymap.EvalWhen(whenExpr, f) {
					continue
				}
				add(m.ID)
			}
		}
	}
	pageModesOn := u.settingBool(store.PageMinorModesSetting, true)
	var traitMinors []string
	for _, m := range modes {
		if !m.BoolProp("enabled") {
			continue
		}
		if keymap.IsPageMinorMode(m.ID) {
			if !pageModesOn || f.LiveAttach || f.OverlayOpen || (f.MajorMode != "" && f.MajorMode != "normal") {
				continue
			}
			if owner, ok := keymap.PageMinorModeOwner(m.ID); ok && keymap.IsSubPageMinorMode(m.ID) && u.isPageMinorModeDisabled("minor.page."+owner) {
				continue
			}
		}
		if keymap.IsTraitMinorMode(m.ID) {
			if f.LiveAttach || f.OverlayOpen {
				continue
			}
		}
		if strings.TrimSpace(m.StringProp("targetKind")) != "" {
			continue
		}
		whenExpr := strings.TrimSpace(m.StringProp("when"))
		if whenExpr == "" || !keymap.EvalWhen(whenExpr, f) {
			continue
		}
		if keymap.IsTraitMinorMode(m.ID) {
			traitMinors = append(traitMinors, m.ID)
			continue
		}
		add(m.ID)
	}
	for _, id := range traitMinors {
		add(id)
	}
	return minors
}
