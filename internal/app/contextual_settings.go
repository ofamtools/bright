package app

import (
	"cmp"
	"fmt"
	"slices"
	"sort"
	"strings"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/config"
	"ofam.dev/mabuchii/internal/page/form"
	"ofam.dev/mabuchii/internal/page/picker"
)

const (
	contextualToggleScopeID      = "__contextual_toggle_scope__"
	contextualOpenConfigSettings = "__contextual_open_config_settings__"
	contextualEditRecordChoiceID = "__contextual_edit_record__"
	contextualNounPrefix         = "__contextual_noun__:"
)

// contextualSetting pairs a setting record with its resolved scope badge and sort rank.
type contextualSetting struct {
	Record   domain.Record
	Scope    string
	Priority int
}

var pageSettingPrefixes = map[string][]string{
	"tasks":      {"ui.tasks_", "task.", "tasks."},
	"feed":       {"ui.feed_", "feed.", "ui.reply_", "ui.expand_modal_"},
	"data":       {"ui.data_", "data."},
	"questions":  {"ui.questions_", "questions.", "question.", "ui.decisions_"},
	"agents":     {"ui.agents_", "ui.pane_", "agent.", "mux."},
	"pipelines":  {"ui.pipelines_", "pipeline.", "pipelines."},
	"lanes":      {"ui.lanes_", "lane.", "lanes."},
	"focus":      {"ui.focus_", "focus.", "summary."},
	"show":       {"ui.show_", "show."},
	"config":     {"ui.config_", "config.", "input."},
	"today":      {"ui.today_", "today."},
	"checklists": {"ui.checklists_", "checklist.", "checklists."},
	"schedules":  {"ui.schedule_", "schedule.", "schedules."},

	"coordination":  {"ui.coordination_"},
	"editor":        {"editor."},
	"whatsnew":      {"ui.whatsnew_", "whatsnew."},
	"branches":      {"ui.branches_", "branches."},
	"flat_branches": {"ui.flat_branches_"},
	"prs":           {"ui.prs_", "prs.", "gh."},
	"noise":         {"ui.noise_", "noise.", "prs.", "gh."},
}

var pageSettingCategories = map[string][]string{
	"tasks":      {"tasks"},
	"feed":       {"feed"},
	"data":       {"data"},
	"questions":  {"questions"},
	"agents":     {"agents", "multiplexer"},
	"pipelines":  {"pipelines"},
	"focus":      {"focus", "summary"},
	"show":       {"show"},
	"config":     {"config", "input"},
	"today":      {"today"},
	"checklists": {"checklists", "layout"},
	"schedules":  {"schedules"},
}

var pageSettingExtras = map[string][]string{
	"data":      {"ui.show_archived", "ui.table_auto_expand_col"},
	"questions": {"ui.artifacts_by_kind"},
	"focus":     {"ui.dot_style", "ui.dot_layout", "ui.dot_order", "ui.dot_props", "ui.dot_max", "ui.dot_scroll_margin"},
	"show":      {form.LayoutSetting, "ui.dot_style", "ui.dot_layout", "ui.dot_order", "ui.dot_props", "ui.dot_max", "ui.project_theme", "ui.artifacts_by_kind", "ui.show_archived", domain.ReleaseOnRecordsSetting},
	"config":    {"ui.theme", "ui.enum_widget", form.LayoutSetting, "ui.modal_filter_mode", "ui.search_style", "ui.filter_highlight", "ui.contextual_settings", "ui.table_auto_expand_col"},
}

var pageRenderedNouns = map[string][]string{
	"tasks":      {"task", "lane", "pane", "turn"},
	"agents":     {"pane", "task"},
	"questions":  {"decision", "question"},
	"pipelines":  {"pipeline", "run", "step"},
	"lanes":      {"lane"},
	"releases":   {"release", "release_part"},
	"release":    {"release", "release_part", "change"},
	"feed":       {"turn", "pane", "summary_report"},
	"focus":      {"task", "pane", "decision", "summary_report"},
	"today":      {"task", "document", "pomodoro"},
	"checklists": {"checklist", "checklist_item"},
	"schedules":  {"schedule", "pomodoro", "pipeline"},
	"data":       {"noun", "task", "project"},
	"config":     {"setting", "binding", "noun", "view", "harness"},
	"show":       {"view", "noun"},

	"coordination":  {"lane", "worktree", "repo", "pane"},
	"whatsnew":      {"change"},
	"my_questions":  {"question"},
	"dirty":         {"worktree", "repo", "lane", "pane"},
	"worktrees":     {"worktree", "repo", "lane", "pane"},
	"repos":         {"repo", "worktree", "lane", "pane"},
	"branches":      {"repo", "worktree"},
	"flat_branches": {"repo", "worktree", "lane"},
}

