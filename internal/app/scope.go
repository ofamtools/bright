package app

import (
	"cmp"
	"context"
	"fmt"
	"sort"
	"strings"

	"bright/internal/domain"
	"bright/internal/page/agents"
	"bright/internal/page/input"
	"bright/internal/page/picker"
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
func (a *App) scopeEnabled() bool {
	if rec, ok := a.storedRecord(domain.Ref{Kind: "setting", ID: "ui.scope_enabled"}); ok {
		if v, exists := rec.Prop("value"); exists && v != nil {
			return domain.Truthy(v)
		}
	}
	return a.settingBool("ui.scope_enabled", true)
}

// activeScopeRecord returns the currently active non-archived `scope` record, if any.
func (a *App) activeScopeRecord() (domain.Record, bool) {
	if !a.scopeEnabled() || a.store == nil {
		return domain.Record{}, false
	}
	activeID := ""
	if setting, ok := a.storedRecord(domain.Ref{Kind: "setting", ID: "scope.active"}); ok {
		activeID = strings.TrimSpace(setting.StringProp("value"))
	} else {
		activeID = strings.TrimSpace(a.ui.settingString("scope.active", ""))
	}
	if activeID != "" {
		if rec, ok := a.storedRecord(domain.Ref{Kind: "scope", ID: activeID}); ok && !rec.BoolProp("archived") {
			return rec, true
		}
	}
	for _, sc := range a.allScopes() {
		if sc.BoolProp("active") {
			return sc, true
		}
	}
	return domain.Record{}, false
}

// activeScopeSpec returns the parsed pure ScopeSpec for the currently active scope.
func (a *App) activeScopeSpec() (domain.ScopeSpec, bool) {
	rec, ok := a.activeScopeRecord()
	if !ok {
		return domain.ScopeSpec{}, false
	}
	spec := domain.ParseScope(rec)
	spec.Active = true
	return spec, true
}

func (a *App) allScopes() []domain.Record {
	if a.store == nil {
		return nil
	}
	showArchived := a.settingBool("ui.show_archived", false)
	scopes, err := a.store.List(context.Background(), domain.Query{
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
	if !a.scopeEnabled() {
		a.setStatus("Workspace scopes disabled (enable setting ui.scope_enabled)", true)
		return
	}
	scopes := a.allScopes()
	activeRec, hasActive := a.activeScopeRecord()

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
		"Fuzzy search scopes (Enter switch · ctrl+s/alt+n create)",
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
	for _, sc := range a.nounSchemas() {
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
			a.setStatus("Create scope failed: "+err.Error(), true)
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
	if id != "" && !a.scopeEnabled() {
		a.setStatus("Workspace scopes disabled (enable setting ui.scope_enabled)", true)
		return
	}
	if a.store == nil {
		return
	}

	ctx := context.Background()
	curPage := scopeSnapshotPage(a.ui.currentPage())
	curLayout := strings.TrimSpace(a.paneLayout())
	curFilter := strings.TrimSpace(a.searchBox().Text)

	// Persist outgoing scope's live workspace snapshot before switching.
	if prev, ok := a.activeScopeRecord(); ok && prev.ID != id {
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
		if a.hasCatalogAction("scope.clear") {
			if err := a.runAction("scope.clear", map[string]any{
				"prevPage":        curPage,
				"prevLayout":      curLayout,
				"prevFilterQuery": curFilter,
			}); err != nil {
				return
			}
		} else {
			a.clearScopeInStore(ctx)
		}
		a.clearSearch()
		a.ui.setProjectFilter("")
		a.ui.setTagFilter("")
		a.reloadCache()
		a.setStatus("Scope cleared — global view (g w to switch)", false)
		return
	}

	// Activating a target scope.
	if a.hasCatalogAction("scope.use") {
		if err := a.runAction("scope.use", map[string]any{
			"id":              id,
			"prevPage":        curPage,
			"prevLayout":      curLayout,
			"prevFilterQuery": curFilter,
		}); err != nil {
			return
		}
	} else {
		if err := a.activateScopeInStore(ctx, id); err != nil {
			a.setStatus(err.Error(), true)
			return
		}
	}

	rec, err := a.store.Get(ctx, domain.Ref{Kind: "scope", ID: id})
	if err != nil {
		a.setStatus("Scope not found: "+id, true)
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
	a.setStatus(fmt.Sprintf("Scope -> %s %s (%s)", spec.Icon, spec.Title, spec.Summary()), false)
}

// scopeMatches reports whether rec belongs to the currently active workspace scope
// using the single universal domain.ScopeMatchesRecord predicate.
func (a *App) scopeMatches(rec domain.Record) bool {
	spec, ok := a.activeScopeSpec()
	if !ok {
		return true
	}
	projs := a.projectsForRecord(rec.Ref())
	linkedProjects := make([]string, 0, len(projs))
	for _, p := range projs {
		linkedProjects = append(linkedProjects, p.ID)
	}
	linkedTasks := a.linkedTaskIDs(rec.Ref())
	return domain.ScopeMatchesRecord(spec, rec, linkedProjects, linkedTasks)
}

func (a *App) hasCatalogAction(actionID string) bool {
	if a.catalog == nil || a.dispatcher == nil {
		return false
	}
	_, ok := a.catalog.Get(actionID)
	return ok
}

func (a *App) clearScopeInStore(ctx context.Context) {
	if scopes, err := a.store.List(ctx, domain.Query{Kind: "scope", IncludeArchived: true}); err == nil {
		for _, sc := range scopes {
			if sc.BoolProp("active") {
				_, _ = a.store.Patch(ctx, sc.Ref(), map[string]any{"active": false})
			}
		}
	}
	a.setScopeSettingInStore(ctx, "")
}

func (a *App) activateScopeInStore(ctx context.Context, id string) error {
	target, err := a.store.Get(ctx, domain.Ref{Kind: "scope", ID: id})
	if err != nil {
		return fmt.Errorf("scope %q not found", id)
	}
	if target.BoolProp("archived") {
		return fmt.Errorf("scope %s is archived", target.ID)
	}
	if scopes, err := a.store.List(ctx, domain.Query{Kind: "scope", IncludeArchived: true}); err == nil {
		for _, sc := range scopes {
			if sc.ID != target.ID && sc.BoolProp("active") {
				_, _ = a.store.Patch(ctx, sc.Ref(), map[string]any{"active": false})
			}
		}
	}
	if _, err := a.store.Patch(ctx, target.Ref(), map[string]any{"active": true}); err != nil {
		return err
	}
	a.setScopeSettingInStore(ctx, target.ID)
	return nil
}

func (a *App) setScopeSettingInStore(ctx context.Context, scopeID string) {
	ref := domain.Ref{Kind: "setting", ID: "scope.active"}
	if _, err := a.store.Get(ctx, ref); err == nil {
		_, _ = a.store.SetProperty(ctx, ref, "value", scopeID)
		return
	}
	_, _ = a.store.Upsert(ctx, "setting", "scope.active", map[string]any{
		"title":       "Active Workspace Scope",
		"value":       scopeID,
		"valueType":   "ref",
		"targetKind":  "scope",
		"category":    "workspace",
		"description": "Currently active scope record ID (empty for global unscoped view).",
	})
}

func scopeSnapshotPage(id pageID) string {
	switch id {
	case pageShow, pageCustom, pageRelease, "":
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
	case pageReleases:
		return pageReleases, true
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
