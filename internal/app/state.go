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
	"bright/internal/store"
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
	overlayReader   overlayKind = "reader"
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
	stored         *store.Mirror
	from           listInputs       // what the lists were made with, besides the records
	listed         map[string]int64 // the load that last made the list of a noun, "" for all
	keys           []domain.Record  // what the keymap has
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
	codeFiles      []domain.Record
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
	overlayUnder      overlayKind // preserved hosted modal underneath palette/actions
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
func (c *dataCache) codeFileList() []domain.Record      { return c.codeFiles }
func (c *dataCache) viewList() []domain.Record          { return c.views }
func (c *dataCache) promptList() []domain.Record        { return c.prompts }
func (c *dataCache) scopeList() []domain.Record         { return c.scopes }
func (c *dataCache) checklistList() []domain.Record     { return c.checklists }
func (c *dataCache) checklistItemList() []domain.Record { return c.checklistItems }
func (c *dataCache) taskList() []domain.Record          { return c.tasks }
func (c *dataCache) taskTreeList() []domain.Record      { return c.taskTree }
func (c *dataCache) schemaList() []domain.NounSchema    { return c.schemas }
func (c *dataCache) currentPalette() render.Palette     { return c.palette }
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

// storedList is every record of a noun that is not archived, whatever the search and the project are.
func (c *dataCache) storedList(kind string) []domain.Record {
	if c.stored == nil {
		return nil
	}
	return c.stored.List(domain.Query{Kind: kind})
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
func (u *uiState) activeProject() string           { return u.activeProjectFilter }
func (u *uiState) onPage(id pageID) bool           { return u.page == id }
func (u *uiState) currentPage() pageID             { return u.page }
func (u *uiState) typing() bool                    { return u.majorMode == "insert" }
func (u *uiState) cachedProjects() []domain.Record { return u.cache.projectList() }
func (u *uiState) cachedTasks() []domain.Record    { return u.cache.taskList() }
func (u *uiState) cachedTaskTree() []domain.Record { return u.cache.taskTreeList() }
func (u *uiState) currentVimCount() int            { return u.vimCount }

// openCommandList shows the palette or the actions list. A hosted modal it was opened from
// stays underneath, and comes back when the list closes.
func (u *uiState) openCommandList(kind overlayKind) {
	switch {
	case isPreservedModal(u.overlay):
		u.overlayUnder = u.overlay
	case u.overlay != overlayPalette && u.overlay != overlayActions:
		u.overlayUnder = overlayNone
	}
	u.overlay = kind
	u.overlayBuf.Clear()
	u.overlayIdx = 0
	u.overlayInsert = true
}

// focusModal is the modal whose record has the focus, also while a command list is over it.
func (u *uiState) focusModal() (overlayKind, bool) {
	kind := u.overlay
	if kind == overlayPalette || kind == overlayActions {
		kind = u.overlayUnder
	}
	return kind, kind == overlayTasks || kind == overlayToday || kind == overlaySummary
}
func (u *uiState) takeOverlayUnder() overlayKind {
	k := u.overlayUnder
	u.overlayUnder = overlayNone
	return k
}
func (u *uiState) cachedContexts() []domain.Record    { return u.cache.contextList() }
func (u *uiState) cachedDirs() []domain.Record        { return u.cache.dirList() }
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
func (u *uiState) setOverlayInsert(on bool)        { u.overlayInsert = on }
func (u *uiState) isPasting() bool                 { return u.pasting }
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
	u.overlay = overlayNone
	u.overlayUnder = overlayNone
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
func (u *uiState) isSearchEditing() bool             { return u.searchEditing }
func (c *dataCache) laneRecords() []domain.Record    { return c.lanes }
func (c *dataCache) pullRecords() []domain.Record    { return c.prs }
func (c *dataCache) profileRecords() []domain.Record { return c.profiles }
func (c *dataCache) tagRecords() []domain.Record     { return c.tags }
func (c *dataCache) invalidateEpoch()                { c.epoch = -1 }
func (u *uiState) isWinPrefixPending() bool          { return u.winPrefixPending }
func (u *uiState) cachedLanes() []domain.Record      { return u.cache.laneRecords() }
func (u *uiState) cachedPulls() []domain.Record      { return u.cache.pullRecords() }
func (u *uiState) cachedProfiles() []domain.Record   { return u.cache.profileRecords() }
func (u *uiState) cachedTags() []domain.Record       { return u.cache.tagRecords() }
func (u *uiState) setActiveTagFilter(tag string, invalidate bool) {
	u.activeTagFilter = tag
	if invalidate {
		u.cache.invalidateEpoch()
	}
}
func (u *uiState) resetOverlayScroll() { u.overlayScroll = 0 }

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

func (a *App) modalCapturesFocus() bool {
	_, ok := a.ui.focusModal()
	return ok
}

func (a *App) focusedRecord() (domain.Record, bool) {
	if a.sideTabs.hasKeys() && !a.modalCapturesFocus() {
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
	if a.sideTabs.hasKeys() && !a.modalCapturesFocus() {
		rec, hasFocus = a.sideTabRecord()
	}
	dot, focused := a.ui.dots.Focused()
	f := domain.Facts{
		DotFocused: focused, DotCount: a.ui.dots.Count(), DotKind: dot.Kind, DotID: dot.Ref.ID,
		Page:         string(a.ui.page),
		MajorMode:    a.inputMode(),
		FocusedKind:  rec.Kind,
		FocusedID:    rec.ID,
		FocusedProps: nonEmptyProps(rec, hasFocus),
		HasFocus:     hasFocus,
		OverlayOpen:  a.ui.overlay != overlayNone,
		OverlayKind:  string(a.ui.overlay),
		LiveAttach:   a.ui.majorMode == "terminal",
		Filtering:    a.searchBox().Text != "" || a.ui.searchEditing,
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
	if len(here.Guards) > 0 && !f.OverlayOpen {
		if f.Extra == nil {
			f.Extra = map[string]string{}
		}
		maps.Copy(f.Extra, here.Guards)
	}
	if a.sideTabsFocused() {
		// The list has only its own mode. The modes of the record of a row are in its actions (;).
		f.Page, f.Extra = sideTabsPage, a.sideTabsFacts()
		list := f
		list.HasFocus, list.FocusedKind, list.FocusedID = false, "", ""
		list.FocusedProps = nil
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
		if a.finding() {
			f.Extra["finding"] = "true"
		}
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

// minorModesOf returns the minor modes rec would have if it had the focus.
func (a *App) minorModesOf(rec domain.Record) []string {
	return a.minorModesForFacts(domain.Facts{
		Page:         string(a.ui.page),
		MajorMode:    a.inputMode(),
		FocusedKind:  rec.Kind,
		FocusedID:    rec.ID,
		FocusedProps: nonEmptyProps(rec, true),
		HasFocus:     true,
		OverlayOpen:  a.ui.overlay != overlayNone,
		OverlayKind:  string(a.ui.overlay),
		LiveAttach:   a.ui.majorMode == "terminal",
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

// composedKinds walks kind and its NounSchema.Also graph in specificity order
// (own noun first, then composed nouns breadth-first, cycle-safe).
func (a *App) composedKinds(kind string) []string {
	kind = strings.TrimSpace(kind)
	if kind == "" {
		return nil
	}
	schemas := a.nounSchemas()
	byKind := make(map[string]domain.NounSchema, len(schemas))
	for _, sc := range schemas {
		byKind[sc.Kind] = sc
	}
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

// nounComposes reports whether recKind is or composes targetKind via NounSchema.Also.
func (a *App) nounComposes(recKind, targetKind string) bool {
	if recKind == "" || targetKind == "" {
		return false
	}
	return slices.Contains(a.composedKinds(recKind), targetKind)
}

func (a *App) minorModesForFacts(f domain.Facts) []string {
	modes := a.ui.cache.modes
	var minors []string
	seen := map[string]bool{}
	add := func(id string) {
		if id != "" && !seen[id] {
			seen[id] = true
			minors = append(minors, id)
		}
	}
	if f.HasFocus && f.FocusedKind != "" {
		for _, kind := range a.composedKinds(f.FocusedKind) {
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
	for _, m := range modes {
		if !m.BoolProp("enabled") {
			continue
		}
		if strings.TrimSpace(m.StringProp("targetKind")) != "" {
			continue
		}
		whenExpr := strings.TrimSpace(m.StringProp("when"))
		if whenExpr == "" || !keymap.EvalWhen(whenExpr, f) {
			continue
		}
		add(m.ID)
	}
	return minors
}
