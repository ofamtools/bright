package setup

import (
	"context"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-hostkit/shortcuts"
)

// The settings that control setup auto-sync and Link shortcuts.
const (
	SettingAutoSync    = "setup.auto_sync"
	SettingLinksFolder = "setup.links_folder"
	SettingLinksTag    = "setup.links_tag"
)

// Saved is the options that the data of this Mabuchii ask for.
func Saved(ctx context.Context, st *store.Store) Options {
	return Options{
		AutoSync:  st.SettingBool(ctx, SettingAutoSync, false),
		SkipHooks: !st.SettingBool(ctx, SettingHooks, true),
		Shortcuts: savedShortcuts(ctx, st),
	}
}

// savedShortcuts is the Links with the tag, as plain data.
func savedShortcuts(ctx context.Context, st *store.Store) shortcuts.Plan {
	plan := shortcuts.Plan{Folder: st.SettingString(ctx, SettingLinksFolder, "")}
	tag := domain.NormalizeTagName(st.SettingString(ctx, SettingLinksTag, ""))
	if tag == "" || plan.Folder == "" { // a query without a tag would take every Link
		return plan
	}
	links, err := st.List(ctx, domain.Query{Kind: "link", Tag: tag})
	if err != nil {
		return plan
	}
	for _, l := range links {
		plan.Links = append(plan.Links, shortcuts.Link{Title: l.StringProp("title"), URL: l.StringProp("url")})
	}
	return plan
}
