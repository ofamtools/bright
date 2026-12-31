// Package grouped renders section-grouped picker rows backed by ofam.dev/o-tui/sectionhead.
package grouped

import (
	"cmp"
	"fmt"
	"net/url"
	"os"
	"sort"
	"strings"

	"github.com/mattn/go-runewidth"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/list"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/sectionhead"
)

// Entry mirrors picker.Item for grouped layout and rendering.
type Entry struct {
	ID, Label, Detail, Badge, Color, Link string
	KeyCap, KeyCapTone                    string
	Group, GroupSubtitle, GroupTone       string
	GroupRing                             string
	Dim                                   bool
}

// Subline is an optional 1-row contextual info bar drawn under the filter bar.
type Subline struct {
	Prefix, Text, Tag, Tone string
	Bold                    bool
}

// Empty reports whether the subline has nothing to display.
func (s Subline) Empty() bool {
	return strings.TrimSpace(s.Prefix) == "" && strings.TrimSpace(s.Text) == "" && strings.TrimSpace(s.Tag) == ""
}

// DrawSubline renders a 1-row contextual bar under the filter input.
func DrawSubline(sc *render.Screen, r render.Rect, sub Subline, pal render.Palette) {
	if sc == nil || r.W <= 0 || r.H <= 0 || sub.Empty() {
		return
	}
	fg, attr := pal.SemanticColor(cmp.Or(sub.Tone, "muted")), vt.Attr(0)
	if sub.Bold {
		attr = vt.AttrBold
	}
	if sub.Prefix == "" {
		sc.DrawTruncated(r.X, r.Y, r.W, sub.Text, fg, pal.Surface, attr)
		return
	}
	pfxW := runewidth.StringWidth(sub.Prefix) + 1
	sc.DrawTruncated(r.X, r.Y, min(r.W, pfxW), sub.Prefix, pal.Muted, pal.Surface, 0)
	if tagW := runewidth.StringWidth(sub.Tag); tagW > 0 && r.W > pfxW+tagW+2 {
		sc.DrawTruncated(r.X+r.W-tagW, r.Y, tagW, sub.Tag, pal.Muted, pal.Surface, 0)
		sc.DrawTruncated(r.X+pfxW, r.Y, max(r.W-pfxW-tagW-2, 4), sub.Text, fg, pal.Surface, attr)
	} else if rem := r.W - pfxW; rem > 0 {
		sc.DrawTruncated(r.X+pfxW, r.Y, rem, sub.Text, fg, pal.Surface, attr)
	}
}

// PreviewLines wraps preview text into at most avail lines, preferring custom body when set.
func PreviewLines(label, detail, body string, avail, w int) (lines []string, detailStart int) {
	if body != "" {
		for _, para := range strings.Split(body, "\n") {
			if strings.TrimSpace(para) == "" {
				continue
			}
			lines = append(lines, render.Wrap(para, w)...)
		}
		detailStart = len(lines)
	} else {
		lines = render.Wrap(label, w)
		detailStart = len(lines)
		if detail != "" {
			lines = append(lines, render.Wrap(detail, w)...)
		}
	}
	if avail <= 0 || len(lines) <= avail {
		return lines, detailStart
	}
	out := make([]string, avail)
	copy(out, lines[:avail])
	more := fmt.Sprintf(" (+%d more lines)", len(lines)-avail)
	out[avail-1] = render.Truncate(out[avail-1], max(w-len(more), 4)) + more
	return out, detailStart
}

// PlacedRow is one display line or multi-row section header in the virtual scroll space.
type PlacedRow struct {
	IsHeader bool
	EntryIdx int
	Header   sectionhead.Header
	StartY   int
	Height   int
}

// Layout holds the placed display rows for one filtered slice of grouped entries.
type Layout struct {
	Placed     []PlacedRow
	CurRow     int
	TotalLines int
}

// DrawOpts controls match highlighting, link formatting, and hit registration.
type DrawOpts struct {
	Match     domain.FilterMatcher
	Highlight bool
	Home      string
	OnHit     func(render.HitZone)
}

// Variant resolves the active ui.section_header_style setting, defaulting to roomy.
func Variant(s page.Snapshot) sectionhead.Variant {
	if s != nil {
		if rec, ok := s.Record(domain.Ref{Kind: "setting", ID: domain.SectionHeaderStyleSetting}); ok {
			if raw := strings.TrimSpace(rec.StringProp("value")); raw != "" {
				return sectionhead.ParseVariant(raw)
			}
		}
	}
	return sectionhead.VariantRoomy
}

