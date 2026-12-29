package neon

import (
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-edit/textedit"
	"ofam.dev/o-term/vt"
)

type gfPickItem struct {
	id      string
	kind    string
	name    string
	preview []string
	marked  bool
}

type gfargoOverlay struct {
	mode     int // 0=backdrop, 1=fzf picker, 2=help modal, 3=confirm delete
	items    []gfPickItem
	queryBuf *textedit.Buffer
	sel      int
	receipt  string
}

func newGfargoOverlay() proto.Component {
	return &gfargoOverlay{
		mode:     1,
		queryBuf: textedit.New(""),
		items: []gfPickItem{
			{id: "p-14", kind: "pane", name: "mux-resize-fix (claude)", preview: []string{"Harness: claude-opus", "Branch: fix/pane-scroll", "State: RUN · 14/14 checks", "Task: T-204"}},
			{id: "p-19", kind: "pane", name: "pr-418-audit (codex)", preview: []string{"Harness: codex-sol", "Branch: pr-418", "State: WAIT on Q-19", "Task: T-209"}},
			{id: "PR-418", kind: "pr", name: "Split mux snapshot outside lock", preview: []string{"Checks: 14/14 PASS", "Diff: +5 -3 across 2 files", "Author: neon"}},
			{id: "PR-422", kind: "pr", name: "Fix wide CJK right-edge clip", preview: []string{"Checks: 6/14 FAIL", "Failing: TestWideRuneEdge", "Author: fable"}},
			{id: "T-204", kind: "task", name: "Resolve resize deadlock", preview: []string{"Priority: P0", "Status: ACTIVE", "Linked: p-14, PR-418"}},
			{id: "Q-19", kind: "question", name: "Confirm default inline height 40%?", preview: []string{"Raised by: p-19", "Options: 40% / 50% / fullscreen", "Waiting: 12m"}},
			{id: "D-07", kind: "doc", name: "Keybinding matrix & Zellij audit", preview: []string{"Path: docs/keybindings.md", "Updated: 2026-12-21", "Status: draft"}},
		},
		receipt: "Ready. Press / or ctrl+p to summon picker.",
	}
}

func (o *gfargoOverlay) Title() string { return "fzf Picker, Help & Confirm" }
func (o *gfargoOverlay) Blurb() string {
	return "Instant-filter picker with Tab multi-select, collapsible preview, ? help, and y/N confirm."
}
func (o *gfargoOverlay) Kind() proto.Kind { return proto.KindOverlay }

func (o *gfargoOverlay) Hints() []proto.Hint {
	switch o.mode {
	case 1:
		return []proto.Hint{
			{Key: "type", Label: "filter"},
			{Key: "up/down", Label: "move"},
			{Key: "tab", Label: "mark"},
			{Key: "enter", Label: "select"},
			{Key: "esc", Label: "close"},
		}
	case 2:
		return []proto.Hint{
			{Key: "esc/?", Label: "close help"},
		}
	case 3:
		return []proto.Hint{
			{Key: "y", Label: "confirm delete"},
			{Key: "n/esc", Label: "cancel"},
		}
	default:
		return []proto.Hint{
			{Key: "/ / ctrl+p", Label: "picker"},
			{Key: "?", Label: "help"},
			{Key: "d", Label: "confirm delete"},
		}
	}
}

func (o *gfargoOverlay) filteredIndices() []int {
	q := strings.TrimSpace(o.queryBuf.String())
	caseSens := q != strings.ToLower(q)
	var out []int
	for i, it := range o.items {
		if q == "" {
			out = append(out, i)
			continue
		}
		hay := it.id + " " + it.kind + " " + it.name
		if !caseSens {
			hay = strings.ToLower(hay)
		}
		if strings.Contains(hay, q) {
			out = append(out, i)
		}
	}
	return out
}

func (o *gfargoOverlay) markedCount() int {
	n := 0
	for _, it := range o.items {
		if it.marked {
			n++
		}
	}
	return n
}

