package domain

import (
	"cmp"
	"strings"
)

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

// SettingCategoryID returns the ID of the group that a setting category belongs to.
func SettingCategoryID(cat string) string {
	c := strings.ToLower(strings.TrimSpace(cat))
	for _, sc := range SettingCategories {
		if sc.Also != "" && sc.Also == c {
			return sc.ID
		}
	}
	return c
}

// SettingCategoryOrder returns the canonical display rank of a setting category.
func SettingCategoryOrder(cat string) int {
	c := SettingCategoryID(cat)
	for i, sc := range SettingCategories {
		if sc.ID == c {
			return i
		}
	}
	return len(SettingCategories)
}

// SettingCategoryLabel returns the human display label for a setting category.
func SettingCategoryLabel(cat string) string {
	c := SettingCategoryID(cat)
	for _, sc := range SettingCategories {
		if sc.ID == c {
			return sc.Label
		}
	}
	return cmp.Or(strings.TrimSpace(cat), "Other")
}

// SettingDeclaredPages returns normalized page IDs explicitly declared on a setting's `pages` prop.
func SettingDeclaredPages(rec Record) []string {
	raw, ok := rec.Props["pages"]
	if !ok || raw == nil {
		return nil
	}
	var out []string
	for _, p := range Strings(raw) {
		if p = strings.ToLower(strings.TrimSpace(p)); p != "" {
			out = append(out, p)
		}
	}
	return out
}
