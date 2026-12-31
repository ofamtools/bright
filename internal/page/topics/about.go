package topics

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

func (p *Page) aboutEmpty(s page.Snapshot) *page.About {
	line, tone := "No topics yet", "muted"
	switch {
	case !p.loaded:
		line = "Reading topics…"
	case strings.TrimSpace(p.search.Text()) != "":
		line = "No topics match filter"
	case s != nil && !s.Flag(domain.TopicsSetting, true):
		line, tone = "Topic sorting is off", "amber"
	}
	a := &page.About{Title: "Topics", Line: line, Color: tone}
	a.Facts = append(a.Facts, [2]string{"Topics", strconv.Itoa(len(p.data.topics().All()))})
	if q := strings.TrimSpace(p.search.Text()); q != "" {
		a.Facts = append(a.Facts, [2]string{"Filter", q})
	}
	if p.mine {
		a.Facts = append(a.Facts, [2]string{"Scope", "only your texts"})
	} else {
		a.Facts = append(a.Facts, [2]string{"Scope", "every text"})
	}
	if s != nil && !s.Flag(domain.TopicsSetting, true) {
		a.Facts = append(a.Facts, [2]string{"Setting", domain.TopicsSetting})
	}
	if k := page.ActionKey(s, "record.create", "n"); k != "" {
		a.Keys = append(a.Keys, [2]string{k, "new topic"})
	}
	addTopicsKey(a, s, "mine", "f", "toggle my texts")
	return a
}

func (p *Page) aboutBadge(b badge, s page.Snapshot) *page.About {
	topicTitle := cmp.Or(p.data.topics().Title(p.topicID), "Topic")
	a := &page.About{
		Title: b.title(),
		Line:  "Linked to " + topicTitle,
		Color: "teal",
	}
	recs := b.records()
	a.Facts = append(a.Facts, [2]string{"Kind", strings.ReplaceAll(b.kindName(), "_", " ")})
	a.Facts = append(a.Facts, [2]string{"Count", strconv.Itoa(len(recs))})
	limit := min(5, len(recs))
	names := make([]string, 0, limit)
	for i := range limit {
		names = append(names, cmp.Or(recs[i].Title(), recs[i].ID))
	}
	if len(recs) > limit {
		names = append(names, fmt.Sprintf("+%d more", len(recs)-limit))
	}
	if len(names) > 0 {
		a.Facts = append(a.Facts, [2]string{"Items", strings.Join(names, ", ")})
	}
	addTopicsKey(a, s, "open", "enter", "pick record")
	a.Keys = append(a.Keys, [2]string{"esc", "back to topics"})
	return a
}

func addTopicsKey(a *page.About, s page.Snapshot, cmd, fallback, label string) {
	if k := page.CommandKey(s, "topics", cmd, 0, fallback); k != "" {
		a.Keys = append(a.Keys, [2]string{k, label})
	}
}
