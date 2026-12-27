package app

import (
	"context"
	"reflect"
	"slices"
	"sort"
	"strings"

	"bright/internal/domain"
	"bright/internal/render"
	"bright/internal/store"
	"bright/internal/vt"
)

// refreshCacheIfNeeded brings what the pages show up to date with the store. It works out again
// only what the last writes touched: the first time that is everything.
func (a *App) refreshCacheIfNeeded() {
	search, project, themed := a.listSearch(), a.ui.activeProject(), a.themeProject()
	c := &a.ui.cache
	texts := a.turnTexts.news()
	if !texts && c.shows(a.store.Epoch(), search, project, themed) {
		return
	}
	ctx := context.Background()
	changed := c.readStore(ctx, a.store)
	a.taskIndex.load(c.relations(""), changed)
	c.takeSettings(changed)

	text, replies := a.pageSearch(), a.settingBool(domain.AllRepliesSetting, false)
	var mode domain.FilterModeSpec
	if a.keepsRows() {
		text = "" // a search marks its matches and hides no row
	}
	if text != "" {
		mode = a.filterModeFor("*")
	}
	in := listInputs{
		search: text, mode: mode, tag: a.ui.activeTagFilter, project: project,
		archived: a.settingBool("ui.show_archived", false), replies: replies,
	}
	c.showing(a.listSearch(), project, themed) // the setting for the mode may be another one now
	stale := c.staleLists(in, changed, texts, a.dataVersion())
	c.loadProjects(stale)
	c.indexProjects(&a.projectIdx, stale, a.dataVersion(), &a.taskIndex)
	a.turnTexts.joinAll(replies)
	c.loadLists(stale, a.turnTexts.shown)
	if project != "" {
		c.filterByProject(project, func(r domain.Record) bool { return a.projectIdx.belongsTo(r, project) })
	}
	c.loadTracks(stale)
	c.orderTasks(stale)
	a.found.forget()

	pomo, _ := a.activePomodoro()
	c.loadPalette(themed, a.settingBool("ui.project_theme", true), pomo)
	if keys, news := c.newKeys(changed, a.applyMuxLeaderBindings(a.keysForThisVersion(ctx, c.bindingList()))); news {
		a.keymap.Reload(a.catalog, keys)
	}
}

// applyMuxLeaderBindings rewrites builtin default `ctrl+a ...` leader chords to the
// configured `mux.leader` setting without overriding custom user bindings or colliding
// with normal-mode single-key motions (such as `ctrl+b` page-up).
func (a *App) applyMuxLeaderBindings(records []domain.Record) []domain.Record {
	leader := a.muxLeader()
	if leader == domain.DefaultMuxLeader {
		return records
	}
	const oldPrefix = domain.DefaultMuxLeader + " "
	liveIDs := map[string]bool{
		"bind.pane.live.zoom":      true,
		"bind.pane.live.detach":    true,
		"bind.pane.live.copy_mode": true,
	}
	// Only rewrite normal-mode `spec.pane.copy_mode` when the leader is not a standard
	// normal-mode motion (e.g. ctrl+b is page-up in normal mode).
	rewriteNormalCopyMode := leader != "ctrl+b"
	seen := map[string]bool{}
	out := make([]domain.Record, 0, len(records)+4)
	for _, rec := range records {
		isTarget := liveIDs[rec.ID] || (rewriteNormalCopyMode && rec.ID == "spec.pane.copy_mode")
		if isTarget {
			seen[rec.ID] = true
			if rec.BoolProp("builtin") {
				if key := strings.TrimSpace(rec.StringProp("key")); strings.HasPrefix(key, oldPrefix) {
					cp := rec.Clone()
					if cp.Props == nil {
						cp.Props = map[string]any{}
					}
					cp.Props["key"] = leader + " " + strings.TrimPrefix(key, oldPrefix)
					out = append(out, cp)
					continue
				}
			}
		}
		out = append(out, rec)
	}
	for _, b := range a.catalog.DefaultBindings() {
		if !liveIDs[b.ID] || seen[b.ID] || !strings.HasPrefix(b.Key, oldPrefix) {
			continue
		}
		out = append(out, domain.Record{
			ID:   b.ID,
			Kind: "binding",
			Props: map[string]any{
				"key":      leader + " " + strings.TrimPrefix(b.Key, oldPrefix),
				"mode":     b.Mode,
				"action":   b.Action,
				"label":    b.Label,
				"when":     b.When,
				"priority": b.Priority,
				"builtin":  true,
				"enabled":  true,
			},
		})
	}
	if rewriteNormalCopyMode && !seen["spec.pane.copy_mode"] {
		if sp, ok := a.catalog.Get("pane.copy_mode"); ok && strings.HasPrefix(sp.DefaultKey, oldPrefix) {
			out = append(out, domain.Record{
				ID:   "spec.pane.copy_mode",
				Kind: "binding",
				Props: map[string]any{
					"key":     leader + " " + strings.TrimPrefix(sp.DefaultKey, oldPrefix),
					"mode":    sp.Mode,
					"action":  sp.ID,
					"label":   sp.ShortLabel,
					"when":    sp.When,
					"builtin": true,
					"enabled": true,
				},
			})
		}
	}
	return out
}