// HasGroups reports whether any item specifies a non-empty group title.
func HasGroups(n int, groupAt func(int) string) bool {
	for i := range n {
		if strings.TrimSpace(groupAt(i)) != "" {
			return true
		}
	}
	return false
}

// CoalesceOrder returns index order that keeps each group contiguous in order of
// first appearance while preserving relative order inside each group. Returns nil
// when items are already contiguous or have no groups.
func CoalesceOrder(n int, groupAt func(int) string) []int {
	if n <= 1 || !HasGroups(n, groupAt) {
		return nil
	}
	// Fast path: check if already contiguous.
	seen := make(map[string]int, 8)
	contiguous := true
	prev := ""
	for i := range n {
		g := strings.TrimSpace(groupAt(i))
		if i > 0 && g != prev {
			if _, ok := seen[g]; ok {
				contiguous = false
				break
			}
		}
		seen[g] = i
		prev = g
	}
	if contiguous {
		return nil
	}

	buckets := make([][]int, 0, 8)
	byKey := make(map[string]int, 8)
	for i := range n {
		g := strings.TrimSpace(groupAt(i))
		bi, ok := byKey[g]
		if !ok {
			bi = len(buckets)
			byKey[g] = bi
			buckets = append(buckets, nil)
		}
		buckets[bi] = append(buckets[bi], i)
	}
	order := make([]int, 0, n)
	for _, b := range buckets {
		order = append(order, b...)
	}
	return order
}

// FilterOrder filters indices 0..n-1 with scoreAt while keeping each group contiguous.
// Groups with a contiguous match (score >= domain.ScoreLabelSubstring) rank ahead of
// groups with only scattered fuzzy-subsequence matches; within each tier, original
// group appearance order is preserved. Inside each group, when subGroupAt yields
// non-empty keys, subgroups stay contiguous and rank by their best score.
func FilterOrder(n int, groupAt, subGroupAt func(int) string, scoreAt func(int) (int, bool)) []int {
	type hit struct{ idx, score int }
	type groupBucket struct {
		maxScore int
		hits     []hit
	}
	var groups []groupBucket
	byGroup := make(map[string]int, 8)
	for i := range n {
		g := strings.TrimSpace(groupAt(i))
		gi, ok := byGroup[g]
		if !ok {
			gi, byGroup[g] = len(groups), len(groups)
			groups = append(groups, groupBucket{})
		}
		if sc, matched := scoreAt(i); matched {
			if len(groups[gi].hits) == 0 || sc > groups[gi].maxScore {
				groups[gi].maxScore = sc
			}
			groups[gi].hits = append(groups[gi].hits, hit{i, sc})
		}
	}
	sort.SliceStable(groups, func(i, j int) bool {
		return groups[i].maxScore >= domain.ScoreLabelSubstring && groups[j].maxScore < domain.ScoreLabelSubstring
	})
	out := make([]int, 0, n)
	for _, gb := range groups {
		hits := gb.hits
		if len(hits) == 0 {
			continue
		}
		hasSub := false
		for _, h := range hits {
			if subGroupAt(h.idx) != "" {
				hasSub = true
				break
			}
		}
		if !hasSub {
			sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
			for _, h := range hits {
				out = append(out, h.idx)
			}
			continue
		}
		type subBucket struct {
			maxScore int
			hits     []hit
		}
		var subs []subBucket
		bySub := make(map[string]int, 8)
		for _, h := range hits {
			sg := subGroupAt(h.idx)
			si, ok := bySub[sg]
			if !ok {
				si, bySub[sg] = len(subs), len(subs)
				subs = append(subs, subBucket{maxScore: h.score})
			}
			subs[si].maxScore = max(subs[si].maxScore, h.score)
			subs[si].hits = append(subs[si].hits, h)
		}
		sort.SliceStable(subs, func(i, j int) bool { return subs[i].maxScore > subs[j].maxScore })
		for _, sb := range subs {
			sort.SliceStable(sb.hits, func(i, j int) bool { return sb.hits[i].score > sb.hits[j].score })
			for _, h := range sb.hits {
				out = append(out, h.idx)
			}
		}
	}
	return out
}

// Build constructs placed display rows and multi-row sectionhead headers for items.
func Build(items []Entry, cur int, variant sectionhead.Variant, pal render.Palette) Layout {
	return BuildWith(items, cur, variant, pal, true)
}

