// Package cards renders the 2D bordered card grid, schema-derived facet chips,
// centered search bar, and column-aligned detail/action footer for Ref Pickers.
package cards

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/mattn/go-runewidth"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

// Entry is a read-only view of one picker item passed into the card grid helpers.
type Entry struct {
	ID, Label, Detail, Badge, Color, Link string
	Dim                                   bool
	Pane                                  string
}

// Facet is one clickable filter chip derived from the target noun's schema or items.
type Facet struct {
	Key, Label string
	Count      int
}

const (
	minFacetGroups = 2
	maxFacetGroups = 12
)

// SchemaFor returns the target noun's schema from s when available.
func SchemaFor(s page.Snapshot, kind string) (domain.NounSchema, bool) {
	if s == nil || kind == "" {
		return domain.NounSchema{}, false
	}
	for _, sc := range s.Schemas() {
		if sc.Kind == kind {
			return sc, true
		}
	}
	return domain.NounSchema{}, false
}

// RecordFor looks up the backing record for entry in s when available.
func RecordFor(s page.Snapshot, kind string, it Entry) (domain.Record, bool) {
	if s == nil || kind == "" || it.ID == "" {
		return domain.Record{}, false
	}
	if rk, rid, ok := strings.Cut(it.ID, ":"); ok && rk != "" && rid != "" {
		if rec, found := s.Record(domain.Ref{Kind: rk, ID: rid}); found {
			return rec, true
		}
	}
	return s.Record(domain.Ref{Kind: kind, ID: it.ID})
}

// DeriveFacets computes clickable facet chips and per-item facet keys (>= 2 groups).
func DeriveFacets(s page.Snapshot, targetKind string, items []Entry) ([]Facet, []string) {
	if len(items) < minFacetGroups {
		return nil, nil
	}
	if sc, ok := SchemaFor(s, targetKind); ok {
		if f, k := deriveFromSchema(s, targetKind, sc, items); len(f) > minFacetGroups {
			return f, k
		}
	}
	if f, k := deriveFromTokens(items, func(it Entry) string {
		lbl := cleanFacetToken(it.Badge)
		low := strings.ToLower(lbl)
		if low == "clear" || low == strings.ToLower(strings.TrimSpace(targetKind)) {
			return ""
		}
		return lbl
	}); len(f) > minFacetGroups {
		return f, k
	}
	return deriveFromTokens(items, func(it Entry) string {
		part, _, ok := strings.Cut(it.Detail, "·")
		if !ok {
			return ""
		}
		lbl := cleanFacetToken(part)
		if len(lbl) > 24 {
			return ""
		}
		return lbl
	})
}

func deriveFromSchema(s page.Snapshot, kind string, sc domain.NounSchema, items []Entry) ([]Facet, []string) {
	skip := map[string]bool{
		sc.EffectiveLabelProp(): true, "id": true, "title": true, "name": true,
		"color": true, "icon": true, "archived": true, "starred": true, "pinned": true, "marked": true,
	}
	var cands []domain.PropertySpec
	seen := map[string]bool{}
	add := func(name string) {
		if skip[name] || seen[name] {
			return
		}
		if ps, ok := sc.PropertySpec(name); ok && (ps.Type == domain.PropEnum || ps.Type == domain.PropRef || ps.Type == domain.PropBool) {
			seen[name] = true
			cands = append(cands, ps)
		}
	}
	for _, col := range sc.Columns {
		add(col)
	}
	for _, ps := range sc.Properties {
		add(ps.Name)
	}
	for _, ps := range cands {
		keys, labels := make([]string, len(items)), map[string]string{}
		for i, it := range items {
			rec, ok := RecordFor(s, kind, it)
			if !ok {
				continue
			}
			raw := strings.TrimSpace(rec.StringProp(ps.Name))
			if raw == "" {
				continue
			}
			key := strings.ToLower(raw)
			keys[i] = key
			if labels[key] == "" {
				labels[key] = cmp.Or(strings.TrimSpace(s.Text(rec, ps.Name)), raw)
			}
		}
		if f := buildFacets(items, keys, labels); len(f) > minFacetGroups {
			return f, keys
		}
	}
	return nil, nil
}

func deriveFromTokens(items []Entry, extract func(Entry) string) ([]Facet, []string) {
	keys, labels := make([]string, len(items)), map[string]string{}
	for i, it := range items {
		if it.ID == "" {
			continue
		}
		lbl := extract(it)
		low := strings.ToLower(lbl)
		if low == "" {
			continue
		}
		keys[i] = low
		if labels[low] == "" {
			labels[low] = lbl
		}
	}
	return buildFacets(items, keys, labels), keys
}

func cleanFacetToken(raw string) string {
	s := strings.TrimSpace(raw)
	for _, p := range []string{"● ", "○ ", "■ ", "◆ ", "◈ ", "? ", "✓ ", "✕ ", "⊘ "} {
		s = strings.TrimPrefix(s, p)
	}
	return strings.TrimSpace(s)
}

func buildFacets(items []Entry, keys []string, labels map[string]string) []Facet {
	counts, order, total := map[string]int{}, make([]string, 0, len(labels)), 0
	for i, it := range items {
		if it.ID == "" {
			continue
		}
		total++
		if k := keys[i]; k != "" {
			if counts[k] == 0 {
				order = append(order, k)
			}
			counts[k]++
		}
	}
	if len(order) < minFacetGroups || len(order) > maxFacetGroups {
		return nil
	}
	slices.SortFunc(order, func(a, b string) int {
		return cmp.Compare(strings.ToLower(labels[a]), strings.ToLower(labels[b]))
	})
	out := make([]Facet, 0, len(order)+1)
	out = append(out, Facet{Label: "All", Count: total})
	for _, k := range order {
		out = append(out, Facet{Key: k, Label: labels[k], Count: counts[k]})
	}
	return out
}

func facetChipLabel(f Facet) string { return fmt.Sprintf("%s %d", f.Label, f.Count) }

// FacetRows computes how many wrapped terminal rows the facet chips require (0..2).
func FacetRows(iw int, facets []Facet) int {
	if len(facets) <= minFacetGroups {
		return 0
	}
	rows, cx, lim := 1, 0, max(16, iw)
	for _, f := range facets {
		bw := runewidth.StringWidth(facetChipLabel(f)) + 2
		if cx > 0 && cx+bw > lim {
			rows, cx = rows+1, 0
		}
		cx += bw + 1
	}
	return min(2, rows)
}

// DrawFacets paints wrapped clickable facet chips inside r.
func DrawFacets(sc *render.Screen, r render.Rect, pal render.Palette, facets []Facet, activeIdx int) {
	if len(facets) <= minFacetGroups || r.W < 1 || r.H < 1 {
		return
	}
	cx, cy, maxX := r.X, r.Y, r.X+r.W
	for i, f := range facets {
		lbl := facetChipLabel(f)
		bw := runewidth.StringWidth(lbl) + 2
		if cx > r.X && cx+bw > maxX {
			if cy++; cy >= r.Y+r.H {
				break
			}
			cx = r.X
		}
		fg, bg, bold := pal.Muted, pal.SurfaceHi, false
		if i == activeIdx {
			fg, bg, bold = pal.Bg, pal.Cyan, true
		}
		cx = sc.DrawBadgeHitZone(cx, cy, maxX, lbl, fg, bg, bold, "modal", "facet", f.Key, i) + 1
	}
}