func (o *gfargoOverlay) Handle(k keymap.Key) bool {
	if o.mode == 2 {
		if k.Name == "esc" || k.Name == "?" || k.Name == "q" {
			o.mode = 0
			return true
		}
		return false
	}

	if o.mode == 3 {
		switch k.Name {
		case "y", "Y":
			o.receipt = fmt.Sprintf("✓ Closed %d marked item(s)", max(1, o.markedCount()))
			for i := range o.items {
				o.items[i].marked = false
			}
			o.mode = 0
			return true
		case "n", "N", "esc":
			o.receipt = "Cancelled delete (default No)"
			o.mode = 0
			return true
		}
		return false
	}

	if o.mode == 1 {
		idx := o.filteredIndices()
		switch k.Name {
		case "esc":
			if o.queryBuf.Len() > 0 {
				o.queryBuf.Clear()
				o.sel = 0
				return true
			}
			o.mode = 0
			return true
		case "up", "ctrl+k":
			if o.sel > 0 {
				o.sel--
			}
			return true
		case "down", "ctrl+j":
			if o.sel < len(idx)-1 {
				o.sel++
			}
			return true
		case "tab":
			// fzf --multi rule: Tab marks and moves down!
			if o.sel >= 0 && o.sel < len(idx) {
				o.items[idx[o.sel]].marked = !o.items[idx[o.sel]].marked
				if o.sel < len(idx)-1 {
					o.sel++
				}
			}
			return true
		case "enter":
			if mc := o.markedCount(); mc > 0 {
				o.receipt = fmt.Sprintf("✓ Selected %d marked items", mc)
			} else if o.sel >= 0 && o.sel < len(idx) {
				it := o.items[idx[o.sel]]
				o.receipt = fmt.Sprintf("✓ Jumped to %s (%s)", it.id, it.name)
			}
			o.mode = 0
			return true
		default:
			if o.queryBuf.HandleReadline(k) {
				o.sel = 0
				return true
			}
			return false
		}
	}

	// Backdrop root
	switch k.Name {
	case "esc":
		return false
	case "/", "ctrl+p", "enter":
		o.mode = 1
		o.sel = 0
		return true
	case "?":
		o.mode = 2
		return true
	case "d":
		o.mode = 3
		return true
	}
	return false
}

func (o *gfargoOverlay) Tick(time.Time) bool { return false }

func (o *gfargoOverlay) Draw(s *render.Screen, r render.Rect, pal render.Palette, live bool) {
	c := newCanvas(s, r, pal, live)
	c.fill(pal.Bg)
	if c.w() < 16 || c.h() < 5 {
		c.trunc(0, 0, c.w(), "Picker", pal.Text, pal.Bg, vt.AttrBold)
		return
	}

	// Underlying workspace backdrop
	dim := vt.AttrDim
	if o.mode == 0 {
		dim = 0
		if live {
			c.cell(0, 0, '▎', c.focusFG(), pal.Bg, vt.AttrBold)
		}
	}
	c.trunc(2, 0, c.w()-4, "bright workspace  ·  receipt pattern", pal.Text, pal.Bg, vt.AttrBold|dim)
	c.hline(1, 1, c.w()-2, '─', pal.Border, pal.Bg)
	c.trunc(2, 3, c.w()-4, o.receipt, pal.Emerald, pal.Bg, dim)
	c.trunc(2, 5, c.w()-4, fmt.Sprintf("Marked items: %d  ·  Total resources: %d", o.markedCount(), len(o.items)), pal.TextDim, pal.Bg, dim)

	switch o.mode {
	case 1:
		o.drawPickerModal(c)
	case 2:
		o.drawHelp(c)
	case 3:
		o.drawConfirm(c)
	}
	drawGfargoFooter(c, c.h()-1, o.Hints(), false)
}