// themeProject is the project whose theme shows: the one that is filtered by, or that is open.
func (a *App) themeProject() string {
	if a.ui.onPage(pageShow) {
		if ref := a.showRef(); ref.Kind == "project" {
			return ref.ID
		}
	}
	return a.ui.activeProject()
}

// listInputs is all that decides what is in the lists, besides the records.
type listInputs struct {
	search   string
	mode     domain.FilterModeSpec // how search matches; empty without a search
	tag      string
	project  string
	archived bool
	replies  bool // all replies of a turn joined
}

// sameLists compares all but what is only for turns.
func (in listInputs) sameLists(other listInputs) bool {
	in.replies = other.replies
	return reflect.DeepEqual(in, other)
}

func (in listInputs) sameTurns(other listInputs) bool { return in.replies == other.replies }
func (in listInputs) searching() bool                 { return in.search != "" }
func (in listInputs) inProject() bool                 { return in.project != "" }
func (in listInputs) withArchived() bool              { return in.archived }

// filtered is whether a list of tasks can be another than the whole tree.
func (in listInputs) filtered() bool {
	return in.search != "" || in.tag != "" || in.project != "" || in.archived
}

func (in listInputs) query(l cachedList) domain.Query {
	return l.query(in.search, in.mode, in.tag, in.archived)
}

// cachedList is one of the lists of the cache, and which filters it follows.
type cachedList struct {
	kind             string
	into             *[]domain.Record
	sortBy           string
	searched, tagged bool
}

func (l cachedList) noun() string                { return l.kind }
func (l cachedList) put(records []domain.Record) { *l.into = records }

func (l cachedList) query(search string, mode domain.FilterModeSpec, tag string, archived bool) domain.Query {
	q := domain.Query{Kind: l.kind, SortBy: l.sortBy, IncludeArchived: archived}
	if l.searched {
		q.Search, q.Mode = search, mode
	}
	if l.tagged {
		q.Tag = tag
	}
	return q
}

// lists are those that need nothing but a query. Turns have copies, and settings show always.
func (c *dataCache) lists() []cachedList {
	return []cachedList{
		{kind: "task", into: &c.tasks, searched: true, tagged: true},
		{kind: "pipeline", into: &c.pipelines, searched: true},
		{kind: "step", into: &c.steps},
		{kind: "run", into: &c.runs},
		{kind: "pr", into: &c.prs, tagged: true},
		{kind: "slack_message", into: &c.slackMsgs, tagged: true},
		{kind: "video", into: &c.videos, tagged: true},
		{kind: "link", into: &c.links, tagged: true},
		{kind: "document", into: &c.documents, tagged: true},
		{kind: domain.CodeFileKind, into: &c.codeFiles, tagged: true},
		{kind: "context", into: &c.contexts, tagged: true},
		{kind: "dir", into: &c.dirs, tagged: true},
		{kind: "file", into: &c.files, tagged: true},
		{kind: "snippet", into: &c.snippets, tagged: true},
		{kind: "question", into: &c.questions, tagged: true},
		{kind: "decision", into: &c.decisions, tagged: true},
		{kind: "profile", into: &c.profiles, sortBy: "id"},
		{kind: "schedule", into: &c.schedules, sortBy: "id"},
		{kind: "pomodoro", into: &c.pomodoros, sortBy: "id"},
		{kind: "service", into: &c.services},
		{kind: "summary_report", into: &c.summaryReports},
		{kind: "mode", into: &c.modes, sortBy: "id"},
		{kind: "binding", into: &c.bindings, sortBy: "id"},
		{kind: "theme", into: &c.themes, sortBy: "id"},
		{kind: "harness", into: &c.harnesses, sortBy: "id"},
		{kind: "tag", into: &c.tags, sortBy: "id"},
		{kind: "view", into: &c.views, sortBy: "id"},
		{kind: "prompt", into: &c.prompts, tagged: true},
		{kind: "scope", into: &c.scopes},
		{kind: "checklist", into: &c.checklists, tagged: true},
		{kind: "checklist_item", into: &c.checklistItems, tagged: true},
		{kind: "lane", into: &c.lanes},
		{kind: "worktree", into: &c.worktrees},
		{kind: "pane", into: &c.savedPanes},
	}
}

