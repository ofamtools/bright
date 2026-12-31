// Package glyphs is a categorized 2D visual table picker for icon, glyph, and emoji fields.
package glyphs

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/mattn/go-runewidth"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/o-edit/textedit"
)

// Ask configures an icon/glyph/emoji table picker dialog.
type Ask struct {
	Title   string
	Current string
}

// Results emitted via page.Result.
type (
	Picked    struct{ Glyph string }
	Cancelled struct{}
)

type Page struct {
	title     string
	current   string
	all       []Glyph
	catIdx    int
	buf       *textedit.Buffer
	customBuf *textedit.Buffer
	editing   bool
	custom    bool
	cursor    int
	topRow    int
	cols      int
	lastW     int
	lastH     int
	host      *declarative.Host
	see       *sight
}

func Spec(ask Ask) page.Spec {
	return page.Spec{
		New: func() page.Page {
			all := slices.Clone(Known)
			cur := strings.TrimSpace(ask.Current)
			isCurrent := func(g Glyph) bool { return g.Symbol == cur }
			if cur != "" && !slices.ContainsFunc(all, isCurrent) {
				all = append(all, Glyph{Symbol: cur, Name: "current", Category: "Objects", Keywords: "current custom"})
			}
			slices.SortStableFunc(all, byName)
			start := max(0, slices.IndexFunc(all, isCurrent))
			return (&Page{
				title:     cmp.Or(strings.TrimSpace(ask.Title), "Pick Icon / Glyph"),
				current:   cur,
				all:       all,
				buf:       textedit.New(""),
				customBuf: textedit.New(cur),
				cursor:    start,
				cols:      4,
			}).initHost()
		},
		Keys:      keys(),
		KeysFirst: true,
	}
}

// byName is the order in which the grid shows glyphs, down each column.
func byName(a, b Glyph) int {
	return cmp.Or(
		strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)),
		cmp.Compare(a.Symbol, b.Symbol),
	)
}

func keys() []page.Key {
	cmd := func(name string) page.Command { return page.Command{Name: name} }
	rows := []page.Key{
		{Name: "esc", Mode: "insert", Intent: cmd("normal")},
		{Name: "enter", Mode: "insert", When: "customInput", Intent: cmd("confirm_custom")},
		{Name: "enter", Mode: "insert", Intent: cmd("normal")},
		{Name: "enter", Mode: "normal", Intent: cmd("confirm")},
		{Name: "esc", Mode: "normal", Intent: cmd("close")},
		{Name: "q", Mode: "normal", Intent: cmd("close")},
		{Name: "tab", Mode: "normal", Intent: cmd("next_cat")},
		{Name: "backtab", Mode: "normal", Intent: cmd("prev_cat")},
		{Name: "h", Mode: "normal", Intent: cmd("left")},
		{Name: "left", Mode: "normal", Intent: cmd("left")},
		{Name: "l", Mode: "normal", Intent: cmd("right")},
		{Name: "right", Mode: "normal", Intent: cmd("right")},
		{Name: "j", Mode: "normal", Intent: cmd("down")},
		{Name: "down", Mode: "normal", Intent: cmd("down")},
		{Name: "k", Mode: "normal", Intent: cmd("up")},
		{Name: "up", Mode: "normal", Intent: cmd("up")},
		{Name: "ctrl+n", Mode: "normal", Intent: cmd("down")},
		{Name: "ctrl+p", Mode: "normal", Intent: cmd("up")},
		{Name: "g", Mode: "normal", Intent: cmd("first")},
		{Name: "G", Mode: "normal", Intent: cmd("last")},
		{Name: "c", Mode: "normal", Intent: cmd("custom")},
	}
	// `/` is routed through the reusable `minor.trait.filter_bar` component minor mode.
	for _, k := range []string{"i", "a", "A"} {
		rows = append(rows, page.Key{Name: k, Mode: "normal", Intent: cmd("filter")})
	}
	return rows
}

