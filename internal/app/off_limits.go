package app

import (
	"slices"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/picker"
)

func (a *App) offLimits() domain.OffLimits { return page.OffLimits(newPageSnapshot(a)) }

func (c *dataCache) harnessList() []domain.Record { return c.harnesses }

// markOffLimits shows in a picker which programs and profiles must not start, and why. They
// stay in it.
func (a *App) markOffLimits(kind string, items []picker.Item) []picker.Item {
	if kind != "harness" && kind != "profile" {
		return items
	}
	list := a.offLimits()
	for i, it := range items {
		if rec, ok := a.recordFor(domain.Ref{Kind: kind, ID: it.ID}); ok {
			if why := list.Mark(rec); why != "" {
				items[i].Detail, items[i].Color = "⊘ "+why+" · "+it.Detail, "rose"
			}
		}
	}
	return items
}

// offLimitsChoices are the entries that mean something on this machine.
func (a *App) offLimitsChoices() []page.Choice {
	list := a.offLimits()
	var out []page.Choice
	for _, entry := range append(list.Known(), list.Entries()...) {
		if !slices.ContainsFunc(out, func(c page.Choice) bool { return c.ID == entry }) {
			out = append(out, page.Choice{ID: entry, Label: entry, Detail: "blocks " + list.Means(entry), Color: "rose"})
		}
	}
	return out
}

// offLimitsAmong names the programs of a plain list of words that must not start.
func (a *App) offLimitsAmong(programs []string) string {
	list, out := a.offLimits(), ""
	for _, id := range programs {
		if rec, ok := a.recordFor(domain.Ref{Kind: "harness", ID: id}); ok && list.Mark(rec) != "" {
			out += " · ⊘ " + id + " " + list.Mark(rec)
		}
	}
	return out
}
