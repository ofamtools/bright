package app

import (
	"cmp"
	"context"
	"fmt"
	"sort"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/agents"
	"ofam.dev/mabuchii/internal/page/input"
	"ofam.dev/mabuchii/internal/page/picker"
)

// Encapsulated uiState setters owned by *uiState so scope switching never
// adds cross-receiver field accesses on uiState or dataCache.
func (u *uiState) setMuxLayout(layout string) {
	if layout != "" {
		u.muxLayout = layout
	}
}

func (u *uiState) setProjectFilter(id string) {
	u.activeProjectFilter = id
}

func (u *uiState) setTagFilter(tag string) {
	u.activeTagFilter = tag
}

// scopeEnabled reports whether first-class workspace scopes are enabled via
// setting `ui.scope_enabled` (defaults to true).
func (l *library) scopeEnabled() bool {
	if rec, ok := l.storedRecord(domain.Ref{Kind: "setting", ID: "ui.scope_enabled"}); ok {
		if v, exists := rec.Prop("value"); exists && v != nil {
			return domain.Truthy(v)
		}
	}
	return l.ui.settingBool("ui.scope_enabled", true)
}

// activeScopeRecord returns the currently active non-archived `scope` record, if any.
func (l *library) activeScopeRecord() (domain.Record, bool) {
	if !l.scopeEnabled() || l.store == nil {
		return domain.Record{}, false
	}
	activeID := ""
	if setting, ok := l.storedRecord(domain.Ref{Kind: "setting", ID: "scope.active"}); ok {
		activeID = strings.TrimSpace(setting.StringProp("value"))
	} else {
		activeID = strings.TrimSpace(l.ui.settingString("scope.active", ""))
	}
	if activeID != "" {
		if rec, ok := l.storedRecord(domain.Ref{Kind: "scope", ID: activeID}); ok && !rec.BoolProp("archived") {
			return rec, true
		}
	}
	for _, sc := range l.allScopes() {
		if sc.BoolProp("active") {
			return sc, true
		}
	}
	return domain.Record{}, false
}

// activeScopeSpec returns the parsed pure ScopeSpec for the currently active scope.
func (l *library) activeScopeSpec() (domain.ScopeSpec, bool) {
	rec, ok := l.activeScopeRecord()
	if !ok {
		return domain.ScopeSpec{}, false
	}
	spec := domain.ParseScope(rec)
	spec.Active = true
	return spec, true
}

func (l *library) allScopes() []domain.Record {
	if l.store == nil {
		return nil
	}
	showArchived := l.ui.settingBool("ui.show_archived", false)
	scopes, err := l.store.List(context.Background(), domain.Query{
		Kind:            "scope",
		IncludeArchived: showArchived,
	})
	if err != nil {
		return nil
	}
	sort.SliceStable(scopes, func(i, j int) bool {
		ai, aj := scopes[i].BoolProp("active"), scopes[j].BoolProp("active")
		if ai != aj {
			return ai
		}
		pi, pj := scopes[i].BoolProp("pinned"), scopes[j].BoolProp("pinned")
		if pi != pj {
			return pi
		}
		ti, tj := strings.ToLower(scopes[i].Title()), strings.ToLower(scopes[j].Title())
		if ti != tj {
			return ti < tj
		}
		return scopes[i].ID < scopes[j].ID
	})
	return scopes
}

