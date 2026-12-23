package app

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/mux"
	"bright/internal/pipeline"
	"bright/internal/render"
	"bright/internal/store"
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
	overlayCopyMode overlayKind = "copy_mode"
)

type navEntry struct {
	page    pageID
	ref     domain.Ref
	idx     int
	showRef domain.Ref
}

type confirmDialog struct {
	title        string
	badge        string
	targetLabel  string
	targetMeta   string
	targetIcon   string
	targetColor  string
	body         string
	confirmLabel string
	cancelLabel  string
	hardDanger   bool
	selected     int // 0 = Cancel (safe default), 1 = Confirm
	onConfirm    func()
}

type inputDialog struct {
	title      string
	body       string
	hint       string
	bodyScroll int
	buf        *textedit.Buffer
	onSubmit   func(val string)
	onCancel   func()
}

type pickerItem struct {
	id     string
	label  string
	detail string
	badge  string
	color  string
}

type pickerDialog struct {
	title           string
	hint            string
	items           []pickerItem
	onSelect        func(item pickerItem)
	nested          bool
	parent          *pickerDialog
	parentQ         string
	parentIx        int
	canDrill        bool
	createKinds     []string
	createRefFormat bool
}

type focusItem struct {
	section      string
	projectID    string
	projectTitle string
	taskID       string
	taskTitle    string
	isService    bool
	record       domain.Record
	pane         *mux.PaneInfo
	jump         pageID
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
	dataRows       []domain.Record
	dataKind       string
	dataSearch     string
	mainSearch     string
	cfgSearch      string
	projectFilter  string
	themeProjectID string
	showGraph      store.ConnectedGraph
	showRef        domain.Ref
	showEpoch      int64
	showDepth      int
	showLoaded     bool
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
	dataSearchBuf       *textedit.Buffer
	cfgSearchBuf        *textedit.Buffer
	searchEditing       bool
	activeTagFilter     string
	activeProjectFilter string
	statusMsg           string
	statusIsErr         bool
	leaderPending       bool
	vimCount            int
	termInputBuf        map[string][]rune

	// Outliner inline task editing (Tasks Modal and [4] Tasks)
	taskEditing bool
	taskEditID  string
	taskEditBuf *textedit.Buffer

	// Focus & Feed state (multi-facet filters + task-anchored composer + profiles)
	focusIdx           int
	focusFilter        string // "", "all", "unread", "read", "services", "ignored"
	summaryModalRef    domain.Ref
	summaryModalScroll int
	todayDate          string // YYYY-MM-DD for Today page & modal ("" = today)
	todayIdx           int
	todayModalIdx      int
	schedIdx           int
	navHistory         []navEntry
	navHistPos         int
	reexecRequested    bool
	reexecPath         string
	feedIdx            int
	feedScroll         int
	feedExpanded       map[string]bool
	feedCardViews      map[string]int // 0=summary, 1=turns, 2=pty
	feedCardScroll     map[string]int
	feedPaneTurnIdx    map[string]int // per-pane turn page offset (0 = newest)
	feedUnreadOnly     bool
	feedStarredOnly    bool
	feedActiveOnly     bool
	feedLiveOnly       bool
	feedLiveInit       bool
	feedTaskOnly       bool
	feedSignalsView    bool
	composerBuf        *textedit.Buffer
	composerHistory    []string
	composerHistIdx    int
	composerDraft      string
	composerProfileID  string
	composerTaskID     string
	composerTgt        string // "" = new pane, else pane ID
	activeTermPaneID   string // explicit pane ID when attached from Feed/modal PTY view
	pasting            bool
	overlayDrafts      map[string]string

	// Expanded 70%x70% card/pane modal state (reuses single overlay container)
	cardModalRef     domain.Ref
	cardModalView    int // independent 3-view cycle (Summary/Turns/PTY) so collapsed cards stay 2-view & never preview PTY
	cardModalScroll  int
	cardModalAtEnd   bool
	cardModalFocusSh bool // focus side-shell vs primary pane inside modal
	cardModalZoom    bool // fullscreen zoom toggle for expanded card modal (z / ctrl+a z)

	// Per-frame terminal viewport ownership & occlusion tracking
	termViewports   []termViewport
	overlayRect     render.Rect
	modalFilterMode filterMode

	// Agents multiplexer workspaces, zoom, and interactive context sidebar
	agentIdx           int
	agentZoom          bool
	agentWorkspaceTask string // "" = all panes, else filtered to taskId
	agentContextFocus  bool
	agentContextIdx    int
	paneScrolls        map[string]int
	paneScrollMax      map[string]int
	copyMode           *copyModeState
	customPageID       string
	customPageScroll   int
	muxLayout          string // grid, columns, stack, focus

	// Tasks, Pipelines (with focusable first-class steps), Data, Config, Questions
	taskHubFocus                     bool
	taskView, taskHubTab, taskHubIdx int
	hubExpandedSec                   [4]bool
	taskTodayOnly                    bool
	taskTodayDate                    string
	taskHubBuf                       *textedit.Buffer
	composingTask                    string
	hubDrafts, hubTargets            map[string]string
	hubHistory                       []string
	hubHistoryIdx                    int
	hubScratch                       string

	taskIdx        int
	pipeIdx        int
	pipeRunIdx     int
	pipeFocusSteps bool
	pipeStepIdx    int
	dataSidebar    bool
	dataKindIdx    int
	dataRowIdx     int
	cfgTabIdx      int
	cfgRowIdx      int
	qGroupIdx      int
	qItemIdx       int
	qSidebarFocus  bool
	qFilter        string // open, all, answered
	qEditing       bool
	qEditID        string
	qEditBuf       *textedit.Buffer
	qDrafts        map[string]string
	qScroll        int
	showRef        domain.Ref
	showStack      []domain.Ref
	showPrevPage   pageID
	showIdx        int
	scrolls        map[string]int

	// Single reusable overlay
	overlay       overlayKind
	overlayBuf    *textedit.Buffer
	overlayIdx    int
	overlayInsert bool
	dialog        *inputDialog
	picker        *pickerDialog
	confirm       *confirmDialog
	form          *recordForm
	draft         *formDraft

	// Cached snapshot data reloaded when store epoch advances
	cache       dataCache
	vtScratch   []byte
	lastFrameUs int64
	frameCount  uint64
}

