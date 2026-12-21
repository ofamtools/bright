package app

import (
	"context"
	"sort"
	"strings"

	"bright/internal/domain"
	"bright/internal/mux"
	"bright/internal/render"
	"bright/internal/textedit"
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
}

type overlayKind string

const (
	overlayNone    overlayKind = ""
	overlayPalette overlayKind = "palette"
	overlayActions overlayKind = "actions"
	overlayHelp    overlayKind = "help"
	overlayInput   overlayKind = "input"
)

type inputDialog struct {
	title    string
	hint     string
	buf      *textedit.Buffer
	onSubmit func(val string)
}

type focusItem struct {
	section string
	record  domain.Record
	pane    *mux.PaneInfo
	jump    pageID
}

type dataCache struct {
	epoch      int64
	schemas    []domain.NounSchema
	counts     map[string]int
	tasks      []domain.Record
	turns      []domain.Record
	pipelines  []domain.Record
	runs       []domain.Record
	prs        []domain.Record
	slackMsgs  []domain.Record
	videos     []domain.Record
	links      []domain.Record
	modes      []domain.Record
	bindings   []domain.Record
	themes     []domain.Record
	settings   []domain.Record
	harnesses  []domain.Record
	dataRows   []domain.Record
	dataKind   string
	dataSearch string
	palette    render.Palette
}

// uiState holds all private mutable UI state owned exclusively by App's event loop.
// Zero exported fields.
type uiState struct {
	page             pageID
	majorMode        string // normal, insert, terminal, command, search
	inspectorOpen    bool
	tasksDrawerOpen  bool
	tasksDrawerFocus bool
	winPrefixPending bool
	searchBuf        *textedit.Buffer
	searchEditing    bool
	statusMsg        string
	statusIsErr      bool
	leaderPending    bool
	vimCount         int

	// Outliner inline task editing (works identically in Tasks Drawer and [4] Tasks)
	taskEditing bool
	taskEditID  string
	taskEditBuf *textedit.Buffer

	// Per-page cursors
	focusIdx     int
	feedIdx      int
	feedScroll   int
	feedExpanded map[string]bool
	feedFilter   string // all, unread, starred, claude, codex, antigravity, omp
	composerBuf  *textedit.Buffer
	composerHarn string
	composerTgt  string // "" = new pane, else pane ID
	agentIdx     int
	muxLayout    string // grid, columns, stack, focus
	taskIdx      int
	pipeIdx      int
	pipeRunIdx   int
	dataSidebar  bool
	dataKindIdx  int
	dataRowIdx   int
	cfgTabIdx    int
	cfgRowIdx    int

	// Single reusable overlay
	overlay    overlayKind
	overlayBuf *textedit.Buffer
	overlayIdx int
	dialog     *inputDialog

	// Cached snapshot data reloaded when store epoch advances
	cache       dataCache
	vtScratch   []byte
	lastFrameUs int64
	frameCount  uint64
}

func newUIState() *uiState {
	return &uiState{
		page:          pageFocus,
		majorMode:     "normal",
		inspectorOpen: true,
		feedExpanded:  map[string]bool{},
		feedFilter:    "all",
		searchBuf:     textedit.New(""),
		composerBuf:   textedit.New(""),
		overlayBuf:    textedit.New(""),
		taskEditBuf:   textedit.New(""),
		composerHarn:  "claude",
		muxLayout:     "grid",
		dataSidebar:   true,
		cache: dataCache{
			epoch:   -1,
			palette: render.DefaultPalette(),
			counts:  map[string]int{},
		},
	}
}

func (a *App) refreshCacheIfNeeded() {
	ep := a.store.Epoch()
	dataKind := a.selectedDataKind()
	searchQ := a.ui.searchBuf.String()
	if a.ui.cache.epoch == ep && a.ui.cache.dataKind == dataKind && a.ui.cache.dataSearch == searchQ {
		return
	}
	ctx := context.Background()
	c := &a.ui.cache
	c.epoch = ep
	c.dataKind = dataKind
	c.dataSearch = searchQ

	c.schemas, _ = a.store.NounSchemas(ctx)
	c.counts, _ = a.store.CountByKind(ctx)
	c.tasks, _ = a.store.List(ctx, domain.Query{Kind: "task", Search: searchQ})
	c.turns, _ = a.store.List(ctx, domain.Query{Kind: "turn", Search: searchQ})
	c.pipelines, _ = a.store.List(ctx, domain.Query{Kind: "pipeline", Search: searchQ})
	c.runs, _ = a.store.List(ctx, domain.Query{Kind: "run"})
	c.prs, _ = a.store.List(ctx, domain.Query{Kind: "pr"})
	c.slackMsgs, _ = a.store.List(ctx, domain.Query{Kind: "slack_message"})
	c.videos, _ = a.store.List(ctx, domain.Query{Kind: "video"})
	c.links, _ = a.store.List(ctx, domain.Query{Kind: "link"})
	c.modes, _ = a.store.List(ctx, domain.Query{Kind: "mode", SortBy: "id"})
	c.bindings, _ = a.store.List(ctx, domain.Query{Kind: "binding", SortBy: "id"})
	c.themes, _ = a.store.List(ctx, domain.Query{Kind: "theme", SortBy: "id"})
	c.settings, _ = a.store.List(ctx, domain.Query{Kind: "setting", SortBy: "id"})
	c.harnesses, _ = a.store.List(ctx, domain.Query{Kind: "harness", SortBy: "id"})

	// Keep tasks in deterministic hierarchical order (parent followed by children).
	c.tasks = orderTaskTree(c.tasks)

	if dataKind != "" {
		c.dataRows, _ = a.store.List(ctx, domain.Query{Kind: dataKind, Search: searchQ})
	} else {
		c.dataRows = nil
	}

	// Reload active theme tokens immediately on change!
	themeName := "obsidian"
	for _, s := range c.settings {
		if s.ID == "ui.theme" && s.StringProp("value") != "" {
			themeName = s.StringProp("value")
			break
		}
	}
	c.palette = render.DefaultPalette()
	for _, th := range c.themes {
		if th.ID == themeName {
			c.palette = render.PaletteFromRecord(th)
			break
		}
	}

	// Reload custom bindings from store dynamically!
	a.keymap.Reload(a.catalog, c.bindings)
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
		return []string{"task", "pane", "turn", "pipeline", "pr", "slack_message", "video", "link", "noun"}
	}
	out := make([]string, 0, len(a.ui.cache.schemas))
	for _, sc := range a.ui.cache.schemas {
		out = append(out, sc.Kind)
	}
	return out
}

