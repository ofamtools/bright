package app

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/app/pickergroup"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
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

func renderedNounSchemasForPage(schemas []domain.NounSchema, pageName, focusedKind string) []domain.NounSchema {
	return pickergroup.RenderedNounSchemasForPage(schemas, pageName, focusedKind)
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
	return pickergroup.ContextualSettingGroupMeta(cs, pageName, focusedKind)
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
		Title: title,
		Hint: page.JoinHints(
			page.Hint("toggle bool / pick enum / edit setting or noun schema", "enter"),
			page.Hint("filter", a.actionKey("ui.search.open", "/")),
			page.Hint("close", "esc"),
		),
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
		Hint:   page.JoinHints(page.Hint("pick value", "enter"), page.Hint("back", "esc")),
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