func (p *Page) centeredSearchEnabled(s page.Snapshot) bool {
	return s == nil || s.Flag(domain.GlyphsCenteredSearchSetting, true)
}

func (p *Page) filterMode(s page.Snapshot) domain.FilterModeSpec {
	if s == nil {
		return domain.ResolveFilterMode(nil, "")
	}
	return s.FilterMode("*")
}

func (p *Page) filtered(s page.Snapshot) []Glyph {
	cat := Categories[p.catIdx%len(Categories)]
	var base []Glyph
	if cat == "All" {
		base = p.all
	} else {
		for _, g := range p.all {
			if g.Category == cat {
				base = append(base, g)
			}
		}
	}
	q := strings.TrimSpace(p.buf.String())
	if q == "" {
		return base
	}
	mode := p.filterMode(s)
	matcher := domain.CompileFilterMode(mode, q)
	if matcher.IsEmpty() {
		return base
	}
	type scored struct {
		g     Glyph
		score int
	}
	var hits []scored
	singleFuzzy := domain.NormalizeMatchType(mode.MatchType) == "fuzzy" && !strings.ContainsAny(q, " \t")
	for _, g := range base {
		sc, ok := matchGlyph(matcher, g, singleFuzzy)
		if ok {
			hits = append(hits, scored{g: g, score: sc})
		}
	}
	slices.SortStableFunc(hits, func(a, b scored) int {
		return cmp.Compare(b.score, a.score)
	})
	out := make([]Glyph, len(hits))
	for i, h := range hits {
		out[i] = h.g
	}
	return out
}

func matchGlyph(matcher domain.FilterMatcher, g Glyph, singleFuzzy bool) (int, bool) {
	if !singleFuzzy {
		hay := g.Symbol + " " + g.Name + " " + g.Category + " " + g.Keywords
		return matcher.MatchFields(g.Name, g.Symbol, hay)
	}
	best, matched := 0, false
	if sc, ok := matcher.MatchFields(g.Name, g.Symbol, g.Name); ok {
		best, matched = sc+1000, true
	}
	for _, tok := range strings.Fields(g.Keywords) {
		if sc, ok := matcher.MatchFields(tok, "", tok); ok && (!matched || sc+200 > best) {
			best, matched = sc+200, true
		}
	}
	for _, tok := range strings.Fields(g.Category) {
		if sc, ok := matcher.MatchFields(tok, "", tok); ok && (!matched || sc > best) {
			best, matched = sc, true
		}
	}
	return best, matched
}

func (p *Page) activeBuf() *textedit.Buffer {
	if p.custom {
		return p.customBuf
	}
	return p.buf
}

func (p *Page) gridCols(w int) int {
	iw := max(16, w-4)
	return max(1, min(6, iw/19))
}

func categoryRows(iw int) int {
	if iw < 16 {
		iw = 16
	}
	rows, cx := 1, 0
	for _, cat := range Categories {
		bw := runewidth.StringWidth(categoryTabLabel(cat)) + 2
		if cx > 0 && cx+bw > iw {
			rows++
			cx = 0
		}
		cx += bw + 1
	}
	return min(4, max(1, rows))
}

func (p *Page) layoutHeights(s page.Snapshot, w, h int) (barH, catH, previewH, gridRows int) {
	iw := max(16, w-4)
	barH = 1
	if !p.custom && p.centeredSearchEnabled(s) && h >= 16 && iw >= 24 {
		barH = 3
	}
	catH = categoryRows(iw)
	if h <= 0 {
		return barH, catH, 4, 6
	}
	bodyH := max(1, h-(5+barH+catH))
	if bodyH >= 7 {
		previewH = 4
	}
	gridRows = max(1, bodyH-previewH)
	return barH, catH, previewH, gridRows
}