func (a *App) focusItems() []focusItem {
	var items []focusItem
	for i, tr := range a.ui.cache.turns {
		if i >= 4 {
			break
		}
		items = append(items, focusItem{section: "RECENT PROMPTS", record: tr})
	}
	for i, tk := range a.ui.cache.tasks {
		if i >= 4 {
			break
		}
		items = append(items, focusItem{section: "RECENT TASKS", record: tk})
	}
	panes := a.mux.List()
	for i := range panes {
		p := panes[i]
		rec := paneToRecord(p)
		items = append(items, focusItem{section: "LIVE PANES", record: rec, pane: &p})
	}
	for _, pr := range a.ui.cache.prs {
		items = append(items, focusItem{section: "RECENT CONTEXT", record: pr})
	}
	for _, sl := range a.ui.cache.slackMsgs {
		items = append(items, focusItem{section: "RECENT CONTEXT", record: sl})
	}
	for _, v := range a.ui.cache.videos {
		items = append(items, focusItem{section: "RECENT CONTEXT", record: v})
	}
	for _, l := range a.ui.cache.links {
		items = append(items, focusItem{section: "RECENT CONTEXT", record: l})
	}
	return items
}

func (a *App) filteredTurns() []domain.Record {
	var out []domain.Record
	f := a.ui.feedFilter
	for _, tr := range a.ui.cache.turns {
		switch f {
		case "all", "":
			out = append(out, tr)
		case "unread":
			if tr.BoolProp("unread") {
				out = append(out, tr)
			}
		case "starred":
			if tr.BoolProp("starred") {
				out = append(out, tr)
			}
		default:
			if strings.EqualFold(tr.StringProp("harness"), f) {
				out = append(out, tr)
			}
		}
	}
	return out
}

func (a *App) focusedRecord() (domain.Record, bool) {
	if a.ui.tasksDrawerOpen && a.ui.tasksDrawerFocus {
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
		turns := a.filteredTurns()
		if len(turns) == 0 {
			return domain.Record{}, false
		}
		return turns[clampIdx(a.ui.feedIdx, len(turns))], true
	case pageAgents:
		panes := a.mux.List()
		if len(panes) == 0 {
			return domain.Record{}, false
		}
		return paneToRecord(panes[clampIdx(a.ui.agentIdx, len(panes))]), true
	case pageTasks:
		if len(a.ui.cache.tasks) == 0 {
			return domain.Record{}, false
		}
		return a.ui.cache.tasks[clampIdx(a.ui.taskIdx, len(a.ui.cache.tasks))], true
	case pagePipelines:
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
	}
	return domain.Record{}, false
}

func (a *App) configTabRows() []domain.Record {
	switch a.ui.cfgTabIdx % 5 {
	case 0:
		return a.ui.cache.modes
	case 1:
		return a.ui.cache.bindings
	case 2:
		return a.ui.cache.themes
	case 3:
		return a.ui.cache.settings
	default:
		return a.ui.cache.harnesses
	}
}

func (a *App) currentFacts() domain.Facts {
	rec, hasFocus := a.focusedRecord()
	var minors []string
	if hasFocus {
		// Activate Emacs minor mode matching focused record's kind if enabled in store.
		for _, m := range a.ui.cache.modes {
			if !m.BoolProp("enabled") {
				continue
			}
			if m.StringProp("targetKind") == rec.Kind {
				minors = append(minors, m.ID)
			}
		}
	}
	return domain.Facts{
		Page:        string(a.ui.page),
		MajorMode:   a.ui.majorMode,
		MinorModes:  minors,
		FocusedKind: rec.Kind,
		FocusedID:   rec.ID,
		HasFocus:    hasFocus,
		OverlayOpen: a.ui.overlay != overlayNone,
		OverlayKind: string(a.ui.overlay),
		LiveAttach:  a.ui.majorMode == "terminal",
		Filtering:   a.ui.searchBuf.Len() > 0 || a.ui.searchEditing,
	}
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
	return (a.ui.tasksDrawerOpen && a.ui.tasksDrawerFocus) || a.ui.page == pageTasks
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