// staleLists says what has to be made again.
type staleLists struct {
	all     bool
	turns   bool // the copies for reading
	changed store.Changes
}

func (s staleLists) of(kinds ...string) bool       { return s.all || s.changed.Kind(kinds...) }
func (s staleLists) linkedBy(edges ...string) bool { return s.all || s.changed.LinkedBy(edges...) }
func (s staleLists) turnCopies() bool              { return s.turns || s.of("turn") }

// staleLists compares with what the lists were made of. With a project chosen every list is made
// again: a record can belong to it through others, by links and by what they say.
func (c *dataCache) staleLists(in listInputs, changed store.Changes, texts bool, load int64) staleLists {
	stale := staleLists{
		all: changed.Whole() || !in.sameLists(c.from) || in.inProject() ||
			in.searching() && changed.Kind("noun"), // a noun says which property a search reads first
		turns:   texts || !in.sameTurns(c.from),
		changed: changed,
	}
	c.from = in
	if c.listed == nil {
		c.listed = map[string]int64{}
	}
	if stale.of() {
		c.listed[""] = load
	}
	if stale.turnCopies() {
		c.listed["turn"] = load
	}
	for _, ref := range changed.Records() {
		c.listed[ref.Kind] = load
	}
	if changed.LinkedBy("tracks") {
		c.listed["lane"] = load // which tasks it is for
	}
	return stale
}

// listedAt is the load since which the records of a noun and its list are the same.
func (c *dataCache) listedAt(kind string) int64 { return max(c.listed[""], c.listed[kind]) }

func (u *uiState) listedAt(kind string) int64 { return u.cache.listedAt(kind) }

// releasesChanged is the load at which a release or an entry of a queue changed last.
func (u *uiState) releasesChanged() int64 {
	return max(u.listedAt("release"), u.listedAt("release_part"), u.listedAt("queue"), u.listedAt("queue_entry"))
}

// workReleased is the load at which what says in which release some work is changed last.
func (u *uiState) workReleased() int64 {
	return max(u.releasesChanged(), u.listedAt("run"), u.listedAt("lane"), u.listedAt("worktree"), u.listedAt("repo"))
}

func (u *uiState) storedList(kind string) []domain.Record { return u.cache.storedList(kind) }

func (c *dataCache) shows(epoch int64, search listSearch, project, themed string) bool {
	return c.epoch == epoch && c.mainSearch == search && c.projectFilter == project && c.themeProjectID == themed
}

func (c *dataCache) showing(search listSearch, project, themed string) {
	c.mainSearch, c.projectFilter, c.themeProjectID = search, project, themed
}

// readStore takes in what was written, and the records and relations that dots are made of.
// Those can be of any noun, whatever the filters of the page.
func (c *dataCache) readStore(ctx context.Context, st *store.Store) store.Changes {
	if c.stored == nil {
		c.stored = st.NewMirror()
	}
	changed, err := c.stored.Refresh(ctx)
	c.epoch = c.stored.Epoch()
	c.labels = map[domain.Ref]string{}
	c.dotLoadErr = ""
	if err != nil {
		c.dotLoadErr = err.Error()
	}
	c.dotRels = c.stored.Relations()
	if changed.Whole() {
		records := c.stored.List(domain.Query{})
		c.dotRecords = make(map[domain.Ref]domain.Record, len(records))
		for _, rec := range records {
			c.dotRecords[rec.Ref()] = rec
		}
	}
	for _, ref := range changed.Records() {
		if rec, ok := c.stored.Record(ref); ok && !rec.BoolProp("archived") {
			c.dotRecords[ref] = rec
		} else {
			delete(c.dotRecords, ref)
		}
	}
	return changed
}

func (c *dataCache) takeSettings(changed store.Changes) {
	if changed.Kind("setting") {
		c.settings = c.stored.List(domain.Query{Kind: "setting", SortBy: "id"})
	}
	if changed.Kind("noun") || changed.Kind(domain.FormFieldKind) {
		c.schemas = []domain.NounSchema{}
		for _, rec := range c.stored.List(domain.Query{Kind: "noun", SortBy: "id"}) {
			c.schemas = append(c.schemas, domain.ResolveFields(rec.NounSchema(), c.stored.Record))
		}
	}
}

