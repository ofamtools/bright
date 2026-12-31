package view

import (
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// samplesShown is how many records a view's page offers to try the view on.
const samplesShown = 3

// samples are the records that a view draws, the last changed first. A view for any noun is
// tried on itself.
func (b *binder) samples(rec domain.Record) []item {
	recs := []domain.Record{rec}
	if noun := rec.StringProp("noun"); noun != "" {
		recs = slices.SortedFunc(slices.Values(b.src.Find(noun, "")), func(x, y domain.Record) int {
			return y.UpdatedAt.Compare(x.UpdatedAt)
		})
	}
	var out []item
	for _, r := range recs[:min(len(recs), samplesShown)] {
		out = append(out, item{rec: r, open: r.Ref(), vars: map[string]string{"view": rec.ID}})
	}
	return out
}

// slots is every slot of a view record, with what it says for the first sample.
func (b *binder) slots(rec domain.Record) []item {
	stored := func(id string) (domain.Record, bool) { return lookup(b.src, id, b.builtinOnly) }
	list, err := Slots(rec, stored)
	if err != nil {
		return nil
	}
	says := map[string]string{}
	if some := b.samples(rec); len(some) > 0 {
		if root, err := parseLayout(rec.Props["layout"]); err == nil {
			l, _ := ReadLayout(rec.Props["layout"])
			root.say(newCachedBinder(b.src, b.facts, some[0].rec, b.builtinOnly, b.cache), item{rec: some[0].rec}, l.spots(), 0, says)
		}
	}
	var out []item
	for _, s := range list {
		vars := map[string]string{
			"slot": s.Address, "row": strings.Repeat("  ", s.Depth) + s.Address,
			"show": s.Show, "now": s.Now, "when": s.When, "style": s.Style, "view": s.View,
		}
		if s.Used {
			vars["used"] = "in " + s.View
		} else {
			vars["says"] = says[s.Address]
		}
		out = append(out, item{rec: rec, vars: vars})
	}
	return out
}

// say collects what each slot says for one item. A slot that repeats speaks for its first.
func (n node) say(b *binder, it item, all []spot, at int, out map[string]string) {
	title := it
	if n.repeats {
		found := false
		for _, g := range n.groups(b, it) {
			if len(g.items) > 0 {
				title, it, found = item{rec: it.rec, vars: g.vars}, g.items[0], true
				break
			}
		}
		if !found {
			return
		}
	} else if !b.holds(n.when, it) {
		return
	}
	text := ""
	switch n.show {
	case "section", "count":
		text = n.label(b, title)
	case "glyph":
		text = n.label(b, it)
		if text == "" {
			text = b.path("@icon", it)
		}
	case showsSectionHeader:
		hdr := n.sectionHeader(b, it)
		text = strings.TrimSpace(strings.TrimSpace(hdr.Glyph) + " " + strings.TrimSpace(hdr.Title))
	default:
		text = n.label(b, it)
	}
	first, _, _ := strings.Cut(text, "\n")
	out[addressOf(all, at)] = first
	for i, p := range n.parts {
		p.say(b, it, all, all[at].parts[i], out)
	}
}