func (p *Page) visibleGridRows(s page.Snapshot, w, h int) int {
	_, _, _, gridRows := p.layoutHeights(s, w, h)
	return gridRows
}

func (p *Page) totalGridRows(n int) int {
	cols := max(1, p.cols)
	if n <= 0 {
		return 0
	}
	return (n + cols - 1) / cols
}

func (p *Page) settle(s page.Snapshot, n int) {
	if p.lastW > 0 {
		p.cols = p.gridCols(p.lastW)
	}
	if n <= 0 {
		p.cursor, p.topRow = 0, 0
		return
	}
	p.cursor = max(0, min(p.cursor, n-1))
	totalRows := max(1, p.totalGridRows(n))
	row := p.cursor % totalRows
	vis := p.visibleGridRows(s, p.lastW, p.lastH)
	if row < p.topRow {
		p.topRow = row
	} else if row >= p.topRow+vis {
		p.topRow = row - vis + 1
	}
	p.topRow = max(0, min(p.topRow, max(0, totalRows-vis)))
}

// laidOut is a copy of the page settled for a box, so that drawing changes nothing.
func (p *Page) laidOut(s page.Snapshot, w, h, n int) *Page {
	v := *p
	v.lastW, v.lastH = w, h
	v.settle(s, n)
	return &v
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	items := p.filtered(s)
	extra := map[string]string{}
	modeFor := "*"
	if p.custom {
		extra["customInput"] = "true"
		modeFor = ""
	}
	buf := p.activeBuf()
	barH, catH, previewH, _ := p.layoutHeights(s, p.lastW, p.lastH)
	return page.Facts{
		Editing:    p.editing,
		ModeFor:    modeFor,
		Caret:      buf.Cursor(),
		TextLen:    buf.Len(),
		EditText:   buf.String(),
		Guards:     map[string]string{"filterField": "true"},
		MinorModes: []string{"minor.trait.filter_bar"},
		Cursor: page.Cursor{
			At:        max(0, min(p.cursor, max(0, len(items)-1))),
			Size:      len(items),
			Columns:   max(1, p.cols),
			Chrome:    5 + barH + catH + previewH,
			RowHeight: 1,
		},
		Extra: extra,
	}
}

func (p *Page) onSearchMutated(s page.Snapshot) {
	if strings.TrimSpace(p.buf.String()) != "" && p.catIdx != 0 {
		p.catIdx = 0
	}
	p.cursor, p.topRow = 0, 0
	p.settle(s, len(p.filtered(s)))
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	items := p.filtered(s)
	switch in := in.(type) {
	case page.Settle:
		p.lastW, p.lastH = in.W, in.H
		p.settle(s, len(items))
	case page.Type:
		if !p.editing {
			return nil
		}
		if p.custom {
			p.customBuf.TypeRune(in.Rune)
		} else if searchbox.TypeRune(p.buf, in.Rune) {
			p.onSearchMutated(s)
		}
	case page.ReplaceText:
		p.activeBuf().ReplaceBeforeCaret(in.Back, in.Text)
		if !p.custom {
			p.onSearchMutated(s)
		}
	case page.Edit:
		if !p.editing {
			return nil
		}
		if !p.custom && (in.Op == "previous" || in.Op == "next") {
			if in.Op == "previous" {
				p.moveVisual(s, 0, -1, len(items))
			} else {
				p.moveVisual(s, 0, 1, len(items))
			}
			return nil
		}
		if p.activeBuf().ApplyReadline(in.Op) && !p.custom {
			p.onSearchMutated(s)
		}
	case page.Select:
		if len(items) > 0 {
			p.cursor = max(0, min(in.Index, len(items)-1))
			p.settle(s, len(items))
		}
	case page.Click:
		switch in.Kind {
		case "search":
			p.editing, p.custom = true, false
			p.buf.ApplyReadline("end")
		case "search_clear":
			p.buf.Clear()
			p.editing, p.custom = true, false
			p.cursor, p.topRow = 0, 0
			p.settle(s, len(p.filtered(s)))
		case "bg":
			p.editing, p.custom = false, false
		case "cat":
			p.editing, p.custom = false, false
			if idx, err := strconv.Atoi(in.ID); err == nil && idx >= 0 && idx < len(Categories) {
				p.catIdx, p.cursor, p.topRow = idx, 0, 0
				p.settle(s, len(p.filtered(s)))
			}
		case "glyph":
			p.editing, p.custom = false, false
			if in.Index >= 0 && in.Index < len(items) {
				p.cursor = in.Index
				p.settle(s, len(items))
				if in.Double {
					return p.command("confirm", s, items)
				}
			}
		}
	case page.Wheel:
		p.moveVisual(s, 0, in.Delta, len(items))
	case page.Command:
		return p.command(in.Name, s, items)
	}
	return nil
}

