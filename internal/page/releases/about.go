package releases

import (
	"strconv"

	"ofam.dev/mabuchii/internal/page"
)

func (p *Page) about(s page.Snapshot) *page.About {
	repo := ""
	if p.book != nil {
		repo = p.repoName(p.repo)
	}
	r := p.current()
	if r.in == earlier {
		count := 0
		for _, item := range p.rows {
			if item.in == earlier && item.rel != nil && item.part == nil {
				count++
			}
		}
		state, tone := "Folded group", "muted"
		if p.host.Open(earlier) {
			state, tone = "Expanded group", "cyan"
		}
		a := &page.About{
			Title: "Earlier Releases",
			Line:  state,
			Color: tone,
		}
		if repo != "" {
			a.Facts = append(a.Facts, [2]string{"Repo", repo})
		}
		a.Facts = append(a.Facts, [2]string{"Releases", strconv.Itoa(count)})
		addReleasesKey(a, s, "open", "enter", "open or close")
		addReleasesKey(a, s, "repo", "R", "switch repo")
		return a
	}
	a := &page.About{
		Title: "Releases",
		Line:  "No releases shown",
		Color: "muted",
	}
	if repo != "" {
		a.Facts = append(a.Facts, [2]string{"Repo", repo})
	}
	addReleasesKey(a, s, "repo", "R", "switch repo")
	return a
}

func addReleasesKey(a *page.About, s page.Snapshot, cmd, fallback, label string) {
	if k := page.CommandKey(s, "releases", cmd, 0, fallback); k != "" {
		a.Keys = append(a.Keys, [2]string{k, label})
	}
}
