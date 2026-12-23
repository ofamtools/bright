package picker

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"bright/internal/domain"
	"bright/internal/render"
	"bright/internal/textedit"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

// Item is one selectable row of a picker or dropdown.
type Item struct {
	ID, Label, Detail, Badge, Color string
}

// Matcher matches picker rows and actions under fuzzy, substring or regex mode.
type Matcher struct {
	mode     string
	query    string
	lower    string
	re       *regexp.Regexp
	regexErr bool
}

// ParseFilterMode normalizes a filter mode name to fuzzy, substring or regex.
func ParseFilterMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "substring", "substr":
		return "substring"
	case "regex", "regexp":
		return "regex"
	default:
		return "fuzzy"
	}
}

// CompileFilter prepares a matcher for mode and rawQuery.
func CompileFilter(mode, rawQuery string) Matcher {
	m := Matcher{
		mode:  ParseFilterMode(mode),
		query: strings.TrimSpace(rawQuery),
	}
	m.lower = strings.ToLower(m.query)
	if m.mode == "regex" && m.query != "" {
		re, err := regexp.Compile("(?i)" + m.query)
		if err != nil {
			m.regexErr = true
		} else {
			m.re = re
		}
	}
	return m
}

func (m Matcher) IsEmpty() bool { return m.query == "" }

func (m Matcher) Match(primary, id, fullHaystack string) (int, bool) {
	if m.query == "" {
		return 1, true
	}
	switch m.mode {
	case "substring":
		pl := strings.ToLower(primary)
		il := strings.ToLower(id)
		if strings.HasPrefix(pl, m.lower) || (il != "" && strings.HasPrefix(il, m.lower)) {
			return 100, true
		}
		if strings.Contains(pl, m.lower) || (il != "" && strings.Contains(il, m.lower)) {
			return 80, true
		}
		if strings.Contains(strings.ToLower(fullHaystack), m.lower) {
			return 50, true
		}
		return 0, false

	case "regex":
		if m.regexErr || m.re == nil {
			return 0, false
		}
		if m.re.MatchString(primary) || (id != "" && m.re.MatchString(id)) {
			return 100, true
		}
		if m.re.MatchString(fullHaystack) {
			return 50, true
		}
		return 0, false

	default:
		pl := strings.ToLower(primary)
		il := strings.ToLower(id)
		hl := strings.ToLower(fullHaystack)
		if strings.HasPrefix(pl, m.lower) || (il != "" && strings.HasPrefix(il, m.lower)) {
			return 100, true
		}
		if strings.Contains(pl, m.lower) || (il != "" && strings.Contains(il, m.lower)) {
			return 80, true
		}
		if strings.Contains(hl, m.lower) {
			return 50, true
		}
		if bonus, ok := domain.FuzzySubseq(pl, m.lower); ok {
			return 30 + bonus/5, true
		}
		if il != "" {
			if bonus, ok := domain.FuzzySubseq(il, m.lower); ok {
				return 25 + bonus/5, true
			}
		}
		if _, ok := domain.FuzzySubseq(hl, m.lower); ok {
			return 10, true
		}
		return 0, false
	}
}

// FilterItems narrows and ranks items according to mode and query.
func FilterItems(items []Item, mode, query string) []Item {
	matcher := CompileFilter(mode, query)
	if matcher.IsEmpty() {
		return items
	}
	type scored struct {
		item  Item
		score int
	}
	var hits []scored
	for _, it := range items {
		hay := it.Label + " " + it.ID + " " + it.Detail + " " + it.Badge
		if sc, ok := matcher.Match(it.Label, it.ID, hay); ok {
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

// FilterModeBadge returns the pill text and semantic color name for mode and query.
func FilterModeBadge(mode, query string) (label, colorToken string) {
	switch ParseFilterMode(mode) {
	case "substring":
		return "SUBSTR", "cyan"
	case "regex":
		if q := strings.TrimSpace(query); q != "" {
			if _, err := regexp.Compile("(?i)" + q); err != nil {
				return "REGEX!", "rose"
			}
		}
		return "REGEX", "amber"
	default:
		return "FUZZY", "violet"
	}
}

// DrawFilterBar draws the shared filter input row used by pickers, dropdowns and palettes.
func DrawFilterBar(s *render.Screen, x, y, iw int, insertTag string, insert bool, buf *textedit.Buffer, mode string, pal render.Palette) {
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

	fLabel, fColToken := FilterModeBadge(mode, buf.String())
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
