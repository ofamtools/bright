package neon

import (
	"fmt"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type gfDiffLine struct {
	oldNum int
	newNum int
	kind   byte // ' ', '+', '-', '@'
	oldTxt string
	newTxt string
}

type gfDiffFile struct {
	path  string
	adds  int
	dels  int
	lines []gfDiffLine
}

type gfargoRecord struct {
	files      []gfDiffFile
	fileIdx    int
	scroll     int
	forceUnify bool
	ascii      bool
}

func newGfargoRecord() proto.Component {
	return &gfargoRecord{
		files: []gfDiffFile{
			{
				path: "internal/mux/resize.go",
				adds: 5, dels: 3,
				lines: []gfDiffLine{
					{kind: '@', oldTxt: "@@ -38,9 +38,11 @@ func (m *Multiplexer) Resize", newTxt: "@@ -38,9 +38,11 @@ func (m *Multiplexer) Resize"},
					{oldNum: 38, newNum: 38, kind: ' ', oldTxt: "func (m *Multiplexer) Resize(id string, w, h int) {", newTxt: "func (m *Multiplexer) Resize(id string, w, h int) {"},
					{oldNum: 39, newNum: 39, kind: ' ', oldTxt: "    if w < 1 || h < 1 { return }", newTxt: "    if w < 1 || h < 1 { return }"},
					{oldNum: 40, newNum: 0, kind: '-', oldTxt: "    m.mu.Lock()", newTxt: ""},
					{oldNum: 41, newNum: 0, kind: '-', oldTxt: "    defer m.mu.Unlock()", newTxt: ""},
					{oldNum: 42, newNum: 0, kind: '-', oldTxt: "    m.sessions[id].Resize(w, h)", newTxt: ""},
					{oldNum: 0, newNum: 40, kind: '+', oldTxt: "", newTxt: "    s := m.lookup(id)"},
					{oldNum: 0, newNum: 41, kind: '+', oldTxt: "", newTxt: "    if s == nil { return }"},
					{oldNum: 0, newNum: 42, kind: '+', oldTxt: "", newTxt: "    s.Resize(w, h)"},
					{oldNum: 43, newNum: 43, kind: ' ', oldTxt: "}", newTxt: "}"},
					{kind: '@', oldTxt: "@@ -82,4 +84,6 @@ func (m *Multiplexer) lookup", newTxt: "@@ -82,4 +84,6 @@ func (m *Multiplexer) lookup"},
					{oldNum: 0, newNum: 84, kind: '+', oldTxt: "", newTxt: "func (m *Multiplexer) lookup(id string) *paneSession {"},
					{oldNum: 0, newNum: 85, kind: '+', oldTxt: "", newTxt: "    m.mu.RLock(); defer m.mu.RUnlock(); return m.sessions[id]"},
					{oldNum: 83, newNum: 86, kind: ' ', oldTxt: "}", newTxt: "}"},
				},
			},
			{
				path: "internal/mux/mux_test.go",
				adds: 4, dels: 0,
				lines: []gfDiffLine{
					{kind: '@', oldTxt: "@@ -112,3 +112,7 @@ TestResizeConcurrentSnapshot", newTxt: "@@ -112,3 +112,7 @@ TestResizeConcurrentSnapshot"},
					{oldNum: 112, newNum: 112, kind: ' ', oldTxt: "func TestResizeConcurrentSnapshot(t *testing.T) {", newTxt: "func TestResizeConcurrentSnapshot(t *testing.T) {"},
					{oldNum: 0, newNum: 113, kind: '+', oldTxt: "", newTxt: "    m := New()"},
					{oldNum: 0, newNum: 114, kind: '+', oldTxt: "", newTxt: "    m.Resize(\"p-14\", 120, 36)"},
					{oldNum: 0, newNum: 115, kind: '+', oldTxt: "", newTxt: "    _ = m.Snapshot(\"p-14\")"},
					{oldNum: 113, newNum: 116, kind: ' ', oldTxt: "}", newTxt: "}"},
				},
			},
		},
	}
}

func (r *gfargoRecord) Title() string { return "Responsive PR Diff View" }
func (r *gfargoRecord) Blurb() string {
	return "Adapts between side-by-side at 108+ cols and unified below, with hunk jumps and +/- markers."
}
func (r *gfargoRecord) Kind() proto.Kind { return proto.KindRecord }

func (r *gfargoRecord) Hints() []proto.Hint {
	mode := "auto"
	if r.forceUnify {
		mode = "unified"
	}
	return []proto.Hint{
		{Key: "j/k", Label: "scroll"},
		{Key: "[/]", Label: "hunk"},
		{Key: "f", Label: "next file"},
		{Key: "v", Label: "layout:" + mode},
		{Key: "a", Label: "ascii"},
	}
}

func (r *gfargoRecord) Handle(k keymap.Key) bool {
	file := r.files[r.fileIdx]
	switch k.Name {
	case "esc":
		return false
	case "j", "down":
		if r.scroll < len(file.lines)-1 {
			r.scroll++
		}
		return true
	case "k", "up":
		if r.scroll > 0 {
			r.scroll--
		}
		return true
	case "]":
		for i := r.scroll + 1; i < len(file.lines); i++ {
			if file.lines[i].kind == '@' {
				r.scroll = i
				return true
			}
		}
		return true
	case "[":
		for i := r.scroll - 1; i >= 0; i-- {
			if file.lines[i].kind == '@' {
				r.scroll = i
				return true
			}
		}
		r.scroll = 0
		return true
	case "f", "tab":
		r.fileIdx = (r.fileIdx + 1) % len(r.files)
		r.scroll = 0
		return true
	case "v":
		r.forceUnify = !r.forceUnify
		return true
	case "a":
		r.ascii = !r.ascii
		return true
	}
	return false
}

func (r *gfargoRecord) Tick(time.Time) bool { return false }

func (r *gfargoRecord) Draw(s *render.Screen, rect render.Rect, pal render.Palette, live bool) {
	c := newCanvas(s, rect, pal, live)
	c.fill(pal.Bg)
	if c.w() < 16 || c.h() < 5 {
		c.trunc(0, 0, c.w(), "PR Diff", pal.Text, pal.Bg, vt.AttrBold)
		return
	}

	file := r.files[r.fileIdx]
	sideBySide := !r.forceUnify && c.w() >= 108

	// Header breadcrumb
	if live {
		c.cell(0, 0, '▎', c.focusFG(), pal.Bg, vt.AttrBold)
	}
	layoutTag := "unified"
	if sideBySide {
		layoutTag = "side-by-side"
	}
	hdr := fmt.Sprintf("PR #418 > %s (+%d -%d)", file.path, file.adds, file.dels)
	c.trunc(2, 0, c.w()-18, hdr, pal.Text, pal.Bg, vt.AttrBold)
	c.rightText(0, 1, fmt.Sprintf("%d/%d · %s", r.fileIdx+1, len(r.files), layoutTag), pal.TextDim, pal.Bg, 0)

	rule := '─'
	if r.ascii {
		rule = '-'
	}
	c.hline(1, 1, c.w()-2, rule, pal.Border, pal.Bg)

	avail := max(1, c.h()-3)
	maxS := max(0, len(file.lines)-avail)
	if r.scroll > maxS {
		r.scroll = maxS
	}

	if sideBySide {
		mid := c.w() / 2
		sep := '│'
		if r.ascii {
			sep = '|'
		}
		c.vline(mid, 2, avail, sep, pal.Border, pal.Bg)
		for row := 0; row < avail && r.scroll+row < len(file.lines); row++ {
			dl := file.lines[r.scroll+row]
			y := 2 + row
			if dl.kind == '@' {
				c.trunc(2, y, mid-3, dl.oldTxt, pal.Cyan, pal.Bg, vt.AttrBold)
				c.trunc(mid+2, y, c.w()-mid-3, dl.newTxt, pal.Cyan, pal.Bg, vt.AttrBold)
				continue
			}
			// Left side (old)
			if dl.oldNum > 0 {
				fg := pal.TextDim
				mark := ' '
				if dl.kind == '-' {
					fg = pal.Rose
					mark = '-'
				}
				c.text(1, y, 4, fmt.Sprintf("%3d ", dl.oldNum), pal.Muted, pal.Bg, 0)
				c.cell(5, y, mark, fg, pal.Bg, vt.AttrBold)
				c.trunc(7, y, mid-8, dl.oldTxt, fg, pal.Bg, 0)
			}
			// Right side (new)
			if dl.newNum > 0 {
				fg := pal.Text
				mark := ' '
				if dl.kind == '+' {
					fg = pal.Emerald
					mark = '+'
				}
				c.text(mid+2, y, 4, fmt.Sprintf("%3d ", dl.newNum), pal.Muted, pal.Bg, 0)
				c.cell(mid+6, y, mark, fg, pal.Bg, vt.AttrBold)
				c.trunc(mid+8, y, c.w()-mid-9, dl.newTxt, fg, pal.Bg, 0)
			}
		}
	} else {
		for row := 0; row < avail && r.scroll+row < len(file.lines); row++ {
			dl := file.lines[r.scroll+row]
			y := 2 + row
			if dl.kind == '@' {
				c.trunc(2, y, c.w()-3, dl.oldTxt, pal.Cyan, pal.Bg, vt.AttrBold)
				continue
			}
			num := dl.newNum
			txt := dl.newTxt
			fg := pal.Text
			mark := ' '
			switch dl.kind {
			case '-':
				num = dl.oldNum
				txt = dl.oldTxt
				fg = pal.Rose
				mark = '-'
			case '+':
				fg = pal.Emerald
				mark = '+'
			}
			c.text(1, y, 4, fmt.Sprintf("%3d ", num), pal.Muted, pal.Bg, 0)
			c.cell(5, y, mark, fg, pal.Bg, vt.AttrBold)
			c.trunc(7, y, c.w()-8, txt, fg, pal.Bg, 0)
		}
	}

	drawGfargoFooter(c, c.h()-1, r.Hints(), r.ascii)
}