// loadProjects lists the projects, and which records are linked to them.
func (c *dataCache) loadProjects(stale staleLists) {
	if stale.of() || len(stale.records()) > 0 {
		c.counts = c.stored.Counts(c.from.withArchived())
	}
	if stale.of("project") {
		c.projects = c.stored.List(domain.Query{Kind: "project", SortBy: "title", IncludeArchived: c.from.withArchived()})
	}
	if !stale.projectLinks() {
		return
	}
	projByID := make(map[string]domain.Record, len(c.projects))
	for _, p := range c.projects {
		projByID[p.ID] = p
	}
	c.projectSet = map[string]map[domain.Ref]bool{}
	c.itemProjs = map[domain.Ref][]domain.Record{}
	for _, rel := range c.dotRels {
		if !slices.Contains(projectEdges, rel.Edge) {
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
}

func (s staleLists) records() []domain.Ref { return s.changed.Records() }

// projectLinks is whether a project, or what is linked to one, may be another.
func (s staleLists) projectLinks() bool { return s.of("project") || s.linkedBy(projectEdges...) }

func (c *dataCache) indexProjects(idx *projectIndex, stale staleLists, version int64, tasks *taskIndex) {
	idx.load(version, stale.projectLinks(), c.projects, c.dotRecords, c.dotRels, tasks)
}

func (c *dataCache) loadLists(stale staleLists, shown func([]domain.Record) []domain.Record) {
	for _, l := range c.lists() {
		if stale.of(l.noun()) {
			l.put(c.stored.List(c.from.query(l)))
		}
	}
	if stale.of("binding") {
		sortBindings(c.bindings)
	}
	if stale.turnCopies() {
		turns := c.stored.List(c.from.query(cachedList{kind: "turn", searched: true, tagged: true}))
		c.setTurns(turns, shown(turns))
	}
}

// loadTracks lists the tasks that lanes and runs track, the newest link first.
func (c *dataCache) loadTracks(stale staleLists) {
	if !stale.of("lane", "run") && !stale.linkedBy("tracks") {
		return
	}
	shown := make(map[domain.Ref]bool, len(c.lanes)+len(c.runs))
	for _, group := range [][]domain.Record{c.lanes, c.runs} {
		for _, rec := range group {
			shown[rec.Ref()] = true
		}
	}
	c.tracks = domain.TracksOf(c.dotRels, func(ref domain.Ref) bool { return shown[ref] })
}

func (c *dataCache) orderTasks(stale staleLists) {
	if !stale.of("task") {
		return
	}
	c.tasks = orderTaskTree(c.tasks)
	c.taskTree = c.tasks
	if c.from.filtered() {
		c.taskTree = orderTaskTree(c.stored.List(domain.Query{Kind: "task"}))
	}
}

// loadPalette takes the colors of the theme, or of the theme of a project, with the tint of a
// timer that runs.
func (c *dataCache) loadPalette(project string, ofProject bool, pomo domain.Record) {
	themeName := c.settingString("ui.theme", "obsidian")
	if project != "" && ofProject {
		if i := slices.IndexFunc(c.projects, func(p domain.Record) bool { return p.ID == project }); i >= 0 {
			if theme := strings.TrimSpace(c.projects[i].StringProp("themeId")); theme != "" {
				themeName = theme
			}
		}
	}
	pal := render.DefaultPalette()
	if theme, ok := c.theme(themeName); ok {
		pal = render.PaletteFromRecord(theme)
	}
	tint := func(of *vt.Color, prop string) {
		if col := render.Hex(pomo.StringProp(prop)); !col.IsDefault() {
			*of = col
		}
	}
	switch pomo.StringProp("state") {
	case "focus":
		tint(&pal.Bg, "focusBg")
		tint(&pal.Accent, "focusAccent")
	case "break":
		tint(&pal.Bg, "breakBg")
		tint(&pal.Accent, "breakAccent")
	case "paused":
		tint(&pal.Bg, "pausedBg")
	}
	c.palette = pal
}

func (c *dataCache) bindingList() []domain.Record { return c.bindings }

// newKeys gives the keys back when they are others than the keymap has.
func (c *dataCache) newKeys(changed store.Changes, keys []domain.Record) ([]domain.Record, bool) {
	if !changed.Whole() && slices.EqualFunc(c.keys, keys, sameRecord) {
		return nil, false
	}
	c.keys = keys
	return keys, true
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
