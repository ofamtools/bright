package app

import (
	"slices"

	"ofam.dev/mabuchii/internal/domain"
)

// BuiltinPages are the pages that come with this build: the numbered ones, those of the page
// menu and the tabs of Work and Pipelines.
func BuiltinPages() []domain.Builtin {
	var out []domain.Builtin
	seen := map[pageID]bool{}
	add := func(id pageID, title string) {
		if !seen[id] {
			seen[id] = true
			out = append(out, domain.Builtin{ID: string(id), Title: title})
		}
	}
	for _, p := range pageOrder {
		add(p.id, p.label)
	}
	for _, p := range pinnableAuxPages {
		add(p.id, p.label)
	}
	for _, t := range append(slices.Clone(workTabs), workTab{id: pageLanes, label: "Lanes"}) {
		add(t.id, t.label)
	}
	return out
}