// openScopePicker opens the fuzzy workspace scope picker (`scope.pick`, bound to `g w`)
// listing `(All / No Scope)`, every saved scope with bound counts and active badge,
// plus inline scope creation (`ctrl+s` / `alt+n` / `+ Create new scope…`).
func (a *App) openScopePicker() {
	if !a.lib.scopeEnabled() {
		a.ui.setStatus("Workspace scopes disabled (enable setting ui.scope_enabled)", true)
		return
	}
	scopes := a.lib.allScopes()
	activeRec, hasActive := a.lib.activeScopeRecord()

	allBadge := "ALL"
	allColor := "cyan"
	if !hasActive {
		allBadge = "active"
		allColor = "emerald"
	}
	items := make([]picker.Item, 0, len(scopes)+2)
	items = append(items, picker.Item{
		ID:     "",
		Label:  "(All / No Scope)",
		Badge:  allBadge,
		Detail: "Clear active scope and show all workspaces globally",
		Color:  allColor,
	})

	for _, sc := range scopes {
		spec := domain.ParseScope(sc)
		badge := fmt.Sprintf("%d bound", spec.BoundCount())
		if spec.Pinned {
			badge = "📌 " + badge
		}
		col := cmp.Or(spec.Color, domain.DefaultScopeColor)
		if hasActive && sc.ID == activeRec.ID {
			badge = "active"
			col = "emerald"
		}
		detail := spec.Summary()
		if spec.Description != "" {
			detail = detail + " · " + spec.Description
		}
		items = append(items, picker.Item{
			ID:     sc.ID,
			Label:  spec.Icon + " " + spec.Title,
			Badge:  badge,
			Detail: truncateTitle(detail, 54),
			Color:  col,
		})
	}

	items = append(items, picker.Item{
		ID:     "__new_scope__",
		Label:  "+ Create new scope…",
		Badge:  "new",
		Detail: "Create a workspace scope binding projects, tasks, panes & filters",
		Color:  "emerald",
	})

	a.openPicker(
		"Switch Workspace Scope (g w)",
		"Fuzzy search scopes ("+page.JoinHints(
			page.Hint("switch", "Enter"),
			page.Hint("create", defaultPickerCreateKey, defaultPickerCreateAltKey),
		)+")",
		items,
		func(it picker.Item) {
			if it.ID == "__new_scope__" {
				a.openCreateScopePrompt()
				return
			}
			a.switchScope(it.ID)
		},
	)
	a.enablePickerCreate("scope")
}

func (a *App) openCreateScopePrompt() {
	for _, sc := range a.ui.nounSchemas() {
		if sc.Kind == "scope" {
			a.createForm("scope")
			return
		}
	}
	a.openInput(input.Prompt{
		Title: "New Workspace Scope",
		Hint:  "Enter scope title · creates & activates workspace scope · Esc cancel",
	}, false, func(val string) {
		title := strings.TrimSpace(val)
		if title == "" || a.store == nil {
			return
		}
		rec, err := a.store.Create(context.Background(), "scope", "", map[string]any{
			"title":       title,
			"icon":        domain.DefaultScopeIcon,
			"color":       domain.DefaultScopeColor,
			"projectIds":  []string{},
			"taskIds":     []string{},
			"paneIds":     []string{},
			"sidePaneIds": []string{},
			"tags":        []string{},
			"tagMatch":    domain.ScopeTagMatchAny,
			"active":      false,
			"pinned":      false,
		})
		if err != nil {
			a.ui.setStatus("Create scope failed: "+err.Error(), true)
			return
		}
		a.switchScope(rec.ID)
	}, nil)
}

