package picker

import (
	"fmt"
	"sort"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-edit/textedit"
	"ofam.dev/o-term/vt"

	"github.com/mattn/go-runewidth"
)

// Item is one selectable row of a picker or dropdown.
type Item struct {
	ID, Label, Detail, Badge, Color, Link      string
	KeyCap, KeyCapTone, SearchText, SubGroup   string
	PreviewHead, PreviewBody                   string
	Group, GroupSubtitle, GroupTone, GroupRing string
	Dim                                        bool
	Pane                                       string // the pane of the row, whose line of subagents stands below it
}

// linesOf is how many lines a row of the list takes: one, and one more for the line of
// subagents when any row is about a pane that has it.
func linesOf(items []Item, s page.Snapshot) int {
	for _, it := range items {
		if it.Pane != "" && dotstrip.SubagentRows(page.PaneRef(it.Pane), s) > 0 {
			return 2
		}
	}
	return 1
}

func haystack(it Item) string {
	return it.Label + " " + it.ID + " " + it.Detail + " " + it.Badge + " " + it.KeyCap + " " + it.SearchText + " " + it.Group + " " + it.GroupSubtitle + " " + it.GroupRing
}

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

// FilterModeKey is the live, compact key that changes the filter mode in a picker.
func FilterModeKey(s page.Snapshot, insert bool) string {
	if insert {
		return page.FilterModeKey(s, "insert")
	}
	return page.FilterModeKey(s, "picker")
}

// DrawFilterBar draws the shared filter input row used by pickers, dropdowns and palettes.
func DrawFilterBar(s *render.Screen, x, y, iw int, insertTag string, insert bool, buf *textedit.Buffer, mode domain.FilterModeSpec, pal render.Palette) {
	DrawFilterBarRich(s, x, y, iw, insertTag, insert, buf, mode, -1, -1, true, "", pal)
}

// DrawFilterBarRich draws the shared filter input row with a clickable filter-mode pill,
// optional active facet chips (#tag, key:val, !exclude), and live match count (matched / total).
// modeKey is the live key named in the pill; empty leaves it out.
// When unified is false, it falls back to the legacy plain mode badge.
func DrawFilterBarRich(s *render.Screen, x, y, iw int, insertTag string, insert bool, buf *textedit.Buffer, mode domain.FilterModeSpec, matched, total int, unified bool, modeKey string, pal render.Palette) {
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

	matcher := domain.CompileFilterMode(mode, buf.String())
	fLabel, fColToken := matcher.Badge()
	if unified {
		fLabel, fColToken = matcher.PillBadge(modeKey)
	}
	rightX := x + iw
	fBadgeW := runewidth.StringWidth(fLabel) + 2
	if rightX-tx >= fBadgeW+8 {
		rightX -= fBadgeW
		s.DrawBadgeHit(rightX, y, rightX+fBadgeW, fLabel, pal.Bg, pal.SemanticColor(fColToken), true, render.HitZone{
			Scope: "modal", Kind: "filter_mode", ID: "cycle",
		})
		rightX--
	}

	if unified && matched >= 0 && total >= 0 {
		cntLbl := fmt.Sprintf("%d / %d", matched, total)
		cntW := runewidth.StringWidth(cntLbl) + 2
		if rightX-tx >= cntW+12 {
			rightX -= cntW
			cntFG := pal.TextDim
			if matched == 0 && total > 0 && !matcher.IsEmpty() {
				cntFG = pal.Rose
			}
			s.DrawBadge(rightX, y, rightX+cntW, cntLbl, cntFG, pal.SurfaceHi, false)
			rightX--
		}
	}

	if unified {
		pills := matcher.FacetPills()
		for i := len(pills) - 1; i >= 0; i-- {
			pw := runewidth.StringWidth(pills[i].Label) + 2
			if rightX-tx < pw+14 {
				break
			}
			rightX -= pw
			s.DrawBadge(rightX, y, rightX+pw, pills[i].Label, pal.Bg, pal.SemanticColor(pills[i].Color), true)
			rightX--
		}
	}

	filterW := max(rightX-tx-2, 6)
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

const (
	defaultCreateKey    = "ctrl+s"
	defaultCreateAltKey = "alt+n"
)

// CreateFooterSuffix formats the create-and-assign shortcut hint for a modal footer.
func CreateFooterSuffix(kinds []string, insertMode bool) string {
	lbl := createKindLabel(kinds)
	if lbl == "" {
		return ""
	}
	if insertMode {
		return " · " + page.Hint("new "+lbl, defaultCreateKey, defaultCreateAltKey)
	}
	return " · " + page.Hint("new "+lbl, "n")
}

// CreateEmptyHint appends a create-and-assign prompt to an empty-list message.
func CreateEmptyHint(baseMsg string, kinds []string, query string) string {
	lbl := createKindLabel(kinds)
	if lbl == "" {
		return baseMsg
	}
	keys := page.JoinKeys(" / ", defaultCreateKey, defaultCreateAltKey)
	q := strings.TrimSpace(query)
	if q != "" {
		return fmt.Sprintf("%s  ·  %s (or esc n) to create %s %q", baseMsg, keys, lbl, render.Truncate(q, 28))
	}
	return fmt.Sprintf("%s  ·  %s (or esc n) to create new %s", baseMsg, keys, lbl)
}
