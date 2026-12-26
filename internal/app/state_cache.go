package app

import (
	"context"
	"maps"
	"slices"
	"sort"
	"strings"

	"bright/internal/domain"
	"bright/internal/mux"
	"bright/internal/render"
	"bright/internal/vt"
)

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
	search := a.listSearch()
	projFilter := a.ui.activeProjectFilter
	themeProjID := projFilter
	if a.ui.page == pageShow {
		if ref := a.showRef(); ref.Kind == "project" {
			themeProjID = ref.ID
		}
	}
	if !a.turnTexts.news() && a.ui.cache.epoch == ep && a.ui.cache.mainSearch == search &&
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
	c.projectFilter = projFilter
	c.themeProjectID = themeProjID

	tagFilter := a.ui.activeTagFilter
	c.settings, _ = a.store.List(ctx, domain.Query{Kind: "setting", SortBy: "id"})
	c.mainSearch = a.listSearch() // the setting for the mode may be another one now
	searchQ, mode := a.pageSearch(), a.filterModeFor("*")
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
	a.ui.loadProjectIndex(&a.projectIdx, a.taskIndex.version(), &a.taskIndex)

	c.tasks, _ = a.store.List(ctx, domain.Query{Kind: "task", Search: searchQ, Mode: mode, Tag: tagFilter, IncludeArchived: showArchived})
	a.turnTexts.joinAll(a.settingBool(domain.AllRepliesSetting, false))
	c.setTurns(a.shownTurns(ctx, domain.Query{Kind: "turn", Search: searchQ, Mode: mode, Tag: tagFilter, IncludeArchived: showArchived}))
	c.pipelines, _ = a.store.List(ctx, domain.Query{Kind: "pipeline", Search: searchQ, Mode: mode, IncludeArchived: showArchived})
	c.steps, _ = a.store.List(ctx, domain.Query{Kind: "step", IncludeArchived: showArchived})
	c.runs, _ = a.store.List(ctx, domain.Query{Kind: "run", IncludeArchived: showArchived})
	c.prs, _ = a.store.List(ctx, domain.Query{Kind: "pr", Tag: tagFilter, IncludeArchived: showArchived})
	c.slackMsgs, _ = a.store.List(ctx, domain.Query{Kind: "slack_message", Tag: tagFilter, IncludeArchived: showArchived})
	c.videos, _ = a.store.List(ctx, domain.Query{Kind: "video", Tag: tagFilter, IncludeArchived: showArchived})
	c.links, _ = a.store.List(ctx, domain.Query{Kind: "link", Tag: tagFilter, IncludeArchived: showArchived})
	c.documents, _ = a.store.List(ctx, domain.Query{Kind: "document", Tag: tagFilter, IncludeArchived: showArchived})
	ctxRecs, _ := a.store.List(ctx, domain.Query{Kind: "context", Tag: tagFilter, IncludeArchived: showArchived})
	dirRecs, _ := a.store.List(ctx, domain.Query{Kind: "dir", Tag: tagFilter, IncludeArchived: showArchived})
	fileRecs, _ := a.store.List(ctx, domain.Query{Kind: "file", Tag: tagFilter, IncludeArchived: showArchived})
	c.setProjectExtras(ctxRecs, dirRecs)
	c.setFiles(fileRecs)
	c.snippets, _ = a.store.List(ctx, domain.Query{Kind: "snippet", Tag: tagFilter, IncludeArchived: showArchived})
	c.questions, _ = a.store.List(ctx, domain.Query{Kind: "question", Tag: tagFilter, IncludeArchived: showArchived})
	c.decisions, _ = a.store.List(ctx, domain.Query{Kind: "decision", Tag: tagFilter, IncludeArchived: showArchived})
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
	checklistRecs, _ := a.store.List(ctx, domain.Query{Kind: "checklist", Tag: tagFilter, IncludeArchived: showArchived})
	checklistItemRecs, _ := a.store.List(ctx, domain.Query{Kind: "checklist_item", Tag: tagFilter, IncludeArchived: showArchived})
	c.setChecklists(checklistRecs, checklistItemRecs)

	c.lanes, _ = a.store.List(ctx, domain.Query{Kind: "lane", IncludeArchived: showArchived})
	c.worktrees, _ = a.store.List(ctx, domain.Query{Kind: "worktree", IncludeArchived: showArchived})
	c.savedPanes, _ = a.store.List(ctx, domain.Query{Kind: "pane", IncludeArchived: showArchived})
	c.filterByProject(projFilter, func(r domain.Record) bool {
		return a.projectIdx.belongsTo(r, projFilter)
	})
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
	a.keymap.Reload(a.catalog, a.keysForThisVersion(ctx, c.bindings))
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
	for _, kind := range []string{"decision", "question"} {
		for q := range a.cachedRecords(kind) {
			if domain.NeedsAnswer(q) {
				n++
			}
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
	waiting := len(a.paneMessages(p.ID))
	if waiting > 0 {
		live.Props["waitingMessages"] = waiting
	}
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
	if waiting > 0 {
		merged.Props["waitingMessages"] = waiting
	}
	if strings.TrimSpace(merged.StringProp("title")) == "" {
		merged.Props["title"] = p.Title
	}
	if strings.TrimSpace(merged.StringProp("taskId")) == "" && p.TaskID != "" {
		merged.Props["taskId"] = p.TaskID
	}
	for _, k := range []string{"harness", "model", "command", "cwd"} {
		if strings.TrimSpace(merged.StringProp(k)) == "" && live.StringProp(k) != "" {
			merged.Props[k] = live.StringProp(k)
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

// isPaneAliveForFeed reports whether paneID currently has a living (non-exited) process.
func (a *App) isPaneAliveForFeed(paneID string) bool {
	return paneID == "" || slices.Contains(a.alivePanes(), paneID)
}

// alivePanes are the panes with a living process, sorted. The list of the multiplexer has
// every pane that runs, and the daemon's client keeps it in memory, so this never asks the
// daemon. Mux.Get would, for each pane that is not in the list.
func (a *App) alivePanes() []string {
	if a.mux == nil {
		return a.ui.savedAlivePanes()
	}
	var out []string
	for _, p := range a.mux.List() {
		if p.Alive && p.Status != "exited" {
			out = append(out, p.ID)
		}
	}
	slices.Sort(out)
	return out
}

// savedAlivePanes are the panes that ran when they were saved, for an app without panes of
// its own. A page's list of panes says more than the other loaded records.
func (u *uiState) savedAlivePanes() []string {
	alive := map[string]bool{}
	for _, list := range [][]domain.Record{u.recordsOf("pane"), u.cache.savedPanes} {
		for _, p := range list {
			on, known := p.Props["alive"].(bool)
			st := p.StringProp("runStatus")
			alive[p.ID] = (on || !known) && st != "" && st != "exited"
		}
	}
	maps.DeleteFunc(alive, func(_ string, on bool) bool { return !on })
	return slices.Sorted(maps.Keys(alive))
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
	for _, kind := range []string{"decision", "question"} {
		for q := range a.cachedRecords(kind) {
			if match(q) {
				out = append(out, q)
			}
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
	for sv := range a.cachedRecords("service") {
		if match(sv) {
			out = append(out, sv)
		}
	}
	for _, v := range a.ui.cache.videos {
		if match(v) {
			out = append(out, v)
		}
	}
	sortPinnedStarredFirst(out)
	return out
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