// renderedNounSchemasForPage returns the ordered, deduplicated noun schemas rendered on
// pageName, always including focusedKind when present in schemas.
func renderedNounSchemasForPage(schemas []domain.NounSchema, pageName, focusedKind string) []domain.NounSchema {
	byKind := make(map[string]domain.NounSchema, len(schemas))
	for _, sc := range schemas {
		k := strings.ToLower(strings.TrimSpace(sc.Kind))
		if k != "" {
			byKind[k] = sc
		}
	}
	pg := strings.ToLower(strings.TrimSpace(pageName))
	fk := strings.ToLower(strings.TrimSpace(focusedKind))

	seen := make(map[string]bool)
	out := make([]domain.NounSchema, 0, len(pageRenderedNouns[pg])+1)
	addKind := func(kind string) {
		k := strings.ToLower(strings.TrimSpace(kind))
		if k == "" || seen[k] {
			return
		}
		sc, ok := byKind[k]
		if !ok {
			return
		}
		seen[k] = true
		out = append(out, sc)
	}
	for _, kind := range pageRenderedNouns[pg] {
		addKind(kind)
	}
	if fk != "" {
		addKind(fk)
	}
	return out
}

func settingHasPrefix(id string, prefixes []string) bool {
	lower := strings.ToLower(id)
	for _, p := range prefixes {
		if strings.HasPrefix(lower, p) {
			return true
		}
	}
	return false
}

func settingExplicitScopeMatches(rec domain.Record, pageName, focusedKind string) bool {
	for _, prop := range []string{"page", "scope"} {
		for _, tok := range strings.FieldsFunc(strings.ToLower(rec.StringProp(prop)), func(r rune) bool {
			return r == ',' || r == ' ' || r == '|'
		}) {
			if tok != "" && (tok == pageName || (focusedKind != "" && tok == focusedKind)) {
				return true
			}
		}
	}
	if pageName != "" && rec.HasTag(pageName) {
		return true
	}
	if focusedKind != "" && rec.HasTag(focusedKind) {
		return true
	}
	return false
}

func settingMatchesPageRule(rec domain.Record, pageName, focusedKind string) bool {
	if settingHasPrefix(rec.ID, pageSettingPrefixes[pageName]) {
		return true
	}
	if slices.Contains(pageSettingExtras[pageName], rec.ID) {
		return true
	}
	cat := strings.ToLower(strings.TrimSpace(rec.StringProp("category")))
	if cat != "" && slices.Contains(pageSettingCategories[pageName], cat) {
		return true
	}
	if focusedKind == "project" && (strings.HasPrefix(rec.ID, "project.") || rec.ID == "ui.project_theme" || cat == "projects") {
		return true
	}
	return false
}

// isOtherPageSpecificSetting reports whether a `ui.*` setting belongs specifically
// to a different page so it stays out of the default contextual slice unless showAll is on.
func isOtherPageSpecificSetting(rec domain.Record, currentPage string) bool {
	for pg, prefixes := range pageSettingPrefixes {
		if pg == currentPage {
			continue
		}
		if settingHasPrefix(rec.ID, prefixes) {
			return true
		}
	}
	return false
}

