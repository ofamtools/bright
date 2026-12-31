package prompts

import (
	"cmp"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/page"
)

func (p *Page) aboutRow(cur navRow, s page.Snapshot) *page.About {
	path := strings.Join(p.breadcrumbs(), " › ")
	if cur.kind == rowBack {
		a := &page.About{
			Title: cmp.Or(cur.label, "Back"),
			Line:  "Return to parent folder",
			Color: "muted",
			Facts: [][2]string{
				{"Path", path},
				{"Depth", strconv.Itoa(len(p.levelKinds))},
			},
		}
		addPromptsKey(a, s, "activate", "enter", "go back")
		addPromptsKey(a, s, "create", "n", "new prompt")
		return a
	}
	a := &page.About{
		Title: cmp.Or(cur.label, "Prompt folder"),
		Line:  cmp.Or(cur.detail, "Prompt folder"),
		Color: cmp.Or(cur.color, "violet"),
	}
	a.Facts = append(a.Facts, [2]string{"Path", path})
	if cur.badge != "" {
		a.Facts = append(a.Facts, [2]string{"Items", cur.badge})
	}
	if cur.section != "" {
		a.Facts = append(a.Facts, [2]string{"Section", cur.section})
	}
	if lvl := folderLevelLabel(cur.target.level); lvl != "" {
		a.Facts = append(a.Facts, [2]string{"Group", lvl})
	}
	if q := strings.TrimSpace(p.search.Text()); q != "" {
		a.Facts = append(a.Facts, [2]string{"Filter", q})
	}
	addPromptsKey(a, s, "activate", "enter", "open folder")
	addPromptsKey(a, s, "create", "n", "new prompt")
	if len(p.levelKinds) > 0 {
		addPromptsKey(a, s, "back", "backspace", "parent folder")
	}
	return a
}

func (p *Page) aboutEmpty(s page.Snapshot) *page.About {
	q := strings.TrimSpace(p.search.Text())
	line := "No saved prompts in this folder"
	if q != "" {
		line = "No folders or prompts match"
	}
	layout := "nested"
	if s != nil && !p.nestedEnabled(s) {
		layout = "flat"
	}
	a := &page.About{
		Title: "Prompts",
		Line:  line,
		Color: "muted",
		Facts: [][2]string{
			{"Path", strings.Join(p.breadcrumbs(), " › ")},
			{"Layout", layout},
		},
	}
	if q != "" {
		a.Facts = append(a.Facts, [2]string{"Filter", q})
	}
	addPromptsKey(a, s, "create", "n", "new prompt")
	if len(p.levelKinds) > 0 {
		addPromptsKey(a, s, "back", "backspace", "parent folder")
	}
	return a
}

func folderLevelLabel(lk navLevelKind) string {
	switch lk {
	case levelSummarize:
		return "Summarize"
	case levelByKind, levelKind:
		return "By Noun"
	case levelByProject, levelProject:
		return "By Project"
	case levelByCategory, levelCategory:
		return "By Category"
	case levelGeneral:
		return "General"
	case levelDictations:
		return "Dictations"
	case levelAll:
		return "All Prompts"
	default:
		return ""
	}
}

func addPromptsKey(a *page.About, s page.Snapshot, cmd, fallback, label string) {
	if k := page.CommandKey(s, "prompts", cmd, 0, fallback); k != "" {
		a.Keys = append(a.Keys, [2]string{k, label})
	}
}