// switchScope snapshots the outgoing scope's workspace state (page, layout, filter),
// activates target scope ID (or clears to unscoped global view when id is empty),
// and applies the target scope's bound state cleanly across the app.
func (a *App) switchScope(id string) {
	id = strings.TrimSpace(id)
	if id != "" && !a.lib.scopeEnabled() {
		a.ui.setStatus("Workspace scopes disabled (enable setting ui.scope_enabled)", true)
		return
	}
	if a.store == nil {
		return
	}

	ctx := context.Background()
	curPage := scopeSnapshotPage(a.ui.currentPage())
	curLayout := strings.TrimSpace(a.ui.paneLayout())
	curFilter := strings.TrimSpace(a.searchBox().Text)

	// Persist outgoing scope's live workspace snapshot before switching.
	if prev, ok := a.lib.activeScopeRecord(); ok && prev.ID != id {
		snap := map[string]any{"filterQuery": curFilter}
		if curPage != "" {
			snap["defaultPage"] = curPage
		}
		if curLayout != "" {
			snap["layout"] = curLayout
		}
		_, _ = a.store.Patch(ctx, prev.Ref(), snap)
	}

	// Clearing to unscoped global view.
	if id == "" {
		if a.guide.hasCatalogAction("scope.clear") {
			if err := a.runAction("scope.clear", map[string]any{
				"prevPage":        curPage,
				"prevLayout":      curLayout,
				"prevFilterQuery": curFilter,
			}); err != nil {
				return
			}
		} else {
			a.lib.clearScopeInStore(ctx)
		}
		a.clearSearch()
		a.ui.setProjectFilter("")
		a.ui.setTagFilter("")
		a.reloadCache()
		a.ui.setStatus("Scope cleared — global view (g w to switch)", false)
		return
	}

	// Activating a target scope.
	if a.guide.hasCatalogAction("scope.use") {
		if err := a.runAction("scope.use", map[string]any{
			"id":              id,
			"prevPage":        curPage,
			"prevLayout":      curLayout,
			"prevFilterQuery": curFilter,
		}); err != nil {
			return
		}
	} else {
		if err := a.lib.activateScopeInStore(ctx, id); err != nil {
			a.ui.setStatus(err.Error(), true)
			return
		}
	}

	rec, err := a.stored(ctx, domain.Ref{Kind: "scope", ID: id})
	if err != nil {
		a.ui.setStatus("Scope not found: "+id, true)
		return
	}
	spec := domain.ParseScope(rec)

	// Apply saved layout when specified.
	if isValidScopeLayout(spec.Layout) {
		a.ui.setMuxLayout(spec.Layout)
		a.tell(pageAgents, agents.Unzoom())
	}

	// Apply single-project or tag-only fast filters; multi-entity scopes rely on scopeMatches.
	if len(spec.ProjectIDs) == 1 {
		a.ui.setProjectFilter(spec.ProjectIDs[0])
	} else {
		a.ui.setProjectFilter("")
	}
	if len(spec.Tags) == 1 && len(spec.ProjectIDs) == 0 && len(spec.TaskIDs) == 0 && len(spec.PaneIDs) == 0 && len(spec.SidePaneIDs) == 0 {
		a.ui.setTagFilter(spec.Tags[0])
	} else {
		a.ui.setTagFilter("")
	}

	// Switch to scope's saved page first so page-scoped search boxes receive FilterQuery.
	if targetPage, ok := resolveScopePageID(spec.DefaultPage); ok {
		a.switchPage(targetPage)
	}
	a.clearSearch()
	if spec.FilterQuery != "" {
		a.pasteSearch(spec.FilterQuery)
	}

	a.reloadCache()
	a.ui.setStatus(fmt.Sprintf("Scope -> %s %s (%s)", spec.Icon, spec.Title, spec.Summary()), false)
}

// scopeMatches reports whether rec belongs to the currently active workspace scope
// using the single universal domain.ScopeMatchesRecord predicate.
func (l *library) scopeMatches(rec domain.Record) bool {
	spec, ok := l.activeScopeSpec()
	if !ok {
		return true
	}
	projs := l.projectsForRecord(rec.Ref())
	linkedProjects := make([]string, 0, len(projs))
	for _, p := range projs {
		linkedProjects = append(linkedProjects, p.ID)
	}
	linkedTasks := l.linkedTaskIDs(rec.Ref())
	keepUnassigned := l.ui.settingBool("ui.project_filter_keep_unassigned", true)
	return domain.ScopeMatchesWithUnassigned(spec, rec, linkedProjects, linkedTasks, keepUnassigned)
}

func (g *actionGuide) hasCatalogAction(actionID string) bool {
	if g.catalog == nil || g.dispatcher == nil {
		return false
	}
	_, ok := g.catalog.Get(actionID)
	return ok
}

