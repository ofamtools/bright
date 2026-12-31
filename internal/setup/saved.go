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
	hooks, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: SettingHooks})
	autoRec, autoErr := st.Get(ctx, domain.Ref{Kind: "setting", ID: SettingAutoSync})
	return Options{
		AutoSync:  autoErr == nil && autoRec.BoolProp("value"),
		SkipHooks: err == nil && hooks.Props["value"] != nil && !hooks.BoolProp("value"),
		Shortcuts: savedShortcuts(ctx, st),
	}
}

// savedShortcuts is the Links with the tag, as plain data.
func savedShortcuts(ctx context.Context, st *store.Store) shortcuts.Plan {
	value := func(id string) string {
		rec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: id})
		if err != nil {
			return ""
		}
		return rec.StringProp("value")
	}
	plan := shortcuts.Plan{Folder: value(SettingLinksFolder)}
	tag := domain.NormalizeTagName(value(SettingLinksTag))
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