// contextualSettingsForPage filters and ranks setting records for the currently
// visible page/view behind the modal, plus global `ui.*` settings.
func contextualSettingsForPage(settings []domain.Record, pageName, focusedKind string, showAll bool) ([]contextualSetting, int) {
	pg := strings.ToLower(strings.TrimSpace(pageName))
	fk := strings.ToLower(strings.TrimSpace(focusedKind))
	out := make([]contextualSetting, 0, len(settings))
	for _, rec := range settings {
		switch {
		case pg != "" && settingExplicitScopeMatches(rec, pg, fk):
			out = append(out, contextualSetting{Record: rec, Scope: pg, Priority: 0})
		case pg != "" && settingMatchesPageRule(rec, pg, fk):
			out = append(out, contextualSetting{Record: rec, Scope: pg, Priority: 1})
		case strings.HasPrefix(strings.ToLower(rec.ID), "ui.") && !isOtherPageSpecificSetting(rec, pg):
			out = append(out, contextualSetting{Record: rec, Scope: "global", Priority: 2})
		case showAll:
			scope := cmp.Or(strings.TrimSpace(rec.StringProp("category")), "other")
			out = append(out, contextualSetting{Record: rec, Scope: scope, Priority: 3})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Priority != out[j].Priority {
			return out[i].Priority < out[j].Priority
		}
		return out[i].Record.ID < out[j].Record.ID
	})
	return out, len(settings)
}

func contextualSettingBadge(rec domain.Record) (badge, color string) {
	spec, view := domain.SettingValueView(rec, nil)
	return view.Badge(spec)
}

// openContextualSettingsModal opens the reusable picker/form modal showing settings
// relevant to the active page (plus global ui.* settings), with inline bool toggling,
// nested choice/form editing that returns here on save or cancel, and a toggle to show all settings.
func (a *App) openContextualSettingsModal(pageOverride string, showAll bool) {
	a.openContextualSettingsModalWithInsert(pageOverride, showAll, true)
}

func (a *App) openContextualSettingsModalWithInsert(pageOverride string, showAll, startInsert bool) {
	pageName := cmp.Or(strings.TrimSpace(pageOverride), string(a.ui.currentPage()))
	focusedKind := ""
	if rec, ok := a.focusedRecord(); ok {
		focusedKind = rec.Kind
	}
	if !showAll && pageOverride == "" && !a.ui.settingBool("ui.contextual_settings", true) {
		showAll = true
	}

	buildItems := func() []picker.Item {
		allSettings := slices.Collect(a.lib.cachedRecords("setting"))
		scoped, total := contextualSettingsForPage(allSettings, pageName, focusedKind, showAll)
		renderedNouns := renderedNounSchemasForPage(a.ui.cachedSchemas(), pageName, focusedKind)
		items := make([]picker.Item, 0, len(scoped)+len(renderedNouns)+2)
		for _, cs := range scoped {
			badge, col := contextualSettingBadge(cs.Record)
			detail := fmt.Sprintf("[%s] %s", cs.Scope, cs.Record.ID)
			if desc := strings.TrimSpace(cs.Record.StringProp("description")); desc != "" {
				detail += " · " + desc
			}
			items = append(items, picker.Item{ID: cs.Record.ID, Label: cs.Record.Title(), Badge: badge, Detail: detail, Color: col})
		}
		for _, sc := range renderedNouns {
			icon, plural := cmp.Or(strings.TrimSpace(sc.Icon), "◈"), cmp.Or(strings.TrimSpace(sc.Plural), sc.Kind)
			badge := "schema"
			if strings.EqualFold(sc.Kind, focusedKind) {
				badge = "focused schema"
			}
			detail := fmt.Sprintf("[Rendered Noun Schemas] noun:%s · %d props", sc.Kind, len(sc.Properties))
			if desc := strings.TrimSpace(sc.Description); desc != "" {
				detail += " · " + desc
			}
			items = append(items, picker.Item{ID: contextualNounPrefix + sc.Kind, Label: fmt.Sprintf("%s %s (%s)", icon, plural, sc.Kind), Badge: badge, Detail: detail, Color: cmp.Or(strings.TrimSpace(sc.Color), "violet")})
		}
		if showAll {
			items = append(items, picker.Item{ID: contextualToggleScopeID, Label: fmt.Sprintf("Filter to %s settings only", cmp.Or(pageName, "page")), Badge: "scope", Detail: "Hide settings belonging to other pages", Color: "cyan"})
		} else {
			items = append(items, picker.Item{ID: contextualToggleScopeID, Label: fmt.Sprintf("Show all settings (%d total)", total), Badge: "all", Detail: "Include settings from every page and subsystem", Color: "violet"})
		}
		return append(items, picker.Item{ID: contextualOpenConfigSettings, Label: "Open Config -> Settings", Badge: "tab", Detail: "Jump to the full Settings table on the Config page", Color: "blue"})
	}

	title := fmt.Sprintf("Settings · %s", cmp.Or(pageName, "global"))
	if showAll {
		title = fmt.Sprintf("Settings · All (%s first)", cmp.Or(pageName, "global"))
	}
	a.openPickerWith(picker.Ask{
		Title:    title,
		Hint:     "enter toggle bool / pick enum / edit setting or noun schema · / filter · esc close",
		Items:    buildItems(),
		Insert:   startInsert,
		KeepOpen: true,
		Reload:   buildItems,
	}, false, false, func(it picker.Item) {
		switch it.ID {
		case contextualToggleScopeID:
			a.closePicker()
			a.openContextualSettingsModalWithInsert(pageName, !showAll, false)
		case contextualOpenConfigSettings:
			a.closePicker()
			a.openHostedPage(pageConfig, config.Tab(3))
			a.ui.setStatus("Config -> Settings", false)
		default:
			if kind, ok := strings.CutPrefix(it.ID, contextualNounPrefix); ok {
				a.openContextualNounSchema(kind)
				return
			}
			if rec, ok := a.recordByRef(domain.Ref{Kind: "setting", ID: it.ID}); ok {
				a.activateContextualSetting(rec)
			}
		}
	})
}