func newUIState() *uiState {
	return &uiState{
		dots:              NewDotStrip(),
		page:              pageFocus,
		majorMode:         "normal",
		inspectorOpen:     true,
		feedExpanded:      map[string]bool{},
		feedCardViews:     map[string]int{},
		feedCardScroll:    map[string]int{},
		feedPaneTurnIdx:   map[string]int{},
		termInputBuf:      map[string][]rune{},
		scrolls:           map[string]int{},
		searchBuf:         textedit.New(""),
		dataSearchBuf:     textedit.New(""),
		cfgSearchBuf:      textedit.New(""),
		composerBuf:       textedit.New(""),
		overlayBuf:        textedit.New(""),
		overlayDrafts:     map[string]string{},
		taskHubBuf:        textedit.New(""),
		hubDrafts:         map[string]string{},
		hubTargets:        map[string]string{},
		taskEditBuf:       textedit.New(""),
		qFilter:           "open",
		qEditBuf:          textedit.New(""),
		qDrafts:           map[string]string{},
		composerProfileID: "",
		paneScrolls:       map[string]int{},
		paneScrollMax:     map[string]int{},
		muxLayout:         "grid",
		dataSidebar:       true,
		cache: dataCache{
			epoch:   -1,
			palette: render.DefaultPalette(),
			counts:  map[string]int{},
		},
	}
}