func (l *library) clearScopeInStore(ctx context.Context) {
	if scopes, err := l.store.List(ctx, domain.Query{Kind: "scope", IncludeArchived: true}); err == nil {
		for _, sc := range scopes {
			if sc.BoolProp("active") {
				_, _ = l.store.Patch(ctx, sc.Ref(), map[string]any{"active": false})
			}
		}
	}
	l.setScopeSettingInStore(ctx, "")
}

func (l *library) activateScopeInStore(ctx context.Context, id string) error {
	target, err := l.store.Get(ctx, domain.Ref{Kind: "scope", ID: id})
	if err != nil {
		return fmt.Errorf("scope %q not found", id)
	}
	if target.BoolProp("archived") {
		return fmt.Errorf("scope %s is archived", target.ID)
	}
	if scopes, err := l.store.List(ctx, domain.Query{Kind: "scope", IncludeArchived: true}); err == nil {
		for _, sc := range scopes {
			if sc.ID != target.ID && sc.BoolProp("active") {
				_, _ = l.store.Patch(ctx, sc.Ref(), map[string]any{"active": false})
			}
		}
	}
	if _, err := l.store.Patch(ctx, target.Ref(), map[string]any{"active": true}); err != nil {
		return err
	}
	l.setScopeSettingInStore(ctx, target.ID)
	return nil
}

func (l *library) setScopeSettingInStore(ctx context.Context, scopeID string) {
	ref := domain.Ref{Kind: "setting", ID: "scope.active"}
	if _, err := l.store.Get(ctx, ref); err == nil {
		_, _ = l.store.SetProperty(ctx, ref, "value", scopeID)
		return
	}
	_, _ = l.store.Upsert(ctx, "setting", "scope.active", map[string]any{
		"title":       "Active Workspace Scope",
		"value":       scopeID,
		"valueType":   "ref",
		"targetKind":  "scope",
		"category":    "tasks",
		"description": "Currently active scope record ID (empty for global unscoped view).",
	})
}

func scopeSnapshotPage(id pageID) string {
	switch id {
	case pageShow, pageCustom, pageExtension, pageRelease, pageProject, "":
		return ""
	default:
		return string(id)
	}
}

func isValidScopeLayout(layout string) bool {
	switch strings.ToLower(strings.TrimSpace(layout)) {
	case "grid", "columns", "stack", "focus":
		return true
	default:
		return false
	}
}

func resolveScopePageID(name string) (pageID, bool) {
	switch pageID(strings.ToLower(strings.TrimSpace(name))) {
	case pageFocus:
		return pageFocus, true
	case pageFeed:
		return pageFeed, true
	case pageAgents:
		return pageAgents, true
	case pageTasks:
		return pageTasks, true
	case pagePipelines:
		return pagePipelines, true
	case pageLanes:
		return pageLanes, true
	case pageData:
		return pageData, true
	case pageConfig:
		return pageConfig, true
	case pageQuestions:
		return pageQuestions, true
	case pageMyQuestions:
		return pageMyQuestions, true
	case pageToday:
		return pageToday, true
	case pageSchedules:
		return pageSchedules, true
	case pageCoordination:
		return pageCoordination, true
	case pageWhatsNew:
		return pageWhatsNew, true
	case pageQueues:
		return pageQueues, true
	case pageDirty:
		return pageDirty, true
	case pageWorktrees:
		return pageWorktrees, true
	case pageRepos:
		return pageRepos, true
	case pageBranches:
		return pageBranches, true
	case pageDashboard:
		return pageDashboard, true
	case pageUndoTree:
		return pageUndoTree, true
	case pageWrites:
		return pageWrites, true
	case pageReleases:
		return pageReleases, true
	case pageReleaseTiming:
		return pageReleaseTiming, true
	case pageQAReview:
		return pageQAReview, true
	case pageAgentTasks:
		return pageAgentTasks, true
	case pageFiles:
		return pageFiles, true
	case pageEditor:
		return pageEditor, true
	case pageReplay:
		return pageReplay, true
	case pageActivity:
		return pageActivity, true
	case pagePrompts:
		return pagePrompts, true
	case pageChecklists:
		return pageChecklists, true
	default:
		return "", false
	}
}
