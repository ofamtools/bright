package app

import (
	"context"
	"slices"
	"sort"
	"strings"

	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/mux"
	"bright/internal/page/list"
	"bright/internal/page/questions"
	"bright/internal/render"
	"bright/internal/textedit"
	"bright/internal/vt"
)

type pageID string

const (
	pageFocus     pageID = "focus"
	pageFeed      pageID = "feed"
	pageAgents    pageID = "agents"
	pageTasks     pageID = "tasks"
	pagePipelines pageID = "pipelines"
	pageData      pageID = "data"
	pageConfig    pageID = "config"
	pageQuestions pageID = "questions"
	pageToday     pageID = "today"
	pageSchedules pageID = "schedules"
	pageShow      pageID = "show"
	pageCustom    pageID = "custom_page"
	pageDiff      pageID = "diff"
	pageFiles     pageID = "files"
	pageReplay    pageID = "replay"
	pageActivity  pageID = "activity"
	pagePrompts   pageID = "prompts"
)

var pageOrder = []struct {
	id    pageID
	num   string
	label string
}{
	{pageFocus, "1", "Focus"},
	{pageFeed, "2", "Feed"},
	{pageAgents, "3", "Agents"},
	{pageTasks, "4", "Tasks"},
	{pagePipelines, "5", "Pipelines"},
	{pageData, "6", "Data"},
	{pageConfig, "7", "Config"},
	{pageQuestions, "8", "Questions"},
	{pagePrototypes, "9", "Prototypes"},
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
	turns          []domain.Record
	pipelines      []domain.Record
	steps          []domain.Record
	runs           []domain.Record
	prs            []domain.Record
	slackMsgs      []domain.Record
	videos         []domain.Record
	links          []domain.Record
	documents      []domain.Record
	contexts       []domain.Record
	dirs           []domain.Record
	snippets       []domain.Record
	questions      []domain.Record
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
	mainSearch     string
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
	overlayRect     render.Rect
	modalFilterMode filterMode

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

func (c *dataCache) projectList() []domain.Record    { return c.projects }
func (c *dataCache) contextList() []domain.Record    { return c.contexts }
func (c *dataCache) dirList() []domain.Record        { return c.dirs }
func (c *dataCache) viewList() []domain.Record       { return c.views }
func (c *dataCache) promptList() []domain.Record     { return c.prompts }
func (c *dataCache) scopeList() []domain.Record      { return c.scopes }
func (c *dataCache) schemaList() []domain.NounSchema { return c.schemas }
func (c *dataCache) setViews(v []domain.Record)      { c.views = v }
func (c *dataCache) setPrompts(p []domain.Record)    { c.prompts = p }
func (c *dataCache) setScopes(s []domain.Record)     { c.scopes = s }
func (c *dataCache) setProjectExtras(contexts, dirs []domain.Record) {
	c.contexts = contexts
	c.dirs = dirs
}
func (c *dataCache) projectMembers(id string) map[domain.Ref]bool {
	return c.projectSet[id]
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
func (c *dataCache) filterByProject(projFilter string) {
	if projFilter == "" {
		return
	}
	members := c.projectSet[projFilter]
	keep := func(list []domain.Record) []domain.Record {
		if len(members) == 0 {
			return nil
		}
		out := make([]domain.Record, 0, len(list))
		for _, r := range list {
			if members[r.Ref()] {
				out = append(out, r)
			}
		}
		return out
	}
	c.tasks = keep(c.tasks)
	c.turns = keep(c.turns)
	c.prs = keep(c.prs)
	c.slackMsgs = keep(c.slackMsgs)
	c.videos = keep(c.videos)
	c.links = keep(c.links)
	c.documents = keep(c.documents)
	c.contexts = keep(c.contexts)
	c.dirs = keep(c.dirs)
	c.snippets = keep(c.snippets)
	c.questions = keep(c.questions)
	c.lanes = keep(c.lanes)
	c.services = keep(c.services)
	c.summaryReports = keep(c.summaryReports)
	c.savedPanes = keep(c.savedPanes)
	c.runs = keep(c.runs)
	c.worktrees = keep(c.worktrees)
}

func (u *uiState) activeProject() string              { return u.activeProjectFilter }
func (u *uiState) onPage(id pageID) bool              { return u.page == id }
func (u *uiState) currentPage() pageID                { return u.page }
func (u *uiState) cachedProjects() []domain.Record    { return u.cache.projectList() }
func (u *uiState) cachedContexts() []domain.Record    { return u.cache.contextList() }
func (u *uiState) cachedDirs() []domain.Record        { return u.cache.dirList() }
func (u *uiState) cachedSchemas() []domain.NounSchema { return u.cache.schemaList() }
func (u *uiState) projectMembers(id string) map[domain.Ref]bool {
	return u.cache.projectMembers(id)
}
func (u *uiState) settingString(id, fallback string) string {
	return u.cache.settingString(id, fallback)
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
func (u *uiState) isSearchEditing() bool    { return u.searchEditing }
func (u *uiState) isWinPrefixPending() bool { return u.winPrefixPending }
func (u *uiState) resetOverlayScroll()      { u.overlayScroll = 0 }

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

func sortBindings(rows []domain.Record) {
	sort.SliceStable(rows, func(i, j int) bool {
		mi, mj := strings.ToLower(rows[i].StringProp("mode")), strings.ToLower(rows[j].StringProp("mode"))
		if mi != mj {
			return mi < mj
		}
		ki, kj := strings.ToLower(rows[i].StringProp("key")), strings.ToLower(rows[j].StringProp("key"))
		if ki != kj {
			return ki < kj
		}
		return rows[i].ID < rows[j].ID
	})
}

func (a *App) refreshCacheIfNeeded() {
	ep := a.store.Epoch()
	searchQ := a.ui.searchBuf.String()
	projFilter := a.ui.activeProjectFilter
	themeProjID := projFilter
	if a.ui.page == pageShow {
		if ref := a.showRef(); ref.Kind == "project" {
			themeProjID = ref.ID
		}
	}
	if a.ui.cache.epoch == ep && a.ui.cache.mainSearch == searchQ &&
		a.ui.cache.projectFilter == projFilter && a.ui.cache.themeProjectID == themeProjID {
		return
	}
	ctx := context.Background()
	c := &a.ui.cache
	if c.epoch != ep || c.dotRecords == nil {
		// The neighborhood can include any noun and is independent of page filters.
		records, err := a.store.List(ctx, domain.Query{})
		c.dotRecords = make(map[domain.Ref]domain.Record, len(records))
		for _, rec := range records {
			c.dotRecords[rec.Ref()] = rec
		}
		c.dotRels = nil
		c.dotLoadErr = ""
		if err == nil {
			c.dotRels, err = a.store.AllRelations(ctx)
		}
		if err != nil {
			c.dotLoadErr = err.Error()
		}
	}
	a.taskIndex.load(c.dotRels)
	c.epoch = ep
	c.labels = make(map[domain.Ref]string)
	c.mainSearch = searchQ
	c.projectFilter = projFilter
	c.themeProjectID = themeProjID

	tagFilter := a.ui.activeTagFilter
	c.settings, _ = a.store.List(ctx, domain.Query{Kind: "setting", SortBy: "id"})
	showArchived := a.settingBool("ui.show_archived", false)

	c.schemas, _ = a.store.NounSchemas(ctx)
	c.counts, _ = a.store.CountByKindOptions(ctx, showArchived)
	c.projects, _ = a.store.List(ctx, domain.Query{Kind: "project", SortBy: "title", IncludeArchived: showArchived})
	projByID := make(map[string]domain.Record, len(c.projects))
	for _, p := range c.projects {
		projByID[p.ID] = p
	}
	c.projectSet = map[string]map[domain.Ref]bool{}
	c.itemProjs = map[domain.Ref][]domain.Record{}
	for _, rel := range c.dotRels {
		if rel.Edge != "in_project" && rel.Edge != "projectId" {
			continue
		}
		var pid string
		var item domain.Ref
		switch {
		case rel.To.Kind == "project":
			pid, item = rel.To.ID, rel.From
		case rel.From.Kind == "project":
			pid, item = rel.From.ID, rel.To
		default:
			continue
		}
		proj, ok := projByID[pid]
		if !ok || item.Kind == "project" {
			continue
		}
		if c.projectSet[pid] == nil {
			c.projectSet[pid] = map[domain.Ref]bool{}
		}
		if !c.projectSet[pid][item] {
			c.projectSet[pid][item] = true
			c.itemProjs[item] = append(c.itemProjs[item], proj)
		}
	}
	for ref := range c.itemProjs {
		sort.SliceStable(c.itemProjs[ref], func(i, j int) bool {
			return strings.ToLower(c.itemProjs[ref][i].Title()) < strings.ToLower(c.itemProjs[ref][j].Title())
		})
	}

	c.tasks, _ = a.store.List(ctx, domain.Query{Kind: "task", Search: searchQ, Tag: tagFilter, IncludeArchived: showArchived})
	c.turns, _ = a.store.List(ctx, domain.Query{Kind: "turn", Search: searchQ, Tag: tagFilter, IncludeArchived: showArchived})
	c.pipelines, _ = a.store.List(ctx, domain.Query{Kind: "pipeline", Search: searchQ, IncludeArchived: showArchived})
	c.steps, _ = a.store.List(ctx, domain.Query{Kind: "step", IncludeArchived: showArchived})
	c.runs, _ = a.store.List(ctx, domain.Query{Kind: "run", IncludeArchived: showArchived})
	c.prs, _ = a.store.List(ctx, domain.Query{Kind: "pr", Tag: tagFilter, IncludeArchived: showArchived})
	c.slackMsgs, _ = a.store.List(ctx, domain.Query{Kind: "slack_message", Tag: tagFilter, IncludeArchived: showArchived})
	c.videos, _ = a.store.List(ctx, domain.Query{Kind: "video", Tag: tagFilter, IncludeArchived: showArchived})
	c.links, _ = a.store.List(ctx, domain.Query{Kind: "link", Tag: tagFilter, IncludeArchived: showArchived})
	c.documents, _ = a.store.List(ctx, domain.Query{Kind: "document", Tag: tagFilter, IncludeArchived: showArchived})
	ctxRecs, _ := a.store.List(ctx, domain.Query{Kind: "context", Tag: tagFilter, IncludeArchived: showArchived})
	dirRecs, _ := a.store.List(ctx, domain.Query{Kind: "dir", Tag: tagFilter, IncludeArchived: showArchived})
	c.setProjectExtras(ctxRecs, dirRecs)
	c.snippets, _ = a.store.List(ctx, domain.Query{Kind: "snippet", Tag: tagFilter, IncludeArchived: showArchived})
	c.questions, _ = a.store.List(ctx, domain.Query{Kind: "question", Tag: tagFilter, IncludeArchived: showArchived})
	c.profiles, _ = a.store.List(ctx, domain.Query{Kind: "profile", SortBy: "id", IncludeArchived: showArchived})
	c.schedules, _ = a.store.List(ctx, domain.Query{Kind: "schedule", SortBy: "id", IncludeArchived: showArchived})
	c.pomodoros, _ = a.store.List(ctx, domain.Query{Kind: "pomodoro", SortBy: "id", IncludeArchived: showArchived})
	c.services, _ = a.store.List(ctx, domain.Query{Kind: "service", IncludeArchived: showArchived})
	c.summaryReports, _ = a.store.List(ctx, domain.Query{Kind: "summary_report", IncludeArchived: showArchived})
	c.modes, _ = a.store.List(ctx, domain.Query{Kind: "mode", SortBy: "id", IncludeArchived: showArchived})
	c.bindings, _ = a.store.List(ctx, domain.Query{Kind: "binding", SortBy: "id", IncludeArchived: showArchived})
	c.themes, _ = a.store.List(ctx, domain.Query{Kind: "theme", SortBy: "id", IncludeArchived: showArchived})
	c.harnesses, _ = a.store.List(ctx, domain.Query{Kind: "harness", SortBy: "id", IncludeArchived: showArchived})
	c.tags, _ = a.store.List(ctx, domain.Query{Kind: "tag", SortBy: "id", IncludeArchived: showArchived})
	viewRecs, _ := a.store.List(ctx, domain.Query{Kind: "view", SortBy: "id", IncludeArchived: showArchived})
	c.setViews(viewRecs)
	promptRecs, _ := a.store.List(ctx, domain.Query{Kind: "prompt", Tag: tagFilter, IncludeArchived: showArchived})
	c.setPrompts(promptRecs)
	scopeRecs, _ := a.store.List(ctx, domain.Query{Kind: "scope", IncludeArchived: showArchived})
	c.setScopes(scopeRecs)

	c.lanes, _ = a.store.List(ctx, domain.Query{Kind: "lane", IncludeArchived: showArchived})
	c.worktrees, _ = a.store.List(ctx, domain.Query{Kind: "worktree", IncludeArchived: showArchived})
	c.savedPanes, _ = a.store.List(ctx, domain.Query{Kind: "pane", IncludeArchived: showArchived})
	c.filterByProject(projFilter)
	c.tracks = map[domain.Ref][]string{}
	for _, group := range [][]domain.Record{c.lanes, c.runs} {
		for _, rec := range group {
			links, _ := a.store.Related(ctx, rec.Ref(), "tracks")
			for _, link := range links {
				ref := link.To
				if ref == rec.Ref() {
					ref = link.From
				}
				if ref.Kind == "task" {
					c.tracks[rec.Ref()] = append(c.tracks[rec.Ref()], ref.ID)
				}
			}
		}
	}
	c.tasks = orderTaskTree(c.tasks)
	c.taskTree = c.tasks
	if searchQ != "" || tagFilter != "" || projFilter != "" || showArchived {
		all, _ := a.store.List(ctx, domain.Query{Kind: "task"})
		c.taskTree = orderTaskTree(all)
	}
	sortBindings(c.bindings)

	a.found.forget()

	// Reload active theme tokens immediately (optionally overridden by active project's themeId),
	// plus reactive Pomodoro background/accent tint!
	themeName := "obsidian"
	for _, s := range c.settings {
		if s.ID == "ui.theme" && s.StringProp("value") != "" {
			themeName = s.StringProp("value")
			break
		}
	}
	if themeProjID != "" && a.settingBool("ui.project_theme", true) {
		if proj, ok := projByID[themeProjID]; ok {
			if pTheme := strings.TrimSpace(proj.StringProp("themeId")); pTheme != "" {
				themeName = pTheme
			}
		}
	}
	pal := render.DefaultPalette()
	for _, th := range c.themes {
		if th.ID == themeName {
			pal = render.PaletteFromRecord(th)
			break
		}
	}
	if pomo, ok := a.activePomodoro(); ok {
		switch pomo.StringProp("state") {
		case "focus":
			if bg := render.Hex(pomo.StringProp("focusBg")); !bg.IsDefault() {
				pal.Bg = bg
			}
			if acc := render.Hex(pomo.StringProp("focusAccent")); !acc.IsDefault() {
				pal.Accent = acc
			}
		case "break":
			if bg := render.Hex(pomo.StringProp("breakBg")); !bg.IsDefault() {
				pal.Bg = bg
			}
			if acc := render.Hex(pomo.StringProp("breakAccent")); !acc.IsDefault() {
				pal.Accent = acc
			}
		case "paused":
			if bg := render.Hex(pomo.StringProp("pausedBg")); !bg.IsDefault() {
				pal.Bg = bg
			}
		}
	}
	c.palette = pal

	// Reload custom bindings from store dynamically!
	a.keymap.Reload(a.catalog, c.bindings)
}

func (a *App) activePomodoro() (domain.Record, bool) {
	for _, p := range a.ui.cache.pomodoros {
		st := p.StringProp("state")
		if st == "focus" || st == "break" || st == "paused" {
			return p, true
		}
	}
	if len(a.ui.cache.pomodoros) > 0 {
		return a.ui.cache.pomodoros[0], true
	}
	return domain.Record{}, false
}

func (a *App) openAgentQuestionCount() int {
	n := 0
	for _, q := range a.ui.cache.questions {
		if questions.CountsAsUnreadDecision(q) {
			n++
		}
	}
	return n
}

func (a *App) settingInt(id string, fallback int) int {
	for _, s := range a.ui.cache.settings {
		if s.ID == id {
			if v, ok := s.Prop("value"); ok && v != nil {
				n := formFieldInt(v)
				if n > 0 || domain.FormatValue(v) == "0" {
					return n
				}
			}
		}
	}
	return fallback
}

func (a *App) settingBool(id string, fallback bool) bool {
	for _, s := range a.ui.cache.settings {
		if s.ID == id {
			if v, ok := s.Prop("value"); ok && v != nil {
				return domain.Truthy(v)
			}
		}
	}
	return fallback
}

// nounStyle resolves a noun's declarative icon, color, and color token name from its
// live NounSchema record so editing a noun's icon/color updates every surface at once.
func (a *App) nounStyle(kind string, pal render.Palette) (string, vt.Color, string) {
	for _, sc := range a.ui.cache.schemas {
		if sc.Kind == kind {
			icon := sc.Icon
			if icon == "" {
				icon = "◆"
			}
			colName := sc.Color
			if colName == "" {
				colName = "cyan"
			}
			return icon, pal.SemanticColor(colName), colName
		}
	}
	return "◆", pal.Cyan, "cyan"
}

func (a *App) defaultHarness() string {
	for _, s := range a.ui.cache.settings {
		if s.ID == "agent.default_harness" {
			if v := strings.TrimSpace(s.StringProp("value")); v != "" {
				return v
			}
		}
	}
	return "claude"
}

func (a *App) activeProfile() domain.Record {
	if profID := a.composer.Profile(); profID != "" {
		for _, p := range a.ui.cache.profiles {
			if p.ID == profID {
				return p
			}
		}
	}
	defH := a.defaultHarness()
	for _, p := range a.ui.cache.profiles {
		if p.StringProp("harness") == defH {
			return p
		}
	}
	if len(a.ui.cache.profiles) > 0 {
		return a.ui.cache.profiles[0]
	}
	return domain.Record{
		ID:   defH + "-default",
		Kind: "profile",
		Props: map[string]any{
			"title":   strings.ToUpper(defH) + " · Default",
			"harness": defH,
			"model":   "default",
			"effort":  "high",
		},
	}
}

func (a *App) taskTitleByID(id string) string {
	if id == "" {
		return ""
	}
	for _, t := range a.ui.cache.tasks {
		if t.ID == id {
			if title := t.StringProp("title"); title != "" {
				return title
			}
			return t.ID
		}
	}
	return id
}

func (a *App) taskBodyByID(id string) string {
	if id == "" {
		return ""
	}
	for _, t := range a.ui.cache.tasks {
		if t.ID == id {
			if body := t.TaskBody(); body != "" {
				return body
			}
			return t.ID
		}
	}
	return id
}

func (a *App) savedPaneByID(id string) (domain.Record, bool) {
	if id == "" {
		return domain.Record{}, false
	}
	for _, p := range a.ui.cache.savedPanes {
		if p.ID == id {
			return p, true
		}
	}
	if rec, ok := a.ui.cache.dotRecords[domain.Ref{Kind: "pane", ID: id}]; ok {
		return rec, true
	}
	return domain.Record{}, false
}

// enrichPaneInfo overlays user-edited store metadata (title, taskId) and linked
// task relations onto a live mux.PaneInfo snapshot so edits via `e` / `A` / `g r`
// immediately appear on Agents, Inspector, and Task Hub.
func (a *App) enrichPaneInfo(p mux.PaneInfo) mux.PaneInfo {
	if saved, ok := a.savedPaneByID(p.ID); ok {
		if title := strings.TrimSpace(saved.StringProp("title")); title != "" {
			p.Title = title
		}
		if _, hasTask := saved.Props["taskId"]; hasTask {
			p.TaskID = saved.StringProp("taskId")
		}
	}
	if p.TaskID == "" {
		if tids := a.linkedTaskIDs(domain.Ref{Kind: "pane", ID: p.ID}); len(tids) > 0 {
			p.TaskID = tids[0]
		}
	}
	return p
}

// inspectorRecord resolves the record currently displayed in the right-hand
// Inspector drawer: either the pinned record (with live pane runtime overlay)
// or the currently focused record when live-following.
func (a *App) inspectorRecord() (domain.Record, bool, bool) {
	if a.ui.inspectorPinned && a.ui.inspectorPinRef.Kind != "" && a.ui.inspectorPinRef.ID != "" {
		if a.ui.inspectorPinRef.Kind == "pane" && a.mux != nil {
			if p, ok := a.mux.Get(a.ui.inspectorPinRef.ID); ok {
				return a.livePaneRecord(p), true, true
			}
		}
		if a.store != nil {
			if rec, err := a.store.Get(context.Background(), a.ui.inspectorPinRef); err == nil {
				return rec, true, true
			}
		}
		return domain.Record{}, false, true
	}
	rec, ok := a.focusedRecord()
	return rec, ok, false
}

// livePaneRecord merges a live mux.PaneInfo with its stored pane record so
// Inspector, forms, Focus, and Feed see both user-edited props and live runtime state.
func (a *App) livePaneRecord(p mux.PaneInfo) domain.Record {
	p = a.enrichPaneInfo(p)
	live := paneToRecord(p)
	saved, ok := a.savedPaneByID(p.ID)
	if !ok {
		return live
	}
	merged := saved.Clone()
	if merged.Props == nil {
		merged.Props = map[string]any{}
	}
	for _, k := range []string{"runStatus", "alive", "cols", "rows"} {
		merged.Props[k] = live.Props[k]
	}
	if strings.TrimSpace(merged.StringProp("title")) == "" {
		merged.Props["title"] = p.Title
	}
	for _, k := range []string{"harness", "model", "command", "cwd"} {
		if strings.TrimSpace(merged.StringProp(k)) == "" && live.StringProp(k) != "" {
			merged.Props[k] = live.Props[k]
		}
	}
	if !p.LastOutput.IsZero() && p.LastOutput.After(merged.UpdatedAt) {
		merged.UpdatedAt = p.LastOutput
	}
	return merged
}

func (a *App) paneTitleByID(id string) string {
	if id == "" {
		return ""
	}
	if saved, ok := a.savedPaneByID(id); ok {
		if title := strings.TrimSpace(saved.StringProp("title")); title != "" {
			return title
		}
	}
	if a.mux != nil {
		if p, ok := a.mux.Get(id); ok && strings.TrimSpace(p.Title) != "" {
			return p.Title
		}
	}
	return id
}

// isPaneAliveForFeed reports whether paneID currently has a living (non-exited)
// process so the `F l` Live-only Feed filter can hide panes whose process died.
func (a *App) isPaneAliveForFeed(paneID string) bool {
	if paneID == "" {
		return true
	}
	if a.mux != nil {
		if p, ok := a.mux.Get(paneID); ok {
			return p.Alive && p.Status != "exited"
		}
		return false
	}
	for _, p := range a.ui.cache.savedPanes {
		if p.ID == paneID {
			if alive, ok := p.Props["alive"].(bool); ok && !alive {
				return false
			}
			st := p.StringProp("runStatus")
			return st != "" && st != "exited"
		}
	}
	if rec, ok := a.ui.cache.dotRecords[domain.Ref{Kind: "pane", ID: paneID}]; ok {
		if alive, ok := rec.Props["alive"].(bool); ok && !alive {
			return false
		}
		st := rec.StringProp("runStatus")
		return st != "" && st != "exited"
	}
	return false
}

func (a *App) linkedTaskIDs(ref domain.Ref) []string { return a.taskIndex.of(ref) }

func (a *App) artifactsForPaneOrTask(paneID, taskID string) []domain.Record {
	var out []domain.Record
	match := func(r domain.Record) bool {
		if paneID != "" && r.StringProp("paneId") == paneID {
			return true
		}
		if taskID != "" && (r.StringProp("taskId") == taskID || slices.Contains(a.linkedTaskIDs(r.Ref()), taskID)) {
			return true
		}
		return false
	}
	for _, q := range a.ui.cache.questions {
		if match(q) {
			out = append(out, q)
		}
	}
	for _, pr := range a.ui.cache.prs {
		if match(pr) {
			out = append(out, pr)
		}
	}
	for _, d := range a.ui.cache.documents {
		if match(d) {
			out = append(out, d)
		}
	}
	for _, cx := range a.ui.cachedContexts() {
		if match(cx) {
			out = append(out, cx)
		}
	}
	for _, l := range a.ui.cache.links {
		if match(l) {
			out = append(out, l)
		}
	}
	for _, sn := range a.ui.cache.snippets {
		if match(sn) {
			out = append(out, sn)
		}
	}
	for _, v := range a.ui.cache.videos {
		if match(v) {
			out = append(out, v)
		}
	}
	return out
}

func (a *App) focusedRecord() (domain.Record, bool) {
	if a.tasksModalOpen() {
		f, _ := a.modalFacts(overlayTasks)
		return f.Focused, f.HasFocused
	}
	f, _ := a.hostedFacts()
	return f.Focused, f.HasFocused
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
	rec, hasFocus := a.focusedRecord()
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
	f.MinorModes = a.minorModesForFacts(f)
	return f
}

func paneToRecord(p mux.PaneInfo) domain.Record {
	return domain.Record{
		ID:        p.ID,
		Kind:      "pane",
		CreatedAt: p.StartedAt,
		UpdatedAt: p.LastOutput,
		Props: map[string]any{
			"title":     p.Title,
			"harness":   p.Harness,
			"model":     p.Model,
			"runStatus": p.Status,
			"alive":     p.Alive,
			"cols":      p.Cols,
			"rows":      p.Rows,
			"command":   p.Command,
			"cwd":       p.Cwd,
			"taskId":    p.TaskID,
		},
	}
}

func orderTaskTree(tasks []domain.Record) []domain.Record {
	children := map[string][]domain.Record{}
	var roots []domain.Record
	byID := map[string]domain.Record{}
	for _, t := range tasks {
		byID[t.ID] = t
	}
	for _, t := range tasks {
		pid := t.StringProp("parentId")
		if pid != "" {
			if _, ok := byID[pid]; ok {
				children[pid] = append(children[pid], t)
				continue
			}
		}
		roots = append(roots, t)
	}
	lessTask := func(a, b domain.Record) bool {
		oa, ob := a.IntProp("order"), b.IntProp("order")
		if oa != ob {
			if oa == 0 {
				return false
			}
			if ob == 0 {
				return true
			}
			return oa < ob
		}
		return a.CreatedAt.Before(b.CreatedAt)
	}
	sort.SliceStable(roots, func(i, j int) bool { return lessTask(roots[i], roots[j]) })
	var out []domain.Record
	var walk func(rec domain.Record)
	walk = func(rec domain.Record) {
		out = append(out, rec)
		kids := children[rec.ID]
		sort.SliceStable(kids, func(i, j int) bool { return lessTask(kids[i], kids[j]) })
		for _, k := range kids {
			walk(k)
		}
	}
	for _, r := range roots {
		walk(r)
	}
	return out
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
