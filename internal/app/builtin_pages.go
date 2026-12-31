package app

import (
	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/domain"
)

const pagePages pageID = "pages"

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
	for _, t := range workTabs {
		add(t.id, t.label)
	}
	return out
}

func (d pageSnapshot) WithPageKeys(version, text string) string {
	return domain.PageWords(text, namesFixedNumbers(version), d.wayTo)
}

func (d pageSnapshot) StepsWithPageKeys(version string, steps []domain.ChangeStep) []domain.ChangeStep {
	return domain.PageSteps(steps, namesFixedNumbers(version), d.wayTo)
}

func (d pageSnapshot) wayTo(id string) string {
	if ver, _, removed := buildinfo.PageRemovedIn(id); removed {
		return "removed in " + ver
	}
	return d.app.wayToPage(pageID(id))
}

func namesFixedNumbers(version string) bool {
	return !buildinfo.Newer(version, domain.FixedNumbersUntil)
}
