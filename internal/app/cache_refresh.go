package app

import (
	"context"
	"reflect"
	"slices"
	"sort"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-term/vt"
)

// refreshCacheIfNeeded brings what the pages show up to date with the store. It works out again
// only what the last writes touched: the first time that is everything.
func (a *App) refreshCacheIfNeeded() {
	search, project, themed := a.search.listSearch(), a.ui.activeProject(), a.themeProject()
	c := a.ui.lists()
	texts := a.turnTexts.news()
	if !texts && c.shows(search, project, themed) {
		return
	}
	ctx := context.Background()
	changed := c.readStore(ctx, a.store)
	a.taskIndex.load(c.relations(""), changed)
	c.takeSettings(changed)

	text, replies, repliesHarnesses := a.ui.pageSearch(), a.ui.settingBool(domain.AllRepliesSetting, false), a.ui.settingValue(domain.AllRepliesHarnessesSetting, domain.DefaultAllRepliesHarnesses)
	var mode domain.FilterModeSpec
	if a.search.keepsRows() {
		text = "" // a search marks its matches and hides no row
	}
	if text != "" {
		mode = a.search.filterModeFor("*")
	}
	in := listInputs{
		search: text, mode: mode, tag: a.ui.activeTag(), project: project,
		archived: a.ui.settingBool("ui.show_archived", false), replies: replies, repliesHarnesses: repliesHarnesses,
		keepUnassigned: a.ui.settingBool("ui.project_filter_keep_unassigned", true),
	}
	c.showing(a.search.listSearch(), project, themed) // the setting for the mode may be another one now
	stale := c.staleLists(in, changed, texts, a.lib.dataVersion())
	c.loadProjects(stale)
	c.indexProjects(&a.projectIdx, stale, a.lib.dataVersion(), &a.taskIndex)
	a.turnTexts.joinAll(replies, repliesHarnesses)
	c.loadLists(stale, c.belongTo(&a.projectIdx), a.turnTexts.shown)
	c.loadTracks(stale)
	a.found.forget()

	pomo, _ := a.ui.activePomodoro()
	c.loadPalette(themed, a.ui.settingBool("ui.project_theme", true), pomo)
	if keys, news := c.newKeys(changed, a.guide.applyMuxLeaderBindings(a.keysForThisVersion(ctx, c.list("binding")))); news {
		a.keymap.Reload(a.catalog, keys)
		a.bound.forget()
	}
}

