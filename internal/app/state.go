package app

import (
	"maps"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/page"
	"bright/internal/page/list"
	"bright/internal/render"
	"bright/internal/textedit"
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
	overlayNone     overlayKind = ""
	overlayPalette  overlayKind = "palette"
	overlayActions  overlayKind = "actions"
	overlayHelp     overlayKind = "help"
	overlayInput    overlayKind = "input"
	overlayPicker   overlayKind = "picker"
	overlayForm     overlayKind = "form"
	overlayConfirm  overlayKind = "confirm"
	overlayCard     overlayKind = "card"
	overlaySummary  overlayKind = "summary"
	overlayToday    overlayKind = "today"
	overlayAbout    overlayKind = "about"
	overlayTasks    overlayKind = "tasks"
	overlayFiles    overlayKind = "files"
	overlayCopyMode overlayKind = "copy_mode"
	overlayMessages overlayKind = "messages"
)

type navEntry struct {
	page         pageID
	ref          domain.Ref
	idx          int
	showRef      domain.Ref
	customPageID string
}

type dataCache struct {
	dotRecords     map[domain.Ref]domain.Record
	dotRels        []domain.Relation
	dotLoadErr     string
	epoch          int64
	labels         map[domain.Ref]string
	schemas        []domain.NounSchema
	counts         map[string]int
	lanes          []domain.Record
	projects       []domain.Record
	projectSet     map[string]map[domain.Ref]bool
	itemProjs      map[domain.Ref][]domain.Record
	worktrees      []domain.Record
	savedPanes     []domain.Record
	taskTree       []domain.Record
	tracks         map[domain.Ref][]string
	tasks          []domain.Record
	turns          []domain.Record // copies for the pages that show a conversation
	storedTurns    []domain.Record // the same turns as they are stored
	pipelines      []domain.Record
	steps          []domain.Record
	pipeSteps      pipeStepCache
	runs           []domain.Record
	prs            []domain.Record
	slackMsgs      []domain.Record
	videos         []domain.Record
	links          []domain.Record
	documents      []domain.Record
	contexts       []domain.Record
	dirs           []domain.Record
	files          []domain.Record
	snippets       []domain.Record
	questions      []domain.Record
	decisions      []domain.Record
	profiles       []domain.Record
	schedules      []domain.Record
	pomodoros      []domain.Record
	services       []domain.Record
	summaryReports []domain.Record
	modes          []domain.Record
	bindings       []domain.Record
	themes         []domain.Record
	settings       []domain.Record
	harnesses      []domain.Record
	tags           []domain.Record
	views          []domain.Record
	prompts        []domain.Record
	scopes         []domain.Record
	checklists     []domain.Record
	checklistItems []domain.Record
	mainSearch     listSearch
	projectFilter  string
	themeProjectID string
	palette        render.Palette
}

// uiState holds all private mutable UI state owned exclusively by App's event loop.
// Zero exported fields.
type uiState struct {
	dots                *DotStrip
	page                pageID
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
	termInputBuf        map[string][]rune

	// Navigation and live terminal attachment
	navHistory       []navEntry
	navHistPos       int
	feedExpanded     map[string]bool
	activeTermPaneID string // explicit pane ID when attached from Feed/modal PTY view
	pasting          bool
	overlayDrafts    map[string]string

	// Per-frame overlay occlusion tracking
	overlayRect render.Rect

	// Terminal layout
	muxLayout string // grid, columns, stack, focus

	scrolls map[string]int

	// Single reusable overlay
	overlay           overlayKind
	overlayBuf        *textedit.Buffer
	overlayIdx        int
	overlayScroll     int
	overlayScrollKind overlayKind
	overlayInsert     bool

	// Cached snapshot data reloaded when store epoch advances
	cache       dataCache
	vtScratch   []byte
	lastFrameUs int64
	frameCount  uint64
}

func newUIState() *uiState {
	return &uiState{
		dots:          NewDotStrip(),
		page:          pageFocus,
		majorMode:     "normal",
		inspectorOpen: true,
		feedExpanded:  map[string]bool{},
		termInputBuf:  map[string][]rune{},
		scrolls:       map[string]int{},
		searchBuf:     textedit.New(""),
		overlayBuf:    textedit.New(""),
		overlayDrafts: map[string]string{},
		muxLayout:     "grid",
		cache: dataCache{
			epoch:   -1,
			palette: render.DefaultPalette(),
			counts:  map[string]int{},
		},
	}
}

