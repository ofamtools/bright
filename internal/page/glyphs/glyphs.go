// Package glyphs is a categorized 2D visual table picker for icon and glyph fields.
package glyphs

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/o-edit/textedit"
)

// Ask configures an icon/glyph table picker dialog.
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
	for _, k := range []string{"/", "i", "a", "A"} {
		rows = append(rows, page.Key{Name: k, Mode: "normal", Intent: cmd("filter")})
	}
	return rows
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
	matcher := domain.CompileFilterMode(p.filterMode(s), q)
	if matcher.IsEmpty() {
		return base
	}
	var out []Glyph
	for _, g := range base {
		hay := g.Symbol + " " + g.Name + " " + g.Category + " " + g.Keywords
		if _, ok := matcher.MatchFields(g.Name, g.Symbol, hay); ok {
			out = append(out, g)
		}
	}
	return out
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

func (p *Page) visibleGridRows(h int) int {
	if h <= 0 {
		return 6
	}
	return max(1, h-11)
}

func (p *Page) totalGridRows(n int) int {
	cols := max(1, p.cols)
	if n <= 0 {
		return 0
	}
	return (n + cols - 1) / cols
}

func (p *Page) settle(n int) {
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
	vis := p.visibleGridRows(p.lastH)
	if row < p.topRow {
		p.topRow = row
	} else if row >= p.topRow+vis {
		p.topRow = row - vis + 1
	}
	p.topRow = max(0, min(p.topRow, max(0, totalRows-vis)))
}

// laidOut is a copy of the page settled for a box, so that drawing changes nothing.
func (p *Page) laidOut(w, h, n int) *Page {
	v := *p
	v.lastW, v.lastH = w, h
	v.settle(n)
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
	return page.Facts{
		Editing:  p.editing,
		ModeFor:  modeFor,
		Caret:    buf.Cursor(),
		TextLen:  buf.Len(),
		EditText: buf.String(),
		Cursor: page.Cursor{
			At:        max(0, min(p.cursor, max(0, len(items)-1))),
			Size:      len(items),
			Columns:   max(1, p.cols),
			Chrome:    11,
			RowHeight: 1,
		},
		Extra: extra,
	}
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	items := p.filtered(s)
	switch in := in.(type) {
	case page.Settle:
		p.lastW, p.lastH = in.W, in.H
		p.settle(len(items))
	case page.Type:
		if !p.editing {
			return nil
		}
		if p.custom {
			p.customBuf.TypeRune(in.Rune)
		} else if searchbox.TypeRune(p.buf, in.Rune) {
			p.cursor = 0
			p.settle(len(p.filtered(s)))
		}
	case page.ReplaceText:
		p.activeBuf().ReplaceBeforeCaret(in.Back, in.Text)
		if !p.custom {
			p.cursor = 0
			p.settle(len(p.filtered(s)))
		}
	case page.Edit:
		if !p.editing {
			return nil
		}
		if !p.custom && (in.Op == "previous" || in.Op == "next") {
			if in.Op == "previous" {
				p.moveVisual(0, -1, len(items))
			} else {
				p.moveVisual(0, 1, len(items))
			}
			return nil
		}
		if p.activeBuf().ApplyReadline(in.Op) && !p.custom {
			p.cursor = 0
			p.settle(len(p.filtered(s)))
		}
	case page.Select:
		if len(items) > 0 {
			p.cursor = max(0, min(in.Index, len(items)-1))
			p.settle(len(items))
		}
	case page.Click:
		switch in.Kind {
		case "cat":
			if idx, err := strconv.Atoi(in.ID); err == nil && idx >= 0 && idx < len(Categories) {
				p.catIdx, p.cursor, p.topRow = idx, 0, 0
				p.settle(len(p.filtered(s)))
			}
		case "glyph":
			if in.Index >= 0 && in.Index < len(items) {
				p.cursor = in.Index
				p.settle(len(items))
				if in.Double {
					return p.command("confirm", s, items)
				}
			}
		}
	case page.Wheel:
		p.moveVisual(0, in.Delta, len(items))
	case page.Command:
		return p.command(in.Name, s, items)
	}
	return nil
}

// moveVisual moves the cursor visually in the column-major grid (dCol left/right, dRow up/down).
func (p *Page) moveVisual(dCol, dRow, n int) {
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
		p.settle(n)
		return
	}
	if dCol != 0 {
		numCols := (n + totalRows - 1) / totalRows
		nextCol := max(0, min(col+dCol, numCols-1))
		colStart := nextCol * totalRows
		colLen := min(totalRows, n-colStart)
		nextRow := max(0, min(row, colLen-1))
		p.cursor = colStart + nextRow
		p.settle(n)
	}
}

func (p *Page) command(name string, s page.Snapshot, items []Glyph) []page.Effect {
	switch name {
	case "normal":
		p.editing, p.custom = false, false
	case "filter":
		p.editing, p.custom = true, false
		p.buf.ApplyReadline("end")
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
		p.settle(len(p.filtered(s)))
	case "prev_cat":
		p.catIdx = (p.catIdx - 1 + len(Categories)) % len(Categories)
		p.cursor, p.topRow = 0, 0
		p.settle(len(p.filtered(s)))
	case "left":
		p.moveVisual(-1, 0, len(items))
	case "right":
		p.moveVisual(1, 0, len(items))
	case "down":
		p.moveVisual(0, 1, len(items))
	case "up":
		p.moveVisual(0, -1, len(items))
	case "first":
		p.cursor = 0
		p.settle(len(items))
	case "last":
		p.cursor = max(0, len(items)-1)
		p.settle(len(items))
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