// BuildWith constructs placed display rows, optionally keeping top padding above the first header.
func BuildWith(items []Entry, cur int, variant sectionhead.Variant, pal render.Palette, omitFirstTop bool) Layout {
	if len(items) == 0 {
		return Layout{}
	}
	placed := make([]PlacedRow, 0, len(items)+8)
	curRow, y := 0, 0
	for i := 0; i < len(items); {
		title := strings.TrimSpace(items[i].Group)
		j := i + 1
		for j < len(items) && strings.TrimSpace(items[j].Group) == title {
			j++
		}
		if title != "" {
			first := items[i]
			right := fmt.Sprintf("%d", j-i)
			if ring := strings.TrimSpace(first.GroupRing); ring != "" {
				right = fmt.Sprintf("%s · %d", ring, j-i)
			}
			hdr := sectionhead.Header{
				Glyph:        "▸",
				Title:        title,
				Subtitle:     strings.TrimSpace(first.GroupSubtitle),
				Right:        right,
				Variant:      variant,
				Tone:         cmp.Or(strings.TrimSpace(first.GroupTone), "cyan"),
				SubtitleTone: "muted",
				RightTone:    "muted",
				BG:           pal.Surface,
				OmitTop:      omitFirstTop && len(placed) == 0,
			}
			h := sectionhead.Height(hdr)
			placed = append(placed, PlacedRow{IsHeader: true, EntryIdx: i, Header: hdr, StartY: y, Height: h})
			y += h
		}
		for k := i; k < j; k++ {
			if k == cur {
				curRow = len(placed)
			}
			placed = append(placed, PlacedRow{EntryIdx: k, StartY: y, Height: 1})
			y++
		}
		i = j
	}
	return Layout{Placed: placed, CurRow: curRow, TotalLines: y}
}

// SettleTop clamps the virtual top line to keep the focused item visible, pulling
// its immediately preceding section header into view when landing on the first item
// of a group.
func SettleTop(layout Layout, topLine, maxRows, scrolloff int, pastEnd bool) int {
	if len(layout.Placed) == 0 || maxRows <= 0 {
		return 0
	}
	curRow := max(0, min(layout.CurRow, len(layout.Placed)-1))
	curLine := layout.Placed[curRow].StartY
	startLine := list.ClampTopOpt(topLine, curLine, layout.TotalLines, maxRows, scrolloff, pastEnd)
	if curRow > 0 && layout.Placed[curRow-1].IsHeader {
		hdrTop := layout.Placed[curRow-1].StartY
		if startLine > hdrTop && curLine-hdrTop+1 <= maxRows {
			startLine = hdrTop
		}
	}
	return startLine
}

// ViewRange returns the inclusive first and last item indices visible in [topLine, topLine+maxRows).
func ViewRange(layout Layout, topLine, maxRows int) (viewTop, viewBottom int) {
	if len(layout.Placed) == 0 || maxRows <= 0 {
		return 0, 0
	}
	endLine := topLine + maxRows
	found := false
	for _, p := range layout.Placed {
		if p.IsHeader {
			continue
		}
		if p.StartY >= topLine && p.StartY < endLine {
			if !found {
				viewTop = p.EntryIdx
				found = true
			}
			viewBottom = p.EntryIdx
		}
	}
	if !found && layout.CurRow >= 0 && layout.CurRow < len(layout.Placed) {
		idx := layout.Placed[layout.CurRow].EntryIdx
		return idx, idx
	}
	return viewTop, viewBottom
}

// WheelTop advances the virtual top line by delta and clamps cur into the visible item range.
func WheelTop(layout Layout, topLine, cur, delta, maxRows, scrolloff int, pastEnd bool) (newTop, newCur int) {
	if len(layout.Placed) == 0 || maxRows <= 0 {
		return 0, 0
	}
	maxTop := max(0, layout.TotalLines-maxRows)
	if pastEnd {
		maxTop = list.MaxTopPastEnd(layout.TotalLines, maxRows, scrolloff)
	}
	newTop = max(0, min(maxTop, topLine+delta))
	vt, vb := ViewRange(layout, newTop, maxRows)
	newCur = max(vt, min(vb, cur))
	return newTop, newCur
}

