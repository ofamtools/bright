// Package colorpick is a visual color swatch grid picker supporting both semantic palette names
// and TrueColor #RRGGBB hex codes (with live custom hex input).
package colorpick

import (
	"cmp"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/o-edit/textedit"
)

// Ask configures a color picker dialog.
type Ask struct {
	Title   string
	Current string
	HexMode bool
	Options []string
}

// Results emitted via page.Result.
type (
	Picked    struct{ Value string }
	Cancelled struct{}
)

type Page struct {
	title, current, hexErr             string
	hexMode, editing, hexInput         bool
	swatches                           []Swatch
	buf, hexBuf                        *textedit.Buffer
	cursor, topRow, cols, lastW, lastH int
	host                               *declarative.Host
	see                                *sight
}

func Spec(ask Ask) page.Spec {
	return page.Spec{
		New: func() page.Page {
			sw := buildSwatches(ask)
			cur := 0
			want := strings.TrimSpace(ask.Current)
			if ask.HexMode {
				if norm, ok := NormalizeHex(want); ok {
					want = norm
				}
			}
			for i, s := range sw {
				if (ask.HexMode && strings.EqualFold(s.Hex, want)) || strings.EqualFold(s.Name, want) {
					cur = i
					break
				}
			}
			initHex := "#"
			if norm, ok := NormalizeHex(ask.Current); ok {
				initHex = norm
			}
			return (&Page{
				title:    cmp.Or(strings.TrimSpace(ask.Title), "Pick Color"),
				current:  want,
				hexMode:  ask.HexMode,
				swatches: sw,
				buf:      textedit.New(""),
				hexBuf:   textedit.New(initHex),
				cursor:   cur,
				cols:     3,
			}).initHost()
		},
		Keys: keys(ask.HexMode),
	}
}

func keys(hexMode bool) []page.Key {
	cmd := func(name string) page.Command { return page.Command{Name: name} }
	rows := []page.Key{
		{Name: "esc", Mode: "insert", Intent: cmd("normal")},
		{Name: "enter", Mode: "insert", When: "hexInput", Intent: cmd("confirm_hex")},
		{Name: "enter", Mode: "insert", Intent: cmd("normal")},
	}
	for _, pair := range [][2]string{
		{"enter", "confirm"}, {"esc", "close"}, {"q", "close"},
		{"/", "filter"}, {"i", "filter"}, {"a", "filter"}, {"A", "filter"},
	} {
		rows = append(rows, page.Key{Name: pair[0], Mode: "normal", Intent: cmd(pair[1])})
	}
	if hexMode {
		rows = append(rows, page.Key{Name: "#", Mode: "normal", Intent: cmd("hex_input")}, page.Key{Name: "c", Mode: "normal", Intent: cmd("hex_input")})
	}
	return rows
}

func (p *Page) filterMode(s page.Snapshot) domain.FilterModeSpec {
	if s == nil {
		return domain.ResolveFilterMode(nil, "")
	}
	return s.FilterMode("*")
}

func (p *Page) filtered(s page.Snapshot) []Swatch {
	q := strings.TrimSpace(p.buf.String())
	if q == "" {
		return p.swatches
	}
	matcher := domain.CompileFilterMode(p.filterMode(s), q)
	if matcher.IsEmpty() {
		return p.swatches
	}
	var out []Swatch
	for _, sw := range p.swatches {
		if _, ok := matcher.MatchFields(sw.Name, sw.Hex, sw.Name+" "+sw.Hex+" "+sw.Group); ok {
			out = append(out, sw)
		}
	}
	if p.hexMode {
		if norm, ok := NormalizeHex(q); ok && !slices.ContainsFunc(out, func(sw Swatch) bool { return strings.EqualFold(sw.Hex, norm) }) {
			out = append([]Swatch{{Name: "custom", Hex: norm, Group: "Custom"}}, out...)
		}
	}
	return out
}

func (p *Page) activeBuf() *textedit.Buffer {
	if p.hexInput {
		return p.hexBuf
	}
	return p.buf
}

func (p *Page) gridCols(w int) int {
	cellW := 18
	if p.hexMode {
		cellW = 22
	}
	return max(1, min(5, max(16, w-4)/cellW))
}

