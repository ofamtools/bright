package app

import (
	"maps"
	"path/filepath"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/picker"
)

const showInFinder = "record.show_in_finder"

// withPlace adds to the facts that the thing in focus has a place on the disk.
func (u *uiState) withPlace(extra map[string]string, rec domain.Record, places []string) map[string]string {
	extra = maps.Clone(extra)
	delete(extra, "hasPlace")
	if len(places) == 0 && len(u.schemaFor(rec.Kind).PathsOf(rec)) == 0 {
		return extra
	}
	if extra == nil {
		extra = map[string]string{}
	}
	extra["hasPlace"] = "true"
	return extra
}

// onPlaces runs an action on the place of a record. Where the page names places itself, it is
// one of those, and with several of them the owner picks.
func (a *App) onPlaces(action string, args map[string]any, rec domain.Record) {
	here := a.focusFacts()
	other := here.Focused.Ref() != rec.Ref() || domain.FormatValue(args["id"]) != rec.ID
	if other || len(here.Places) == 0 || domain.FormatValue(args["path"]) != "" {
		_ = a.runAction(action, args)
		return
	}
	show := func(path string) { _ = a.runAction(action, map[string]any{"path": path}) }
	folder := here.Places[0]
	if len(here.Places) == 1 {
		show(folder)
		return
	}
	items := []picker.Item{{ID: folder, Label: domain.ShortCwd(folder), Badge: "folder"}}
	for _, path := range here.Places[1:] {
		label := path
		if rel, err := filepath.Rel(folder, path); err == nil {
			label = rel
		}
		items = append(items, picker.Item{ID: path, Label: label, Badge: "changed"})
	}
	sp, _ := a.catalog.Get(action)
	a.openPicker(sp.Title, "The folder, or a file that is changed in it", items, func(it picker.Item) { show(it.ID) })
}

// hearNotices shows what others did on this screen, such as an agent that opened a window.
func (a *App) hearNotices() {
	type noticer interface{ SetNoticeCallback(func(text string)) }
	if sub, ok := a.mux.(noticer); ok {
		sub.SetNoticeCallback(func(text string) {
			a.system.later(func(a *App) { a.ui.setStatus(text, false) })
			a.markDirty()
		})
	}
}
