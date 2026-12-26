package app

import (
	"maps"
	"path/filepath"

	"bright/internal/domain"
	"bright/internal/page/picker"
)

const showInFinder = "record.show_in_finder"

// withPlace adds to the facts that the thing in focus has a place on the disk.
func (a *App) withPlace(extra map[string]string, rec domain.Record, places []string) map[string]string {
	extra = maps.Clone(extra)
	delete(extra, "hasPlace")
	if len(places) == 0 && len(a.schemaFor(rec.Kind).PathsOf(rec)) == 0 {
		return extra
	}
	if extra == nil {
		extra = map[string]string{}
	}
	extra["hasPlace"] = "true"
	return extra
}

// showInFinder shows the place of a record. Where the page names places itself, it is one of
// those, and with several of them the owner picks.
func (a *App) showInFinder(args map[string]any, rec domain.Record) {
	here := a.focusFacts()
	other := here.Focused.Ref() != rec.Ref() || domain.FormatValue(args["id"]) != rec.ID
	if other || len(here.Places) == 0 || domain.FormatValue(args["path"]) != "" {
		_ = a.runAction(showInFinder, args)
		return
	}
	show := func(path string) { _ = a.runAction(showInFinder, map[string]any{"path": path}) }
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
	a.openPicker("Show in Finder", "The folder, or a file that is changed in it", items, func(it picker.Item) { show(it.ID) })
}

// hearNotices shows what others did on this screen, such as an agent that opened a window.
func (a *App) hearNotices() {
	type noticer interface{ SetNoticeCallback(func(text string)) }
	if sub, ok := a.mux.(noticer); ok {
		sub.SetNoticeCallback(func(text string) {
			a.system.later(func(a *App) { a.setStatus(text, false) })
			a.markDirty()
		})
	}
}