func (c *dataCache) projectList() []domain.Record       { return c.projects }
func (c *dataCache) contextList() []domain.Record       { return c.contexts }
func (c *dataCache) dirList() []domain.Record           { return c.dirs }
func (c *dataCache) fileList() []domain.Record          { return c.files }
func (c *dataCache) viewList() []domain.Record          { return c.views }
func (c *dataCache) promptList() []domain.Record        { return c.prompts }
func (c *dataCache) scopeList() []domain.Record         { return c.scopes }
func (c *dataCache) checklistList() []domain.Record     { return c.checklists }
func (c *dataCache) checklistItemList() []domain.Record { return c.checklistItems }
func (c *dataCache) schemaList() []domain.NounSchema    { return c.schemas }
func (c *dataCache) currentPalette() render.Palette     { return c.palette }
func (c *dataCache) loadProjectIndex(idx *projectIndex, version int64, tasks *taskIndex) {
	idx.load(version, c.projects, c.dotRecords, c.dotRels, tasks)
}
func (c *dataCache) setViews(v []domain.Record)   { c.views = v }
func (c *dataCache) setPrompts(p []domain.Record) { c.prompts = p }
func (c *dataCache) setScopes(s []domain.Record)  { c.scopes = s }
func (c *dataCache) setChecklists(lists, items []domain.Record) {
	c.checklists = lists
	c.checklistItems = items
}
func (c *dataCache) setProjectExtras(contexts, dirs []domain.Record) {
	c.contexts = contexts
	c.dirs = dirs
}
func (c *dataCache) setFiles(files []domain.Record) { c.files = files }
func (c *dataCache) projectMembers(id string) map[domain.Ref]bool {
	return c.projectSet[id]
}

// settingValue is like settingString, but an empty value is a choice of the user.
func (c *dataCache) settingValue(id, missing string) string {
	for _, s := range c.settings {
		if s.ID == id {
			return strings.TrimSpace(s.StringProp("value"))
		}
	}
	return missing
}

func (c *dataCache) setting(id string) (domain.Record, bool) {
	i := slices.IndexFunc(c.settings, func(rec domain.Record) bool { return rec.ID == id })
	if i < 0 {
		return domain.Record{}, false
	}
	return c.settings[i], true
}

func (c *dataCache) theme(id string) (domain.Record, bool) {
	i := slices.IndexFunc(c.themes, func(rec domain.Record) bool { return rec.ID == id })
	if i < 0 {
		return domain.Record{}, false
	}
	return c.themes[i], true
}

func (c *dataCache) loadedEpoch() int64 { return c.epoch }

func (c *dataCache) records(kind string, keep func(domain.Record) bool) []domain.Record {
	var out []domain.Record
	for ref, rec := range c.dotRecords {
		if ref.Kind == kind && keep(rec) {
			out = append(out, rec)
		}
	}
	return out
}

func (c *dataCache) settingString(id, fallback string) string {
	for _, s := range c.settings {
		if s.ID == id {
			if v := strings.TrimSpace(s.StringProp("value")); v != "" {
				return v
			}
		}
	}
	return fallback
}
func (c *dataCache) filterByProject(projFilter string, match func(domain.Record) bool) {
	if projFilter == "" {
		return
	}
	members := c.projectSet[projFilter]
	keep := func(list []domain.Record) []domain.Record {
		if len(members) == 0 && match == nil {
			return nil
		}
		out := make([]domain.Record, 0, len(list))
		for _, r := range list {
			if members[r.Ref()] || (match != nil && match(r)) {
				out = append(out, r)
			}
		}
		return out
	}
	c.tasks = keep(c.tasks)
	c.turns, c.storedTurns = keep(c.turns), keep(c.storedTurns)
	c.prs = keep(c.prs)
	c.slackMsgs = keep(c.slackMsgs)
	c.videos = keep(c.videos)
	c.links = keep(c.links)
	c.documents = keep(c.documents)
	c.contexts = keep(c.contexts)
	c.dirs = keep(c.dirs)
	c.files = keep(c.files)
	c.snippets = keep(c.snippets)
	c.questions = keep(c.questions)
	c.decisions = keep(c.decisions)
	c.lanes = keep(c.lanes)
	c.services = keep(c.services)
	c.summaryReports = keep(c.summaryReports)
	c.savedPanes = keep(c.savedPanes)
	c.runs = keep(c.runs)
	c.worktrees = keep(c.worktrees)
	c.checklists = keep(c.checklists)
	keptLists := make(map[string]bool, len(c.checklists))
	for _, cl := range c.checklists {
		keptLists[cl.ID] = true
	}
	filteredItems := make([]domain.Record, 0, len(c.checklistItems))
	for _, it := range c.checklistItems {
		if keptLists[it.StringProp("checklistId")] || members[it.Ref()] || (match != nil && match(it)) {
			filteredItems = append(filteredItems, it)
		}
	}
	c.checklistItems = filteredItems
}