// Draw paints grouped section headers and indented item rows inside r and returns
// the number of vertical display lines rendered.
func Draw(sc *render.Screen, r render.Rect, pal render.Palette, layout Layout, items []Entry, cur, topLine int, opts DrawOpts) int {
	if sc == nil || r.W <= 0 || r.H <= 0 || len(layout.Placed) == 0 {
		return 0
	}
	rowX, rowW := r.X+2, max(1, r.W-4)
	if r.W < 10 {
		rowX, rowW = r.X+1, max(1, r.W-2)
	}
	keyW, lblW, badgeW := columnWidths(items, rowW)
	y, rendered := r.Y, 0
	for _, p := range layout.Placed {
		if rendered >= r.H {
			break
		}
		if p.StartY+p.Height <= topLine {
			continue
		}
		rem := r.H - rendered
		if p.IsHeader {
			skip := max(0, topLine-p.StartY)
			n := drawHeaderClipped(sc, r.X, r.W, y, rem, skip, p.Header, pal)
			y += n
			rendered += n
			continue
		}
		if p.EntryIdx < 0 || p.EntryIdx >= len(items) {
			continue
		}
		drawItemRow(sc, r.X, r.W, rowX, rowW, y, keyW, lblW, badgeW, items[p.EntryIdx], p.EntryIdx, p.EntryIdx == cur, pal, opts)
		y++
		rendered++
	}
	return rendered
}

func columnWidths(items []Entry, rowW int) (keyW, lblW, badgeW int) {
	maxKey, maxLbl, maxBadge, anyDetail := 0, 0, 0, false
	for _, it := range items {
		if it.KeyCap != "" {
			maxKey = max(maxKey, runewidth.StringWidth(it.KeyCap))
		}
		maxLbl = max(maxLbl, runewidth.StringWidth(it.Label))
		if it.Badge != "" {
			maxBadge = max(maxBadge, min(16, runewidth.StringWidth(it.Badge)))
		}
		if it.Detail != "" {
			anyDetail = true
		}
	}
	remW := rowW
	if maxKey > 0 {
		keyW = min(max(6, maxKey), min(20, max(10, rowW/4)))
		remW = max(12, rowW-keyW-2)
	}
	badgeW = maxBadge
	if !anyDetail && badgeW == 0 {
		return keyW, remW, 0
	}
	capLbl := max(14, min(36, remW*42/100))
	if badgeW == 0 && anyDetail {
		capLbl = max(18, min(36, remW*50/100))
	}
	if !anyDetail && badgeW > 0 {
		capLbl = max(14, remW-badgeW-2)
	}
	lblW = min(max(14, maxLbl), capLbl)
	if badgeW > 0 && lblW+2+badgeW > remW {
		lblW = max(8, remW-badgeW-2)
	}
	return keyW, lblW, badgeW
}

func drawHeaderClipped(sc *render.Screen, x, w, y, maxH, skip int, hdr sectionhead.Header, pal render.Palette) int {
	if maxH <= 0 || w <= 0 {
		return 0
	}
	padTop, padBottom, _ := sectionhead.Metrics(hdr)
	totalH := padTop + 1 + padBottom
	if skip >= totalH {
		return 0
	}
	avail := min(maxH, totalH-skip)
	if skip > padTop {
		sc.FillRect(render.Rect{X: x, Y: y, W: w, H: avail}, ' ', pal.Muted, pal.Surface, 0)
		return avail
	}
	if skip > 0 {
		remTop := padTop - skip
		if remTop == 0 {
			hdr.OmitTop = true
		} else {
			hdr.PadTop = remTop
		}
	}
	endY := sectionhead.Draw(sc.Core(), pal, render.Rect{X: x, Y: y, W: w, H: avail}, hdr)
	return endY - y
}

