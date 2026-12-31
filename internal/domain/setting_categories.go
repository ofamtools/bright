package domain

import (
	"cmp"
	"slices"
	"strings"
)

// ConfigSpatialAtlasSetting renders the Config Settings view as a Spatial Atlas
// with a Left Navigation Rail and adaptive tactile control cards. Off restores
// the compact table layout.
const ConfigSpatialAtlasSetting = "ui.config_spatial_atlas"

// SettingCategory describes one canonical group in the 10-category Settings taxonomy.
type SettingCategory struct {
	ID    string
	Label string
	Also  string // another name for the group
}

// SettingCategories is the ordered, canonical 10-category Settings taxonomy.
var SettingCategories = []SettingCategory{
	{ID: "appearance", Label: "Appearance & Theme"},
	{ID: "navigation", Label: "Navigation & Chrome"},
	{ID: "input", Label: "Input & Keybindings"},
	// The locked test of the tasks hub asks for "layout" on two settings of the Tasks page.
	{ID: "tasks", Label: "Tasks & Work", Also: "layout"},
	{ID: "feed", Label: "Feed & Conversations"},
	{ID: "agents", Label: "Agents & Panes"},
	{ID: "git", Label: "Git, Files & PRs"},
	{ID: "pipelines", Label: "Pipelines & Releases"},
	{ID: "automation", Label: "Signals & Automation"},
	{ID: "system", Label: "Performance & System"},
}

// SettingCategoryOrder returns the canonical display rank of a setting category.
func SettingCategoryOrder(cat string) int {
	c := strings.ToLower(strings.TrimSpace(cat))
	i := slices.IndexFunc(SettingCategories, func(sc SettingCategory) bool { return c != "" && (sc.ID == c || sc.Also == c) })
	if i < 0 {
		return len(SettingCategories)
	}
	return i
}

// SettingCategoryLabel returns the human display label for a setting category.
func SettingCategoryLabel(cat string) string {
	if i := SettingCategoryOrder(cat); i < len(SettingCategories) {
		return SettingCategories[i].Label
	}
	return cmp.Or(strings.TrimSpace(cat), "Other")
}