func (u *uiState) activeProject() string              { return u.activeProjectFilter }
func (u *uiState) onPage(id pageID) bool              { return u.page == id }
func (u *uiState) currentPage() pageID                { return u.page }
func (u *uiState) typing() bool                       { return u.majorMode == "insert" }
func (u *uiState) cachedProjects() []domain.Record    { return u.cache.projectList() }
func (u *uiState) cachedContexts() []domain.Record    { return u.cache.contextList() }
func (u *uiState) cachedDirs() []domain.Record        { return u.cache.dirList() }
func (u *uiState) cachedSchemas() []domain.NounSchema { return u.cache.schemaList() }
func (u *uiState) currentPalette() render.Palette     { return u.cache.currentPalette() }
func (u *uiState) loadProjectIndex(idx *projectIndex, version int64, tasks *taskIndex) {
	u.cache.loadProjectIndex(idx, version, tasks)
}
func (u *uiState) projectMembers(id string) map[domain.Ref]bool {
	return u.cache.projectMembers(id)
}
func (u *uiState) settingString(id, fallback string) string {
	return u.cache.settingString(id, fallback)
}
func (u *uiState) settingValue(id, missing string) string  { return u.cache.settingValue(id, missing) }
func (u *uiState) setting(id string) (domain.Record, bool) { return u.cache.setting(id) }
func (u *uiState) setWinPrefix()                           { u.winPrefixPending = true }
func (u *uiState) theme(id string) (domain.Record, bool)   { return u.cache.theme(id) }
func (u *uiState) cacheEpoch() int64                       { return u.cache.loadedEpoch() }
func (u *uiState) cachedRecords(kind string, keep func(domain.Record) bool) []domain.Record {
	return u.cache.records(kind, keep)
}
func (u *uiState) attachedTerminal() (string, bool) {
	return u.activeTermPaneID, u.majorMode == "terminal"
}
func (u *uiState) detachTerminal() {
	u.majorMode = "normal"
	u.activeTermPaneID = ""
	u.leaderPending = false
}

func (u *uiState) hasOverlay() bool                { return u.overlay != overlayNone }
func (u *uiState) currentOverlay() overlayKind     { return u.overlay }
func (u *uiState) currentOverlayRect() render.Rect { return u.overlayRect }
func (u *uiState) clearOverlay() {
	u.overlay = overlayNone
	u.overlayInsert = false
	u.overlayScroll = 0
}
func (u *uiState) exitTransientModes() {
	u.detachTerminal()
	u.searchEditing = false
	if u.majorMode == "insert" {
		u.majorMode = "normal"
	}
}
func (u *uiState) isSearchEditing() bool          { return u.searchEditing }
func (c *dataCache) laneRecords() []domain.Record { return c.lanes }
func (c *dataCache) pullRecords() []domain.Record { return c.prs }
func (u *uiState) isWinPrefixPending() bool       { return u.winPrefixPending }
func (u *uiState) cachedLanes() []domain.Record   { return u.cache.laneRecords() }
func (u *uiState) cachedPulls() []domain.Record   { return u.cache.pullRecords() }
func (u *uiState) resetOverlayScroll()            { u.overlayScroll = 0 }

func (u *uiState) settleOverlayScroll(cur, n, visible, scrolloff int) (top, bottom int) {
	if u.overlay != u.overlayScrollKind {
		u.overlayScroll = 0
		u.overlayScrollKind = u.overlay
	}
	if n <= 0 {
		u.overlayScroll = 0
		return 0, 0
	}
	vis := max(1, visible)
	top = list.ClampTop(u.overlayScroll, cur, n, vis, scrolloff)
	u.overlayScroll = top
	return top, min(n-1, top+vis-1)
}

func (a *App) activeProjectID() string {
	if p := strings.TrimSpace(a.ui.activeProject()); p != "" {
		return p
	}
	return strings.TrimSpace(a.ui.settingString("project.active", ""))
}