func drawItemRow(sc *render.Screen, fullX, fullW, rowX, rowW, y, keyW, lblW, badgeW int, it Entry, idx int, focused bool, pal render.Palette, opts DrawOpts) {
	bg := pal.Surface
	if focused {
		bg = pal.FocusBg
		sc.FillRect(render.Rect{X: fullX, Y: y, W: fullW, H: 1}, ' ', pal.Text, bg, 0)
		sc.SetCell(fullX, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
	} else {
		sc.FillRect(render.Rect{X: fullX, Y: y, W: fullW, H: 1}, ' ', pal.Text, bg, 0)
	}
	if opts.OnHit != nil {
		opts.OnHit(render.HitZone{
			Rect:  render.Rect{X: fullX, Y: y, W: fullW, H: 1},
			Scope: "modal",
			Kind:  "item",
			ID:    it.ID,
			Index: idx,
		})
	}

	x := rowX
	right := rowX + rowW
	if keyW > 0 && x < right {
		if it.KeyCap != "" {
			kFG := pal.SemanticColor(cmp.Or(it.KeyCapTone, "amber"))
			searchbox.DrawHighlighted(sc, x, y, min(keyW, right-x), it.KeyCap, kFG, bg, vt.AttrBold, opts.Match.Spans(it.KeyCap), pal, opts.Highlight)
		}
		x += keyW + 2
	}

	titleFG, titleAttr := pal.Text, vt.Attr(0)
	if focused {
		titleAttr = vt.AttrBold
	} else if it.Dim {
		titleFG = pal.Muted
	}
	if x < right {
		searchbox.DrawHighlighted(sc, x, y, min(lblW, right-x), it.Label, titleFG, bg, titleAttr, opts.Match.Spans(it.Label), pal, opts.Highlight)
		x += lblW + 2
	}
	if badgeW > 0 && x < right {
		if it.Badge != "" {
			bText := render.Truncate(it.Badge, min(badgeW, right-x))
			bFG := pal.SemanticColor(cmp.Or(it.Color, "muted"))
			bAttr := vt.AttrBold
			if strings.EqualFold(it.Badge, "off") || (it.Dim && !focused) {
				bFG = pal.Muted
				bAttr = 0
			}
			sc.DrawTruncated(x, y, min(badgeW, right-x), bText, bFG, bg, bAttr)
		}
		x += badgeW + 2
	}

	if detailW := right - x; detailW >= 8 && it.Detail != "" {
		det := FormatDetailPath(it.Detail, detailW, opts.Home)
		linkURI := DetailLinkURI(it.Link, it.Detail)
		fg, attr := pal.Muted, vt.Attr(0)
		if linkURI != "" {
			fg, attr = pal.Sky, vt.AttrUnderline
		}
		endX := searchbox.DrawHighlighted(sc, x, y, detailW, det, fg, bg, attr, opts.Match.LiteralSpans(det), pal, opts.Highlight)
		if linkURI != "" && endX > x {
			sc.SetLinkRange(x, endX, y, vt.Link{URI: linkURI})
		}
	}
}

// DetailLinkURI returns a clickable OSC-8 terminal URI for link or path/URL details.
func DetailLinkURI(link, detail string) string {
	if s := strings.TrimSpace(link); s != "" {
		return s
	}
	raw := strings.TrimSpace(detail)
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "https://") || strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "file://") {
		if fields := strings.Fields(raw); len(fields) > 0 {
			return fields[0]
		}
		return raw
	}
	path := strings.TrimPrefix(raw, "@")
	if strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			path = home + strings.TrimPrefix(path, "~")
		}
	}
	if strings.HasPrefix(path, "/") {
		return (&url.URL{Scheme: "file", Path: path}).String()
	}
	return ""
}

// FormatDetailPath shortens long filesystem paths while preserving the trailing filename
// and parent directory so attachment and file rows remain distinguishable.
func FormatDetailPath(detail string, width int, home string) string {
	if width <= 0 || runewidth.StringWidth(detail) <= width {
		return detail
	}
	prefix, p := "", detail
	if strings.HasPrefix(p, "@") {
		prefix, p = "@", p[1:]
	}
	if !strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "~/") {
		return detail
	}
	if home != "" && strings.HasPrefix(p, home+"/") {
		p = "~" + strings.TrimPrefix(p, home)
	}
	full := prefix + p
	if runewidth.StringWidth(full) <= width {
		return full
	}
	head := prefix + "/…/"
	if strings.HasPrefix(p, "~/") {
		head = prefix + "~/…/"
	}
	avail := width - runewidth.StringWidth(head)
	if avail <= 2 {
		return runewidth.Truncate(full, width, "…")
	}
	segs := strings.Split(strings.Trim(p, "/"), "/")
	tail := segs[len(segs)-1]
	for i := len(segs) - 2; i >= 0; i-- {
		cand := segs[i] + "/" + tail
		if runewidth.StringWidth(cand) <= avail {
			tail = cand
		} else {
			break
		}
	}
	if runewidth.StringWidth(tail) > avail {
		rs := []rune(tail)
		for len(rs) > 1 && runewidth.StringWidth(string(rs)) > avail {
			rs = rs[1:]
		}
		return head + string(rs)
	}
	return head + tail
}