func (p *Page) visibleGridRows(h int) int {
	if h <= 0 {
		return 6
	}
	return max(1, h-10)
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
	row := p.cursor / max(1, p.cols)
	vis := p.visibleGridRows(p.lastH)
	totalRows := (n + p.cols - 1) / p.cols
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
	if p.hexInput {
		extra["hexInput"] = "true"
		modeFor = ""
	}
	buf := p.activeBuf()
	return page.Facts{
		Editing: p.editing, ModeFor: modeFor, Caret: buf.Cursor(), TextLen: buf.Len(), EditText: buf.String(),
		Cursor: page.Cursor{At: max(0, min(p.cursor, max(0, len(items)-1))), Size: len(items), Columns: max(1, p.cols), Chrome: 10, RowHeight: 1},
		Extra:  extra,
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
		if p.hexInput {
			p.hexErr = ""
			p.hexBuf.TypeRune(in.Rune)
			return nil
		}
		if !searchbox.TypeRune(p.buf, in.Rune) {
			return nil
		}
		p.cursor = 0
		p.settle(len(p.filtered(s)))
	case page.ReplaceText:
		p.hexErr = ""
		p.activeBuf().ReplaceBeforeCaret(in.Back, in.Text)
		if !p.hexInput {
			p.cursor = 0
			p.settle(len(p.filtered(s)))
		}
	case page.Edit:
		if !p.editing {
			return nil
		}
		if !p.hexInput && (in.Op == "previous" || in.Op == "next") {
			step := 1
			if in.Op == "previous" {
				step = -1
			}
			p.moveBy(step, len(items))
			return nil
		}
		if p.activeBuf().ApplyReadline(in.Op) && !p.hexInput {
			p.cursor = 0
			p.settle(len(p.filtered(s)))
		}
	case page.Select:
		if len(items) > 0 {
			p.cursor = max(0, min(in.Index, len(items)-1))
			p.settle(len(items))
		}
	case page.Click:
		if in.Kind == "swatch" && in.Index >= 0 && in.Index < len(items) {
			p.cursor = in.Index
			p.settle(len(items))
			if in.Double {
				return p.command("confirm", items)
			}
		}
	case page.Wheel:
		p.moveBy(in.Delta*max(1, p.cols), len(items))
	case page.Command:
		return p.command(in.Name, items)
	}
	return nil
}

func (p *Page) moveBy(delta, n int) {
	if n <= 0 {
		return
	}
	p.cursor = max(0, min(p.cursor+delta, n-1))
	p.settle(n)
}

func (p *Page) command(name string, items []Swatch) []page.Effect {
	switch name {
	case "normal":
		p.editing, p.hexInput, p.hexErr = false, false, ""
	case "filter":
		p.editing, p.hexInput, p.hexErr = true, false, ""
		p.buf.ApplyReadline("end")
	case "hex_input":
		if p.hexMode {
			p.editing, p.hexInput, p.hexErr = true, true, ""
			if strings.TrimSpace(p.hexBuf.String()) == "" {
				p.hexBuf.Set("#")
			}
			p.hexBuf.ApplyReadline("end")
		}
	case "confirm_hex":
		if norm, ok := NormalizeHex(p.hexBuf.String()); ok {
			return []page.Effect{page.Close{}, page.Result{Value: Picked{Value: norm}}}
		}
		p.hexErr = "Enter 3 or 6 hex digits (e.g. #38BDF8)"
	case "left":
		p.moveBy(-1, len(items))
	case "right":
		p.moveBy(1, len(items))
	case "down":
		p.moveBy(max(1, p.cols), len(items))
	case "up":
		p.moveBy(-max(1, p.cols), len(items))
	case "first":
		p.cursor = 0
		p.settle(len(items))
	case "last":
		p.cursor = max(0, len(items)-1)
		p.settle(len(items))
	case "confirm":
		if len(items) == 0 {
			if p.hexMode {
				if norm, ok := NormalizeHex(p.buf.String()); ok {
					return []page.Effect{page.Close{}, page.Result{Value: Picked{Value: norm}}}
				}
			}
			return nil
		}
		sw := items[max(0, min(p.cursor, len(items)-1))]
		val := sw.Name
		if p.hexMode {
			val = sw.Hex
		}
		return []page.Effect{page.Close{}, page.Result{Value: Picked{Value: val}}}
	case "close":
		return []page.Effect{page.Close{}, page.Result{Value: Cancelled{}}}
	}
	return nil
}