func (a *App) cachedProjects() []domain.Record { return a.ui.cachedProjects() }

// activeSearchBuf is the search text of a page that does not keep its own: see searchBox.
func (a *App) activeSearchBuf() *textedit.Buffer {
	switch a.ui.page {
	case pagePrototypes:
		return a.prototypes.searchBuffer()
	default:
		return a.ui.searchBuf
	}
}

// leaveDots takes the focus off the linked dots, and is false when it was not there.
func (u *uiState) leaveDots() bool {
	had := u.dots.HasFocus()
	u.dots.ClearFocus()
	return had
}

func (a *App) focusedRecord() (domain.Record, bool) {
	if a.sideTabs.hasKeys() && !a.tasksModalOpen() {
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

// focusFacts are those of the page, or of the Tasks window over it.
func (a *App) focusFacts() page.Facts {
	if a.tasksModalOpen() {
		f, _ := a.modalFacts(overlayTasks)
		return f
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
	} else if at, size, ok := a.pageCaret(); ok && (facts.MajorMode == "insert" || a.dialogOpen()) {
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
	if a.sideTabs.hasKeys() && !a.tasksModalOpen() {
		rec, hasFocus = a.sideTabRecord()
	}
	dot, focused := a.ui.dots.Focused()
	f := domain.Facts{
		DotFocused: focused, DotCount: a.ui.dots.Count(), DotKind: dot.Kind, DotID: dot.Ref.ID,
		Page:        string(a.ui.page),
		MajorMode:   a.inputMode(),
		FocusedKind: rec.Kind,
		FocusedID:   rec.ID,
		HasFocus:    hasFocus,
		OverlayOpen: a.ui.overlay != overlayNone,
		OverlayKind: string(a.ui.overlay),
		LiveAttach:  a.ui.majorMode == "terminal",
		Filtering:   a.searchBox().Text != "" || a.ui.searchEditing,
	}
	if _, _, at := a.tabRow(); at >= 0 {
		f.Extra = map[string]string{"workTab": "true"}
	}
	if on, ok := a.hostedFacts(); ok && on.Extra["file"] != "" {
		f.Extra = maps.Clone(f.Extra)
		if f.Extra == nil {
			f.Extra = map[string]string{}
		}
		f.Extra["changedFile"] = "true"
	}
	f.Extra = a.withPlace(f.Extra, rec, here.Places)
	if a.sideTabsFocused() {
		// The list has only its own mode. The modes of the record of a row are in its actions (;).
		f.Page, f.Extra = sideTabsPage, a.sideTabsFacts()
		list := f
		list.HasFocus, list.FocusedKind, list.FocusedID = false, "", ""
		f.MinorModes = a.minorModesForFacts(list)
		return f
	}
	if !f.OverlayOpen && !f.Filtering {
		// no filter is open
	} else if _, on := a.filterKind(); on {
		if f.Extra == nil {
			f.Extra = map[string]string{}
		}
		f.Extra["filterByMode"] = "true"
	}
	f.MinorModes = a.minorModesForFacts(f)
	return f
}

func clampIdx(idx, n int) int {
	if n <= 0 {
		return 0
	}
	if idx < 0 {
		return 0
	}
	if idx >= n {
		return n - 1
	}
	return idx
}

func (a *App) minorModes(kind string, hasFocus bool) []string {
	return a.minorModesForFacts(domain.Facts{
		Page:        string(a.ui.page),
		MajorMode:   a.inputMode(),
		FocusedKind: kind,
		HasFocus:    hasFocus,
		OverlayOpen: a.ui.overlay != overlayNone,
		OverlayKind: string(a.ui.overlay),
		LiveAttach:  a.ui.majorMode == "terminal",
	})
}

func (a *App) minorModesForFacts(f domain.Facts) []string {
	var minors []string
	for _, m := range a.ui.cache.modes {
		if !m.BoolProp("enabled") {
			continue
		}
		targetKind := strings.TrimSpace(m.StringProp("targetKind"))
		whenExpr := strings.TrimSpace(m.StringProp("when"))
		if targetKind != "" {
			if !f.HasFocus || f.FocusedKind != targetKind {
				continue
			}
		} else if whenExpr == "" {
			continue
		}
		if whenExpr != "" && !keymap.EvalWhen(whenExpr, f) {
			continue
		}
		minors = append(minors, m.ID)
	}
	return minors
}