// moveVisual moves the cursor visually in the column-major grid (dCol left/right, dRow up/down).
func (p *Page) moveVisual(s page.Snapshot, dCol, dRow, n int) {
	if n <= 0 {
		return
	}
	totalRows := max(1, p.totalGridRows(n))
	cur := max(0, min(p.cursor, n-1))
	col := cur / totalRows
	row := cur % totalRows

	if dRow != 0 {
		colStart := col * totalRows
		colLen := min(totalRows, n-colStart)
		nextRow := max(0, min(row+dRow, colLen-1))
		p.cursor = colStart + nextRow
		p.settle(s, n)
		return
	}
	if dCol != 0 {
		numCols := (n + totalRows - 1) / totalRows
		nextCol := max(0, min(col+dCol, numCols-1))
		colStart := nextCol * totalRows
		colLen := min(totalRows, n-colStart)
		nextRow := max(0, min(row, colLen-1))
		p.cursor = colStart + nextRow
		p.settle(s, n)
	}
}

func (p *Page) command(name string, s page.Snapshot, items []Glyph) []page.Effect {
	switch name {
	case "normal":
		p.editing, p.custom = false, false
	case "filter":
		p.editing, p.custom = true, false
		p.buf.ApplyReadline("end")
	case "reset":
		p.cursor, p.topRow = 0, 0
		p.settle(s, len(p.filtered(s)))
	case "custom":
		p.editing, p.custom = true, true
		p.customBuf.ApplyReadline("end")
	case "confirm_custom":
		if val := strings.TrimSpace(p.customBuf.String()); val != "" {
			return []page.Effect{page.Close{}, page.Result{Value: Picked{Glyph: val}}}
		}
		p.editing, p.custom = false, false
	case "next_cat":
		p.catIdx = (p.catIdx + 1) % len(Categories)
		p.cursor, p.topRow = 0, 0
		p.settle(s, len(p.filtered(s)))
	case "prev_cat":
		p.catIdx = (p.catIdx - 1 + len(Categories)) % len(Categories)
		p.cursor, p.topRow = 0, 0
		p.settle(s, len(p.filtered(s)))
	case "left":
		p.moveVisual(s, -1, 0, len(items))
	case "right":
		p.moveVisual(s, 1, 0, len(items))
	case "down":
		p.moveVisual(s, 0, 1, len(items))
	case "up":
		p.moveVisual(s, 0, -1, len(items))
	case "first":
		p.cursor = 0
		p.settle(s, len(items))
	case "last":
		p.cursor = max(0, len(items)-1)
		p.settle(s, len(items))
	case "confirm":
		if len(items) == 0 {
			return nil // a symbol of one's own goes through "custom", never through the filter
		}
		g := items[max(0, min(p.cursor, len(items)-1))]
		return []page.Effect{page.Close{}, page.Result{Value: Picked{Glyph: g.Symbol}}}
	case "close":
		return []page.Effect{page.Close{}, page.Result{Value: Cancelled{}}}
	}
	return nil
}