// applyMuxLeaderBindings rewrites builtin default `ctrl+a ...` leader chords to the
// configured `mux.leader` setting without overriding custom user bindings or colliding
// with normal-mode single-key motions (such as `ctrl+b` page-up).
func (g *actionGuide) applyMuxLeaderBindings(records []domain.Record) []domain.Record {
	leader := g.ui.muxLeader()
	if leader == domain.DefaultMuxLeader {
		return records
	}
	const oldPrefix = domain.DefaultMuxLeader + " "
	liveIDs := map[string]bool{
		"bind.pane.live.zoom":        true,
		"bind.pane.live.detach":      true,
		"bind.pane.live.copy_mode":   true,
		"bind.pane.live.dictate":     true,
		"bind.pane.live.prompt_send": true,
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
	for _, b := range g.catalog.DefaultBindings() {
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
		if sp, ok := g.catalog.Get("pane.copy_mode"); ok && strings.HasPrefix(sp.DefaultKey, oldPrefix) {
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
	if a.ui.onPage(pageShow) && a.showRef().Kind == "project" {
		return a.showRef().ID
	}
	if a.ui.onPage(pageProject) && a.shownProject().ID != "" {
		return a.shownProject().ID
	}
	return a.ui.activeProject()
}

// listInputs is all that decides what is in the lists, besides the records.
type listInputs struct {
	search           string
	mode             domain.FilterModeSpec // how search matches; empty without a search
	tag              string
	project          string
	archived         bool
	replies          bool   // all replies of a turn joined
	repliesHarnesses string // harnesses that always show all intermediate replies

	keepUnassigned bool // a project also shows what is in no project
}

// sameLists compares all but what is only for turns.
func (in listInputs) sameLists(other listInputs) bool {
	in.replies, in.repliesHarnesses = other.replies, other.repliesHarnesses
	return reflect.DeepEqual(in, other)
}

func (in listInputs) sameTurns(other listInputs) bool {
	return in.replies == other.replies && in.repliesHarnesses == other.repliesHarnesses
}
func (in listInputs) searching() bool       { return in.search != "" }
func (in listInputs) inProject() bool       { return in.project != "" }
func (in listInputs) chosenProject() string { return in.project }
func (in listInputs) withArchived() bool    { return in.archived }
func (in listInputs) keepsUnassigned() bool { return in.keepUnassigned }

// filtered is whether a list of tasks can be another than the whole tree.
func (in listInputs) filtered() bool {
	return in.search != "" || in.tag != "" || in.project != "" || in.archived
}

func (in listInputs) query(l cachedList) domain.Query {
	return l.query(in.search, in.mode, in.tag, in.archived)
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

// staleLists compares with what the lists were made of. With an unchanged project filter, only
// kinds that can propagate project membership (or any link change) require rebuilding all lists.
func (c *dataCache) staleLists(in listInputs, changed store.Changes, texts bool, load int64) staleLists {
	projRebuild := in.inProject() && (changed.Kind("project", "task", "pane", "repo", "worktree", "checklist") || len(changed.Links()) > 0)
	reworded := texts || !in.sameTurns(c.from)
	stale := staleLists{
		all:     changed.Whole() || !in.sameLists(c.from) || projRebuild || in.searching() && changed.Kind("noun"),
		turns:   reworded,
		changed: changed,
	}
	if projRebuild || !in.sameLists(c.from) || in.searching() && changed.Kind("noun") {
		c.viewed++
	}
	if reworded {
		c.reworded++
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

// nounVersion moves when a page can get other records of these nouns, or other relations that start
// at one: by a write, which the store counts for each noun, or because the lists show others now.
// Without a noun it is about all of them.
func (c *dataCache) nounVersion(kinds ...string) int64 {
	version := c.viewed
	if len(kinds) == 0 || slices.Contains(kinds, "turn") {
		version += c.reworded
	}
	if c.stored != nil {
		version += c.stored.Version(kinds...)
	}
	return version
}

func (u *uiState) nounVersion(kinds ...string) int64 { return u.cache.nounVersion(kinds...) }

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

// shows is true when nothing was published since the lists were made. A frame does not wait for a
// write that is still being read: the window is drawn again when that is out.
func (c *dataCache) shows(search listSearch, project, themed string) bool {
	return c.epoch >= 0 && c.stored != nil && c.stored.UpToDate() && c.mainSearch == search && c.projectFilter == project && c.themeProjectID == themed
}

func (c *dataCache) showing(search listSearch, project, themed string) {
	c.mainSearch, c.projectFilter, c.themeProjectID = search, project, themed
}

// showFrom is the window that the lists are read from, which the pages read from too.
func (c *dataCache) showFrom(w *store.Window) { c.stored = w }

// readStore takes in what was written, and the records and relations that dots are made of.
// Those can be of any noun, whatever the filters of the page.
func (c *dataCache) readStore(ctx context.Context, st *store.Store) store.Changes {
	if c.stored == nil {
		c.stored = st.NewWindow()
	}
	if c.epoch < 0 { // somebody wants the lists anew
		c.viewed++
	}
	changed, err := c.stored.Show(ctx)
	c.epoch = c.stored.Number() // moves with an open write too, which the epoch does not know
	c.labels = map[domain.Ref]string{}
	c.dotLoadErr = ""
	if err != nil {
		c.dotLoadErr = err.Error()
	}
	c.dotRels = c.stored.Relations()
	if changed.Whole() {
		records := c.stored.List(domain.Query{})
		c.dotRecords, c.marked = make(map[domain.Ref]domain.Record, len(records)), domain.MarkedAmong(records...)
		for _, rec := range records {
			c.dotRecords[rec.Ref()] = rec
		}
	}
	for _, ref := range changed.Records() {
		c.marked -= domain.MarkedAmong(c.dotRecords[ref])
		if rec, ok := c.stored.Record(ref); ok && !rec.BoolProp("archived") {
			c.dotRecords[ref] = rec
			c.marked += domain.MarkedAmong(rec)
		} else {
			delete(c.dotRecords, ref)
		}
	}
	return changed
}

func (c *dataCache) takeSettings(changed store.Changes) {
	if changed.Kind("setting") {
		c.expire("setting")
	}
	c.load(settingsKey, "setting", func() []domain.Record { return c.stored.List(domain.Query{Kind: "setting", SortBy: "id"}) })
	if changed.Kind("noun") || changed.Kind(domain.FormFieldKind) {
		c.schemas = []domain.NounSchema{}
		for _, rec := range c.stored.List(domain.Query{Kind: "noun", SortBy: "id"}) {
			c.schemas = append(c.schemas, domain.ResolveFields(store.MergeBuiltinNounSchema(rec), c.stored.Record))
		}
	}
}

// loadProjects lists the projects, and which records are linked to them.
func (c *dataCache) loadProjects(stale staleLists) {
	if stale.of() || len(stale.records()) > 0 {
		c.counts = c.stored.Counts(c.from.withArchived())
	}
	if stale.of("project") {
		c.expire("project")
	}
	projects := c.load(projectsKey, "project", func() []domain.Record {
		return c.stored.List(domain.Query{Kind: "project", SortBy: "title", IncludeArchived: c.from.withArchived()})
	})
	if !stale.projectLinks() {
		return
	}
	projByID := make(map[string]domain.Record, len(projects))
	for _, p := range projects {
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
	idx.load(version, stale.projectLinks(), c.list(projectsKey), c.dotRecords, c.dotRels, tasks)
}

// loadTracks lists the tasks that lanes and runs track, the newest link first.
func (c *dataCache) loadTracks(stale staleLists) {
	if !stale.of("lane", "run") && !stale.linkedBy("tracks") {
		return
	}
	lanes, runs := c.list("lane"), c.list("run")
	shown := make(map[domain.Ref]bool, len(lanes)+len(runs))
	for _, group := range [][]domain.Record{lanes, runs} {
		for _, rec := range group {
			shown[rec.Ref()] = true
		}
	}
	c.tracks = domain.TracksOf(c.dotRels, func(ref domain.Ref) bool { return shown[ref] })
}

// loadPalette takes the colors of the theme, or of the theme of a project, with the tint of a
// timer that runs.
func (c *dataCache) loadPalette(project string, ofProject bool, pomo domain.Record) {
	themeName := c.settingString("ui.theme", "obsidian")
	if project != "" && ofProject {
		if rec, ok := c.find(projectsKey, project); ok {
			if theme := strings.TrimSpace(rec.StringProp("themeId")); theme != "" {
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

// newKeys gives the keys back when they are others than the keymap has.
func (c *dataCache) newKeys(changed store.Changes, keys []domain.Record) ([]domain.Record, bool) {
	if !changed.Whole() && slices.EqualFunc(c.keys, keys, sameRecord) {
		return nil, false
	}
	c.keys = keys
	return keys, true
}

// belongTo is whether a record shows with the project that the lists are for, and nil without one.
func (c *dataCache) belongTo(idx *projectIndex) func(domain.Record) bool {
	in := c.from
	if !in.inProject() {
		return nil
	}
	project := in.chosenProject()
	members := c.projectSet[project]
	return func(rec domain.Record) bool {
		return members[rec.Ref()] || idx.belongsTo(rec, project, in.keepsUnassigned())
	}
}

// followProject has the lists that are read on demand show what belongs to the project, by idx.
func (c *dataCache) followProject(idx *projectIndex) { c.belongs = c.belongTo(idx) }