func (a *App) activeSearchBuf() *textedit.Buffer {
	switch a.ui.page {
	case pageData:
		return a.ui.dataSearchBuf
	case pageConfig:
		return a.ui.cfgSearchBuf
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
	dataKind := a.selectedDataKind()
	searchQ := a.ui.searchBuf.String()
	dataSearchQ := a.ui.dataSearchBuf.String()
	cfgSearchQ := a.ui.cfgSearchBuf.String()
	projFilter := a.ui.activeProjectFilter
	themeProjID := projFilter
	if a.ui.page == pageShow && a.ui.showRef.Kind == "project" {
		themeProjID = a.ui.showRef.ID
	}
	if a.ui.cache.epoch == ep && a.ui.cache.dataKind == dataKind &&
		a.ui.cache.mainSearch == searchQ && a.ui.cache.dataSearch == dataSearchQ && a.ui.cache.cfgSearch == cfgSearchQ &&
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
	c.epoch = ep
	c.labels = make(map[domain.Ref]string)
	c.dataKind = dataKind
	c.mainSearch = searchQ
	c.dataSearch = dataSearchQ
	c.cfgSearch = cfgSearchQ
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
	filterByProject := func(list []domain.Record) []domain.Record {
		if projFilter == "" {
			return list
		}
		members := c.projectSet[projFilter]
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

	c.lanes, _ = a.store.List(ctx, domain.Query{Kind: "lane", IncludeArchived: showArchived})
	c.worktrees, _ = a.store.List(ctx, domain.Query{Kind: "worktree", IncludeArchived: showArchived})
	c.savedPanes, _ = a.store.List(ctx, domain.Query{Kind: "pane", IncludeArchived: showArchived})
	if projFilter != "" {
		c.tasks = filterByProject(c.tasks)
		c.turns = filterByProject(c.turns)
		c.prs = filterByProject(c.prs)
		c.slackMsgs = filterByProject(c.slackMsgs)
		c.videos = filterByProject(c.videos)
		c.links = filterByProject(c.links)
		c.documents = filterByProject(c.documents)
		c.snippets = filterByProject(c.snippets)
		c.questions = filterByProject(c.questions)
		c.lanes = filterByProject(c.lanes)
		c.services = filterByProject(c.services)
		c.summaryReports = filterByProject(c.summaryReports)
	}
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

	// Data Explorer NEVER silently filters out records via global tag/page filters;
	// only an explicit Data-local filter (`/` inside Data) narrows c.dataRows.
	if dataKind != "" {
		q := domain.Query{Kind: dataKind, Search: dataSearchQ, IncludeArchived: showArchived}
		if dataSearchQ == "" {
			switch dataKind {
			case "binding", "mode", "setting", "theme", "profile", "harness", "noun", "tag":
				q.SortBy = "id"
			}
		}
		c.dataRows, _ = a.store.List(ctx, q)
		if dataKind == "binding" && dataSearchQ == "" {
			sortBindings(c.dataRows)
		}
	} else {
		c.dataRows = nil
	}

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
	if !a.ui.feedLiveInit {
		a.ui.feedLiveInit = true
		a.ui.feedLiveOnly = a.settingBool("feed.hide_exited_panes", false)
	}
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
		if q.StringProp("status") == "open" {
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
				return formFieldBool(v)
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
	if a.ui.composerProfileID != "" {
		for _, p := range a.ui.cache.profiles {
			if p.ID == a.ui.composerProfileID {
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

func (a *App) selectedDataKind() string {
	kinds := a.dataKinds()
	if len(kinds) == 0 {
		return "task"
	}
	idx := clampIdx(a.ui.dataKindIdx, len(kinds))
	return kinds[idx]
}

func (a *App) dataKinds() []string {
	if len(a.ui.cache.schemas) == 0 {
		return []string{"project", "task", "pane", "turn", "pipeline", "step", "document", "snippet", "question", "pr", "slack_message", "video", "link", "schedule", "pomodoro", "profile", "noun"}
	}
	out := make([]string, 0, len(a.ui.cache.schemas))
	for _, sc := range a.ui.cache.schemas {
		out = append(out, sc.Kind)
	}
	return out
}

func (a *App) paneLiveStatus(paneID string) (string, bool) {
	if paneID == "" {
		return "", false
	}
	if a.mux != nil {
		if p, ok := a.mux.Get(paneID); ok && p.Status != "" {
			return p.Status, true
		}
	}
	for _, p := range a.ui.cache.savedPanes {
		if p.ID == paneID {
			if st := p.StringProp("runStatus"); st != "" {
				return st, true
			}
		}
	}
	if rec, ok := a.ui.cache.dotRecords[domain.Ref{Kind: "pane", ID: paneID}]; ok {
		if st := rec.StringProp("runStatus"); st != "" {
			return st, true
		}
	}
	return "", false
}

// effectiveCardStatus resolves the most logical user-facing status for a Feed card:
// pane status (running/needs_input/idle/exited) when anchored to a pane, falling back
// to the turn's own status for standalone turns.
func (a *App) effectiveCardStatus(tr domain.Record) string {
	if tr.Kind == "pane" {
		if st, ok := a.paneLiveStatus(tr.ID); ok {
			return st
		}
		return cmp.Or(tr.StringProp("runStatus"), tr.StringProp("status"), "idle")
	}
	if pid := tr.StringProp("paneId"); pid != "" {
		if st, ok := a.paneLiveStatus(pid); ok {
			return st
		}
	}
	return cmp.Or(tr.StringProp("status"), "idle")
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

// effectiveTurnTaskID resolves the live task associated with a turn's pane
// (preferring the pane record's current taskId if reassigned) so Feed cards
// immediately reflect pane edits.
func (a *App) effectiveTurnTaskID(tr domain.Record) string {
	if pid := tr.StringProp("paneId"); pid != "" {
		if saved, ok := a.savedPaneByID(pid); ok {
			if _, hasTask := saved.Props["taskId"]; hasTask {
				if tid := strings.TrimSpace(saved.StringProp("taskId")); tid != "" {
					return tid
				}
			}
		}
		if a.mux != nil {
			if p, ok := a.mux.Get(pid); ok && strings.TrimSpace(p.TaskID) != "" {
				return p.TaskID
			}
		}
	}
	return tr.StringProp("taskId")
}

func (a *App) isTurnOrPaneStarred(tr domain.Record) bool {
	if tr.BoolProp("starred") {
		return true
	}
	if pid := tr.StringProp("paneId"); pid != "" {
		if saved, ok := a.savedPaneByID(pid); ok && saved.BoolProp("starred") {
			return true
		}
	}
	return false
}

func (a *App) feedMatchingTurns() []domain.Record {
	var out []domain.Record
	for _, tr := range a.ui.cache.turns {
		if a.ui.feedUnreadOnly && !tr.BoolProp("unread") {
			continue
		}
		if a.ui.feedStarredOnly && !a.isTurnOrPaneStarred(tr) {
			continue
		}
		if a.ui.feedActiveOnly {
			st := a.effectiveCardStatus(tr)
			if st != "running" && st != "working" && st != "needs_input" && st != "queued" {
				continue
			}
		}
		if a.ui.feedLiveOnly {
			if pid := tr.StringProp("paneId"); pid != "" && !a.isPaneAliveForFeed(pid) {
				continue
			}
		}
		if a.ui.feedTaskOnly && a.ui.composerTaskID != "" && a.effectiveTurnTaskID(tr) != a.ui.composerTaskID {
			continue
		}
		out = append(out, tr)
	}
	return out
}

func (a *App) paneTurnsForFeed(tr domain.Record) ([]domain.Record, int) {
	pid := tr.StringProp("paneId")
	if pid == "" {
		return []domain.Record{tr}, 0
	}
	var group []domain.Record
	for _, cand := range a.feedMatchingTurns() {
		if cand.StringProp("paneId") == pid {
			group = append(group, cand)
		}
	}
	if len(group) == 0 {
		return []domain.Record{tr}, 0
	}
	slices.SortStableFunc(group, func(x, y domain.Record) int {
		return cmp.Or(
			y.CreatedAt.Compare(x.CreatedAt),
			cmp.Compare(x.ID, y.ID),
		)
	})
	idx := clampIdx(a.ui.feedPaneTurnIdx[pid], len(group))
	return group, idx
}

func (a *App) pageFeedCardTurn(rec domain.Record, delta int) (domain.Record, bool) {
	pid := rec.StringProp("paneId")
	if pid == "" {
		return rec, false
	}
	turns, cur := a.paneTurnsForFeed(rec)
	if len(turns) <= 1 {
		return rec, false
	}
	// turns is sorted newest-first (index 0 = newest = N/N).
	// h (delta < 0) moves older (index++); l (delta > 0) moves newer (index--).
	next := cur
	if delta < 0 {
		next = clampIdx(cur+1, len(turns))
	} else if delta > 0 {
		next = clampIdx(cur-1, len(turns))
	}
	if a.ui.feedPaneTurnIdx == nil {
		a.ui.feedPaneTurnIdx = map[string]int{}
	}
	a.ui.feedPaneTurnIdx[pid] = next
	a.setStatus(fmt.Sprintf("Turn %d/%d (h/l page)", len(turns)-next, len(turns)), false)
	return turns[next], true
}

func (a *App) filteredTurns() []domain.Record {
	showArchived := a.settingBool("ui.show_archived", false)
	paneLatest := make(map[string]time.Time)
	recordTurn := func(tr domain.Record) {
		pid := tr.StringProp("paneId")
		if pid == "" {
			return
		}
		if tr.CreatedAt.After(paneLatest[pid]) {
			paneLatest[pid] = tr.CreatedAt
		}
	}
	for _, rec := range a.ui.cache.dotRecords {
		if rec.Kind == "turn" && (showArchived || !rec.BoolProp("archived")) {
			recordTurn(rec)
		}
	}
	for _, tr := range a.ui.cache.turns {
		recordTurn(tr)
	}

	// Strictly 1 card per pane (with h/l paging through that pane's turns);
	// standalone turns without a paneId remain individual cards.
	byPane := make(map[string][]domain.Record)
	var paneOrder []string
	var out []domain.Record
	for _, tr := range a.feedMatchingTurns() {
		pid := tr.StringProp("paneId")
		if pid == "" {
			out = append(out, tr)
			continue
		}
		if _, seen := byPane[pid]; !seen {
			paneOrder = append(paneOrder, pid)
		}
		byPane[pid] = append(byPane[pid], tr)
	}
	for _, pid := range paneOrder {
		group := byPane[pid]
		slices.SortStableFunc(group, func(x, y domain.Record) int {
			return cmp.Or(
				y.CreatedAt.Compare(x.CreatedAt),
				cmp.Compare(x.ID, y.ID),
			)
		})
		idx := clampIdx(a.ui.feedPaneTurnIdx[pid], len(group))
		out = append(out, group[idx])
	}

	paneCreated := func(tr domain.Record) time.Time {
		if pid := tr.StringProp("paneId"); pid != "" {
			if ts, ok := paneLatest[pid]; ok && !ts.IsZero() {
				return ts
			}
		}
		return tr.CreatedAt
	}
	slices.SortStableFunc(out, func(x, y domain.Record) int {
		return cmp.Or(
			paneCreated(y).Compare(paneCreated(x)),
			y.CreatedAt.Compare(x.CreatedAt),
			cmp.Compare(x.StringProp("paneId"), y.StringProp("paneId")),
			cmp.Compare(x.ID, y.ID),
		)
	})
	return out
}

func (a *App) linkedTaskIDs(ref domain.Ref) []string {
	var out []string
	seen := map[string]bool{}
	for _, rel := range a.ui.cache.dotRels {
		switch rel.Edge {
		case "has_artifact", "references", "tracks", "asks", "relates_to", "taskId", "works_on", "claims":
		default:
			continue
		}
		var tid string
		switch {
		case rel.From == ref && rel.To.Kind == "task":
			tid = rel.To.ID
		case rel.To == ref && rel.From.Kind == "task":
			tid = rel.From.ID
		default:
			continue
		}
		if tid != "" && !seen[tid] {
			seen[tid] = true
			out = append(out, tid)
		}
	}
	return out
}

func (a *App) feedSignalRecords() []domain.Record {
	var out []domain.Record
	matchTask := func(r domain.Record) bool {
		if !a.ui.feedTaskOnly || a.ui.composerTaskID == "" {
			return true
		}
		return r.StringProp("taskId") == a.ui.composerTaskID || slices.Contains(a.linkedTaskIDs(r.Ref()), a.ui.composerTaskID)
	}
	for _, q := range a.ui.cache.questions {
		if matchTask(q) {
			out = append(out, q)
		}
	}
	for _, pr := range a.ui.cache.prs {
		if matchTask(pr) {
			out = append(out, pr)
		}
	}
	for _, d := range a.ui.cache.documents {
		if matchTask(d) {
			out = append(out, d)
		}
	}
	for _, sn := range a.ui.cache.snippets {
		if matchTask(sn) {
			out = append(out, sn)
		}
	}
	for _, l := range a.ui.cache.links {
		if matchTask(l) {
			out = append(out, l)
		}
	}
	return out
}

func (a *App) visibleWorkspacePanes() []mux.PaneInfo {
	raw := a.mux.List()
	all := make([]mux.PaneInfo, len(raw))
	for i, p := range raw {
		all[i] = a.enrichPaneInfo(p)
	}
	if a.ui.agentWorkspaceTask == "" {
		return all
	}
	var out []mux.PaneInfo
	for _, p := range all {
		if p.TaskID == a.ui.agentWorkspaceTask || slices.Contains(a.linkedTaskIDs(domain.Ref{Kind: "pane", ID: p.ID}), a.ui.agentWorkspaceTask) {
			out = append(out, p)
		}
	}
	return out
}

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

func (a *App) stepsForSelectedPipeline() []domain.Record {
	if len(a.ui.cache.pipelines) == 0 {
		return nil
	}
	selPipe := a.ui.cache.pipelines[clampIdx(a.ui.pipeIdx, len(a.ui.cache.pipelines))]
	recs, err := pipeline.LoadStepRecords(context.Background(), a.store, selPipe)
	if err != nil {
		return nil
	}
	return recs
}

func (a *App) focusedRecord() (domain.Record, bool) {
	if a.tasksModalOpen() {
		if len(a.ui.cache.tasks) == 0 {
			return domain.Record{}, false
		}
		return a.ui.cache.tasks[clampIdx(a.ui.taskIdx, len(a.ui.cache.tasks))], true
	}
	switch a.ui.page {
	case pageFocus:
		items := a.focusItems()
		if len(items) == 0 {
			return domain.Record{}, false
		}
		return items[clampIdx(a.ui.focusIdx, len(items))].record, true
	case pageFeed:
		if a.ui.feedSignalsView {
			sigs := a.feedSignalRecords()
			if len(sigs) == 0 {
				return domain.Record{}, false
			}
			return sigs[clampIdx(a.ui.feedIdx, len(sigs))], true
		}
		turns := a.filteredTurns()
		if len(turns) == 0 {
			return domain.Record{}, false
		}
		return turns[clampIdx(a.ui.feedIdx, len(turns))], true
	case pageAgents:
		panes := a.visibleWorkspacePanes()
		if len(panes) == 0 {
			return domain.Record{}, false
		}
		curPane := panes[clampIdx(a.ui.agentIdx, len(panes))]
		if a.ui.agentContextFocus {
			arts := a.artifactsForPaneOrTask(curPane.ID, curPane.TaskID)
			if len(arts) > 0 {
				return arts[clampIdx(a.ui.agentContextIdx, len(arts))], true
			}
		}
		return a.livePaneRecord(curPane), true
	case pageTasks:
		tk, ok := a.hubTask()
		if ok && a.hubFocused() {
			rows := a.hubRows(tk)
			if len(rows) > 0 {
				return rows[clampIdx(a.ui.taskHubIdx, len(rows))], true
			}
		}
		return tk, ok
	case pagePipelines:
		if a.ui.pipeFocusSteps {
			steps := a.stepsForSelectedPipeline()
			if len(steps) > 0 {
				return steps[clampIdx(a.ui.pipeStepIdx, len(steps))], true
			}
		}
		if len(a.ui.cache.pipelines) == 0 {
			return domain.Record{}, false
		}
		return a.ui.cache.pipelines[clampIdx(a.ui.pipeIdx, len(a.ui.cache.pipelines))], true
	case pageData:
		if len(a.ui.cache.dataRows) == 0 {
			return domain.Record{}, false
		}
		return a.ui.cache.dataRows[clampIdx(a.ui.dataRowIdx, len(a.ui.cache.dataRows))], true
	case pageConfig:
		rows := a.configTabRows()
		if len(rows) == 0 {
			return domain.Record{}, false
		}
		return rows[clampIdx(a.ui.cfgRowIdx, len(rows))], true
	case pageQuestions:
		return a.focusedQuestionRecord()
	case pageToday:
		tasks := a.todayTasksForDate(a.activeTodayDate())
		if len(tasks) == 0 {
			return domain.Record{}, false
		}
		return tasks[clampIdx(a.ui.todayIdx, len(tasks))], true
	case pageSchedules:
		rows := a.scheduleMonitorRows()
		if len(rows) == 0 {
			return domain.Record{}, false
		}
		return rows[clampIdx(a.ui.schedIdx, len(rows))], true
	case pageShow:
		return a.showFocusedRecord()
	case pageCustom:
		return a.activeCustomPage()
	case pageDiff:
		return a.diffFocusedRecord()
	}
	return domain.Record{}, false
}

func (a *App) configTabRows() []domain.Record {
	var base []domain.Record
	var labelProp string
	switch a.ui.cfgTabIdx % 7 {
	case 0:
		base, labelProp = a.ui.cache.modes, "title"
	case 1:
		base, labelProp = a.ui.cache.bindings, "label"
	case 2:
		base, labelProp = a.ui.cache.themes, "title"
	case 3:
		base, labelProp = a.ui.cache.settings, "title"
	case 4:
		base, labelProp = a.ui.cache.profiles, "title"
	case 5:
		base, labelProp = a.ui.cache.schedules, "title"
	default:
		base, labelProp = a.ui.cache.pomodoros, "title"
	}
	needle := strings.ToLower(strings.TrimSpace(a.ui.cfgSearchBuf.String()))
	if needle == "" {
		return base
	}
	out := make([]domain.Record, 0, len(base))
	for _, rec := range base {
		if _, ok := domain.MatchRecord(rec, labelProp, needle); ok {
			out = append(out, rec)
		}
	}
	return out
}

func (a *App) currentFacts() domain.Facts {
	facts := a.baseFacts()
	var pos, n int
	if buf := a.inputBuffer(); buf != nil && (facts.MajorMode == "insert" || a.ui.overlay == overlayInput) {
		pos, n = buf.Cursor(), buf.Len()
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
		Filtering:   a.activeSearchBuf().Len() > 0 || a.ui.searchEditing,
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

func (a *App) taskFocusActive() bool {
	return a.tasksModalOpen() || (a.ui.overlay == overlayNone && a.ui.page == pageTasks && !a.hubFocused())
}

func (a *App) runsForSelectedPipeline() []domain.Record {
	if len(a.ui.cache.pipelines) == 0 {
		return nil
	}
	selPipe := a.ui.cache.pipelines[clampIdx(a.ui.pipeIdx, len(a.ui.cache.pipelines))]
	var out []domain.Record
	for _, r := range a.ui.cache.runs {
		if r.StringProp("pipelineId") == selPipe.ID {
			out = append(out, r)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].ID < out[j].ID
	})
	return out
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

// inlineDotRows reserves space only for visible neighborhoods. The focused
// record already has a synchronized strip, shared with the inspector.
func (a *App) inlineDotRows(rec domain.Record) int {
	if a.dotStyle() == domain.DotStyleOff || a.ui.cache.dotLoadErr != "" {
		return 0
	}
	if rec.Ref() == a.ui.dots.Owner() {
		if a.ui.dots.HasFocus() {
			return 2
		}
		if a.ui.dots.Count() == 0 && !a.ui.dots.IsLoading() {
			return 0
		}
	} else if len(a.dotsForRecord(rec)) == 0 {
		return 0
	}
	return 1
}

func (a *App) drawInlineDots(x, y, w, rows int, rec domain.Record, bg vt.Color, pal render.Palette) {
	if rows == 0 {
		return
	}
	a.drawRecordDotStrip(x, y, w, rec, rec.Ref() == a.ui.dots.Owner(), bg, pal, "")
	if rows == 2 {
		a.drawDotDetail(x, y+1, w, bg, pal)
	}
}