func (a *App) openContextualNounSchema(kind string) {
	ref := domain.Ref{Kind: "noun", ID: strings.TrimSpace(kind)}
	rec, ok := a.recordByRef(ref)
	if !ok {
		a.ui.setStatus("Noun schema not found: "+ref.String(), true)
		return
	}
	a.openRecordFormDialog(rec, true)
}

func (a *App) activateContextualSetting(rec domain.Record) {
	spec, view := domain.SettingValueView(rec, nil)
	switch domain.ResolveControl(spec, view) {
	case domain.ControlToggle:
		nextVal := view.Now != "on"
		if err := a.runAction("record.set", map[string]any{"kind": "setting", "id": rec.ID, "key": "value", "value": nextVal}); err != nil {
			a.ui.setStatus(err.Error(), true)
			return
		}
		a.refreshRevealedPicker()
		a.ui.setStatus(fmt.Sprintf("%s -> %v", rec.Title(), nextVal), false)
	case domain.ControlChoice:
		a.openContextualSettingChoices(rec, view)
	default:
		a.openRecordFormDialog(rec, true)
	}
}

func (a *App) openContextualSettingChoices(rec domain.Record, view domain.ValueView) {
	items := make([]picker.Item, 0, len(view.Choices)+1)
	for _, opt := range view.Choices {
		badge, col := "enum", opt
		if opt == view.Now {
			badge, col = "current", "emerald"
		}
		items = append(items, picker.Item{ID: opt, Label: opt, Badge: badge, Color: col})
	}
	items = append(items, picker.Item{ID: contextualEditRecordChoiceID, Label: "Edit full setting record…", Badge: "form", Detail: "Open universal form with all setting properties", Color: "cyan"})
	a.openPickerWith(picker.Ask{
		Title:  fmt.Sprintf("Set %s", cmp.Or(rec.Title(), rec.ID)),
		Hint:   "enter pick value · esc back",
		Items:  items,
		Insert: true,
	}, true, true, func(it picker.Item) {
		if it.ID == contextualEditRecordChoiceID {
			a.openRecordFormDialog(rec, true)
			return
		}
		if err := a.runAction("record.set", map[string]any{"kind": "setting", "id": rec.ID, "key": "value", "value": it.ID}); err != nil {
			a.ui.setStatus(err.Error(), true)
			return
		}
		a.refreshRevealedPicker()
		a.ui.setStatus(fmt.Sprintf("%s -> %s", cmp.Or(rec.Title(), rec.ID), it.ID), false)
	})
}

func (a *App) execContextualSettings(args map[string]any) (dispatch.Result, error) {
	pageArg := strings.TrimSpace(domain.FormatValue(args["page"]))
	showAll := domain.Truthy(args["all"])
	a.openContextualSettingsModal(pageArg, showAll)
	label := cmp.Or(pageArg, string(a.ui.currentPage()))
	return dispatch.Result{Message: "Contextual settings · " + label}, nil
}