func (o *gfargoOverlay) drawPickerModal(c canvas) {
	pal := c.palette()
	mw := clamp(c.w()*78/100, min(c.w()-2, 30), min(c.w()-2, 86))
	mh := min(c.h()-3, 11)
	if mw < 18 || mh < 5 {
		return
	}
	mx := (c.w() - mw) / 2
	my := max(2, (c.h()-1-mh)/2)

	modal := c.sub(mx, my, mw, mh)
	modal.heavyBox(0, 0, modal.w(), modal.h(), c.focusBorder(), pal.Surface, true)
	idx := o.filteredIndices()
	title := fmt.Sprintf(" Jump (%d/%d) ", len(idx), len(o.items))
	modal.trunc(2, 0, modal.w()-4, title, pal.Text, pal.Surface, vt.AttrBold)

	// Query line
	modal.text(2, 1, 2, "> ", c.focusFG(), pal.Surface, vt.AttrBold)
	drawInputField(modal, 4, 1, max(1, modal.w()-6), o.queryBuf, "smart-case fuzzy query…", true, pal.Surface)
	modal.hline(1, 2, modal.w()-2, '─', pal.Border, pal.Surface)

	showPreview := modal.w() >= 64 && modal.h() >= 8
	listW := modal.w() - 2
	if showPreview {
		listW = modal.w() * 56 / 100
		modal.vline(listW+1, 3, modal.h()-4, '│', pal.Border, pal.Surface)
	}

	avail := max(1, modal.h()-4)
	if len(idx) == 0 {
		modal.trunc(2, 3, listW-2, "No matches. Esc clears query.", pal.Muted, pal.Surface, vt.AttrItalic)
		return
	}
	o.sel = clamp(o.sel, 0, len(idx)-1)
	start, end := scrollWindow(o.sel, len(idx), avail)
	y := 3
	for i := start; i < end; i++ {
		it := o.items[idx[i]]
		sel := i == o.sel
		bg := pal.Surface
		if sel {
			bg = modal.focusBG()
		}
		modal.fillRect(1, y, listW, 1, ' ', pal.Text, bg, 0)
		if it.marked {
			modal.cell(1, y, '*', pal.Cyan, bg, vt.AttrBold)
		} else if sel {
			modal.cell(1, y, '▸', modal.focusFG(), bg, vt.AttrBold)
		}
		modal.trunc(3, y, 7, it.id, pal.Cyan, bg, vt.AttrBold)
		modal.trunc(11, y, max(1, listW-11), it.name, pal.Text, bg, 0)
		y++
	}

	if showPreview {
		it := o.items[idx[o.sel]]
		px := listW + 3
		pw := modal.w() - px - 1
		modal.trunc(px, 3, pw, strings.ToUpper(it.kind)+" "+it.id, pal.Amber, pal.Surface, vt.AttrBold)
		for i, line := range it.preview {
			if 5+i >= modal.h()-1 {
				break
			}
			modal.trunc(px, 5+i, pw, line, pal.TextDim, pal.Surface, 0)
		}
	}
}

func (o *gfargoOverlay) drawHelp(c canvas) {
	pal := c.palette()
	mw := min(c.w()-4, 54)
	mh := min(c.h()-3, 11)
	if mw < 18 || mh < 5 {
		return
	}
	modal := c.sub((c.w()-mw)/2, max(1, (c.h()-1-mh)/2), mw, mh)
	modal.heavyBox(0, 0, modal.w(), modal.h(), c.focusBorder(), pal.Surface, true)
	modal.trunc(2, 0, modal.w()-4, " Help · Quit Ladder ", pal.Text, pal.Surface, vt.AttrBold)
	lines := [][2]string{
		{"/ or ctrl+p", "Open instant picker"},
		{"Tab", "Mark item & advance (fzf --multi)"},
		{"d", "Open default-No delete confirm"},
		{"Esc", "Clear filter -> close modal -> root"},
	}
	for i, l := range lines {
		if 2+i >= modal.h()-1 {
			break
		}
		modal.trunc(2, 2+i, 13, l[0], pal.Cyan, pal.Surface, vt.AttrBold)
		modal.trunc(16, 2+i, modal.w()-18, l[1], pal.Text, pal.Surface, 0)
	}
}

func (o *gfargoOverlay) drawConfirm(c canvas) {
	pal := c.palette()
	mw := min(c.w()-4, 48)
	mh := min(c.h()-3, 7)
	if mw < 18 || mh < 5 {
		return
	}
	modal := c.sub((c.w()-mw)/2, max(1, (c.h()-1-mh)/2), mw, mh)
	modal.heavyBox(0, 0, modal.w(), modal.h(), pal.Rose, pal.Surface, true)
	modal.trunc(2, 0, modal.w()-4, " Confirm Action ", pal.Rose, pal.Surface, vt.AttrBold)
	n := max(1, o.markedCount())
	modal.trunc(2, 2, modal.w()-4, fmt.Sprintf("Close %d selected item(s)? [y/N]", n), pal.Text, pal.Surface, vt.AttrBold)
	modal.trunc(2, 4, modal.w()-4, "Default is No. Press y to confirm, Esc to cancel.", pal.TextDim, pal.Surface, 0)
}
