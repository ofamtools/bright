package picker

import (
	"fmt"
	"sort"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-edit/textedit"
	"ofam.dev/o-term/vt"

	"github.com/mattn/go-runewidth"
)

// Item is one selectable row of a picker or dropdown.
type Item struct {
	ID, Label, Detail, Badge, Color string
}

func haystack(it Item) string { return it.Label + " " + it.ID + " " + it.Detail + " " + it.Badge }

// Found are the rows that match, also while the mode hides nothing.
func Found(items []Item, match domain.FilterMatcher) []int {
	var rows []int
	for i, it := range items {
		if _, ok := match.MatchFields(it.Label, it.ID, haystack(it)); ok {
			rows = append(rows, i)
		}
	}
	return rows
}

// FilterItems narrows and ranks items according to mode and query.
func FilterItems(items []Item, mode domain.FilterModeSpec, query string) []Item {
	matcher := domain.CompileFilterMode(mode, query)
	if matcher.IsEmpty() {
		return items
	}
	type scored struct {
		item  Item
		score int
	}
	var hits []scored
	for _, it := range items {
		if sc, ok := matcher.MatchFields(it.Label, it.ID, haystack(it)); ok {
			hits = append(hits, scored{item: it, score: sc})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		return hits[i].score > hits[j].score
	})
	out := make([]Item, len(hits))
	for i, h := range hits {
		out[i] = h.item
	}
	return out
}

// DrawFilterBar draws the shared filter input row used by pickers, dropdowns and palettes.
func DrawFilterBar(s *render.Screen, x, y, iw int, insertTag string, insert bool, buf *textedit.Buffer, mode domain.FilterModeSpec, pal render.Palette) {
	s.FillRect(render.Rect{X: x, Y: y, W: iw, H: 1}, ' ', pal.Text, pal.Bg, 0)
	modeTag := "NORMAL"
	tagFG, tagBG := pal.Cyan, pal.SurfaceHi
	if insertTag == "FILTER" {
		tagFG, tagBG = pal.Bg, pal.Cyan
	}
	if insert {
		modeTag = insertTag
		tagFG, tagBG = pal.Bg, pal.Emerald
	}
	tx := s.DrawBadge(x, y, x+iw, modeTag, tagFG, tagBG, true) + 1

	fLabel, fColToken := domain.CompileFilterMode(mode, buf.String()).Badge()
	fBadgeW := runewidth.StringWidth(fLabel) + 2
	rightReserve := 0
	if iw-(tx-x) >= fBadgeW+10 {
		rightReserve = fBadgeW + 1
		s.DrawBadge(x+iw-fBadgeW, y, x+iw, fLabel, pal.Bg, pal.SemanticColor(fColToken), true)
	}

	filterW := max(iw-(tx-x)-rightReserve-3, 6)
	visFilter, visCur := render.WindowLine(buf.String(), buf.Cursor(), filterW)
	s.DrawText(tx, y, filterW+2, "> "+visFilter, pal.Amber, pal.Bg, vt.AttrBold)
	if insert {
		s.SetCursor(tx+2+min(visCur, filterW-1), y, true)
	}
}

// SanitizeCreateKinds deduplicates and lowercases creatable noun kinds, skipping "noun".
func SanitizeCreateKinds(kinds []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, k := range kinds {
		k = strings.ToLower(strings.TrimSpace(k))
		if k == "" || k == "noun" || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, k)
	}
	return out
}

func createKindLabel(kinds []string) string {
	if len(kinds) == 0 {
		return ""
	}
	if len(kinds) == 1 {
		return kinds[0]
	}
	return strings.Join(kinds, "/")
}

// CreateFooterSuffix formats the create-and-assign shortcut hint for a modal footer.
func CreateFooterSuffix(kinds []string, insertMode bool) string {
	lbl := createKindLabel(kinds)
	if lbl == "" {
		return ""
	}
	if insertMode {
		return " · ctrl+s/alt+n new " + lbl
	}
	return " · n new " + lbl
}

// CreateEmptyHint appends a create-and-assign prompt to an empty-list message.
func CreateEmptyHint(baseMsg string, kinds []string, query string) string {
	lbl := createKindLabel(kinds)
	if lbl == "" {
		return baseMsg
	}
	q := strings.TrimSpace(query)
	if q != "" {
		return fmt.Sprintf("%s  ·  ctrl+s / alt+n (or esc n) to create %s %q", baseMsg, lbl, render.Truncate(q, 28))
	}
	return fmt.Sprintf("%s  ·  ctrl+s / alt+n (or esc n) to create new %s", baseMsg, lbl)
}
