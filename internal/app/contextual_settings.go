package app

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/config"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/settings"
)

const (
	contextualToggleScopeID      = "__contextual_toggle_scope__"
	contextualOpenConfigSettings = "__contextual_open_config_settings__"
	contextualEditRecordChoiceID = "__contextual_edit_record__"
	contextualNounPrefix         = "__contextual_noun__:"
)

// contextualSetting pairs a setting record with its resolved scope badge and sort rank.
type contextualSetting = settings.Contextual

var pageRenderedNouns = map[string][]string{
	"tasks":          {"task", "lane", "pane", "turn"},
	"agents":         {"pane", "task"},
	"questions":      {"decision", "question"},
	"pipelines":      {"pipeline", "run", "step"},
	"lanes":          {"lane"},
	"releases":       {"release", "release_part"},
	"release_timing": {"release", "release_part", "run"},
	"qa_review":      {"qa_review"},
	"agent_tasks":    {"agent_task"},
	"release":        {"release", "release_part", "change"},
	"feed":           {"turn", "pane", "summary_report"},
	"focus":          {"task", "pane", "decision", "summary_report"},
	"today":          {"task", "document", "pomodoro"},
	"checklists":     {"checklist", "checklist_item"},
	"schedules":      {"schedule", "pomodoro", "pipeline"},
	"data":           {"noun", "task", "project"},
	"config":         {"setting", "binding", "noun", "view", "harness"},
	"show":           {"view", "noun"},

	"coordination":  {"lane", "worktree", "repo", "pane"},
	"whatsnew":      {"change"},
	"my_questions":  {"question"},
	"dirty":         {"worktree", "repo", "lane", "pane"},
	"worktrees":     {"worktree", "repo", "lane", "pane"},
	"repos":         {"repo", "worktree", "lane", "pane"},
	"branches":      {"repo", "worktree"},
	"flat_branches": {"repo", "worktree", "lane"},
	"usage":         {"provider_usage"},
	"dashboard":     {"agent_task", "turn", "question", "task", "pane", "lane", "run", "link", "prompt", "checklist", "checklist_item"},
	"sandbox":       {"binding", "mode"},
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

// contextualSettingsForPage filters and ranks setting records for the currently
// visible page/view behind the modal, plus global `ui.*` settings.
func contextualSettingsForPage(all []domain.Record, pageName, focusedKind string, showAll bool) ([]contextualSetting, int) {
	return settings.ForPage(all, pageName, focusedKind, showAll)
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

func contextualSettingGroupMeta(cs contextualSetting, pageName, focusedKind string) (group, subtitle, ring, tone string) {
	pg := strings.ToLower(strings.TrimSpace(pageName))
	fk := strings.ToLower(strings.TrimSpace(focusedKind))
	sc := strings.ToLower(strings.TrimSpace(cs.Scope))
	switch {
	case fk != "" && fk != pg && sc == fk && cs.Priority <= 1:
		return titleWords(fk), "focused record", "THIS RECORD", "amber"
	case pg != "" && sc == pg && cs.Priority <= 1:
		return titleWords(pg) + " Settings", pg, "THIS PAGE", "blue"
	case sc == "global" && cs.Priority == 2:
		return "Global & Appearance", "ui.*", "GLOBAL", "emerald"
	default:
		return "Other Pages", "all pages", "OTHER", "muted"
	}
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
	grouped := a.ui.settingBool(domain.ContextualSettingsGroupedSetting, true)

	buildItems := func() []picker.Item {
		groupedNow := grouped && a.ui.settingBool(domain.ContextualSettingsGroupedSetting, true)
		allSettings := slices.Collect(a.lib.cachedRecords("setting"))
		scoped, total := contextualSettingsForPage(allSettings, pageName, focusedKind, showAll)
		renderedNouns := renderedNounSchemasForPage(a.ui.cachedSchemas(), pageName, focusedKind)
		items := make([]picker.Item, 0, len(scoped)+len(renderedNouns)+2)
		for _, cs := range scoped {
			badge, col := contextualSettingBadge(cs.Record)
			desc := strings.TrimSpace(cs.Record.StringProp("description"))
			it := picker.Item{ID: cs.Record.ID, Label: cs.Record.Title(), Badge: badge, Color: col}
			if groupedNow {
				it.Group, it.GroupSubtitle, it.GroupRing, it.GroupTone = contextualSettingGroupMeta(cs, pageName, focusedKind)
				it.Detail = cs.Record.ID
				if desc != "" {
					it.Detail = desc + " · " + cs.Record.ID
				}
			} else {
				it.Detail = fmt.Sprintf("[%s] %s", cs.Scope, cs.Record.ID)
				if desc != "" {
					it.Detail += " · " + desc
				}
			}
			items = append(items, it)
		}
		for _, sc := range renderedNouns {
			icon, plural := cmp.Or(strings.TrimSpace(sc.Icon), "◈"), cmp.Or(strings.TrimSpace(sc.Plural), sc.Kind)
			badge := "schema"
			if strings.EqualFold(sc.Kind, focusedKind) {
				badge = "focused schema"
			}
			desc := strings.TrimSpace(sc.Description)
			it := picker.Item{
				ID:    contextualNounPrefix + sc.Kind,
				Label: fmt.Sprintf("%s %s (%s)", icon, plural, sc.Kind),
				Badge: badge,
				Color: cmp.Or(strings.TrimSpace(sc.Color), "violet"),
			}
			if groupedNow {
				it.Group, it.GroupSubtitle, it.GroupRing, it.GroupTone = "Rendered Noun Schemas", cmp.Or(pageName, "page"), "SCHEMAS", "violet"
				it.Detail = fmt.Sprintf("%d props · noun:%s", len(sc.Properties), sc.Kind)
				if desc != "" {
					it.Detail = fmt.Sprintf("%s · %d props · noun:%s", desc, len(sc.Properties), sc.Kind)
				}
			} else {
				it.Detail = fmt.Sprintf("[Rendered Noun Schemas] noun:%s · %d props", sc.Kind, len(sc.Properties))
				if desc != "" {
					it.Detail += " · " + desc
				}
			}
			items = append(items, it)
		}
		toggleItem := picker.Item{ID: contextualToggleScopeID, Label: fmt.Sprintf("Show all settings (%d total)", total), Badge: "all", Detail: "Include settings from every page and subsystem", Color: "violet"}
		if showAll {
			toggleItem = picker.Item{ID: contextualToggleScopeID, Label: fmt.Sprintf("Filter to %s settings only", cmp.Or(pageName, "page")), Badge: "scope", Detail: "Hide settings belonging to other pages", Color: "cyan"}
		}
		configItem := picker.Item{ID: contextualOpenConfigSettings, Label: "Open Config -> Settings", Badge: "tab", Detail: "Jump to the full Settings table on the Config page", Color: "blue"}
		if groupedNow {
			toggleItem.Group, toggleItem.GroupSubtitle, toggleItem.GroupRing, toggleItem.GroupTone = "More", "scope & config", "ACTIONS", "muted"
			configItem.Group, configItem.GroupSubtitle, configItem.GroupRing, configItem.GroupTone = "More", "scope & config", "ACTIONS", "muted"
		}
		return append(items, toggleItem, configItem)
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
		Grouped:  grouped,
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
