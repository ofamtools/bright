package neon

import (
	"fmt"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type pagetonSection struct {
	group string
	name  string
	count int
	items []pagetonBrief
}

type pagetonBrief struct {
	title   string
	status  string
	updated string
	summary string
}

type pagetonPage struct {
	focusSide bool
	collapsed bool
	secSel    int
	itemSel   int
	sections  []pagetonSection
	toast     string
	toastTick int
	lastTick  time.Time
}

func newPagetonPage() proto.Component {
	return &pagetonPage{
		focusSide: true,
		sections: []pagetonSection{
			{
				group: "WORKSPACE", name: "Overview", count: 4,
				items: []pagetonBrief{
					{title: "Active Agent Panes", status: "● 3 healthy", updated: "2s ago", summary: "p-14 (mux-resize), p-19 (pr-418), p-22 (retry) running cleanly."},
					{title: "Open Pull Requests", status: "● 2 ready", updated: "5m ago", summary: "PR #418 passing all 14 checks; PR #421 running final suite."},
					{title: "Pending Questions", status: "⚠ 2 open", updated: "12m ago", summary: "Q-19 inline picker height and Q-21 ASCII override await decision."},
					{title: "Nightly Archtest", status: "✓ passed", updated: "1h ago", summary: "Zero encapsulation or proto boundary violations across all packages."},
				},
			},
			{
				group: "WORKSPACE", name: "Documents", count: 3,
				items: []pagetonBrief{
					{title: "Terminal BiDi & Width Spec", status: "active", updated: "14m ago", summary: "Logical-order storage rules for CJK, emoji, and RTL text."},
					{title: "Pane Snapshot Invariant", status: "active", updated: "2h ago", summary: "Lock-free snapshot copy contract between mux and render loop."},
					{title: "Keybinding Matrix v2", status: "draft", updated: "1d ago", summary: "Zellij-safe chords and single-key fallback map."},
				},
			},
			{
				group: "WORKSPACE", name: "Questions", count: 2,
				items: []pagetonBrief{
					{title: "Q-19 Default inline picker height?", status: "open", updated: "12m ago", summary: "Choose 40% terminal height, 50%, or full-screen alternate buffer."},
					{title: "Q-21 Expose BRIGHT_ASCII flag?", status: "open", updated: "45m ago", summary: "Provide explicit ASCII border switch alongside UTF-8 locale detection."},
				},
			},
			{
				group: "SYSTEM", name: "Settings", count: 2,
				items: []pagetonBrief{
					{title: "Color Profile", status: "auto", updated: "synced", summary: "Honors NO_COLOR first, then degrades truecolor -> 256 -> 16 -> mono."},
					{title: "Reduced Motion", status: "off", updated: "synced", summary: "Disables spinners and uses calm static progress text."},
				},
			},
		},
	}
}

func (p *pagetonPage) Title() string { return "Sidebar & Content Workspace" }
func (p *pagetonPage) Blurb() string {
	return "Restrained monochrome-first product layout with collapsible sidebar, generous padding, and status bar."
}
func (p *pagetonPage) Kind() proto.Kind { return proto.KindPage }

func (p *pagetonPage) Hints() []proto.Hint {
	sideLbl := "hide sidebar"
	if p.collapsed {
		sideLbl = "show sidebar"
	}
	return []proto.Hint{
		{Key: "j/k", Label: "move"},
		{Key: "tab", Label: "switch pane"},
		{Key: "[", Label: sideLbl},
		{Key: "enter", Label: "open"},
		{Key: "r", Label: "sync"},
	}
}

func (p *pagetonPage) Handle(k keymap.Key) bool {
	sec := p.sections[p.secSel]
	switch k.Name {
	case "esc":
		if p.toast != "" {
			p.toast = ""
			return true
		}
		if !p.focusSide && !p.collapsed {
			p.focusSide = true
			return true
		}
		return false
	case "tab", "backtab":
		if !p.collapsed {
			p.focusSide = !p.focusSide
		}
		return true
	case "[":
		p.collapsed = !p.collapsed
		if p.collapsed {
			p.focusSide = false
		}
		return true
	case "j", "down":
		if p.focusSide && !p.collapsed {
			if p.secSel < len(p.sections)-1 {
				p.secSel++
				p.itemSel = 0
			}
		} else if p.itemSel < len(sec.items)-1 {
			p.itemSel++
		}
		return true
	case "k", "up":
		if p.focusSide && !p.collapsed {
			if p.secSel > 0 {
				p.secSel--
				p.itemSel = 0
			}
		} else if p.itemSel > 0 {
			p.itemSel--
		}
		return true
	case "enter":
		if p.focusSide && !p.collapsed {
			p.focusSide = false
			return true
		}
		if p.itemSel < len(sec.items) {
			p.toast = "✓ Opened " + sec.items[p.itemSel].title
			p.toastTick = 12
		}
		return true
	case "r":
		p.toast = "✓ Synced workspace (11 records up to date)"
		p.toastTick = 12
		return true
	}
	return false
}

func (p *pagetonPage) Tick(now time.Time) bool {
	if p.toastTick <= 0 {
		return false
	}
	if !p.lastTick.IsZero() && now.Sub(p.lastTick) < 250*time.Millisecond {
		return false
	}
	p.lastTick = now
	p.toastTick--
	if p.toastTick == 0 {
		p.toast = ""
	}
	return true
}

func (p *pagetonPage) Draw(s *render.Screen, r render.Rect, pal render.Palette, live bool) {
	c := newCanvas(s, r, pal, live)
	c.fill(pal.Bg)
	if c.w() < 18 || c.h() < 6 {
		c.trunc(0, 0, c.w(), "Bright", pal.Text, pal.Bg, vt.AttrBold)
		return
	}

	showSide := !p.collapsed && c.w() >= 62
	bodyH := max(3, c.h()-1)
	bodyC := c.sub(0, 0, c.w(), bodyH)

	if showSide {
		sideW := 21
		p.drawSidebar(bodyC.sub(1, 1, sideW, max(2, bodyH-2)), p.focusSide)
		bodyC.vline(sideW+2, 1, max(1, bodyH-2), '│', pal.Border, pal.Bg)
		mainX := sideW + 4
		p.drawContent(bodyC.sub(mainX, 1, max(8, bodyC.w()-mainX-1), max(2, bodyH-2)), !p.focusSide)
	} else {
		p.drawContent(bodyC.sub(2, 1, max(8, bodyC.w()-4), max(2, bodyH-2)), true)
	}

	// Pageton serene bottom status bar
	p.drawStatusBar(c, c.h()-1)
}

func (p *pagetonPage) drawSidebar(c canvas, focused bool) {
	pal := c.palette()
	y := 0
	lastGroup := ""
	for i, sec := range p.sections {
		if sec.group != lastGroup {
			if lastGroup != "" {
				y++
			}
			if y < c.h() {
				c.trunc(1, y, c.w()-2, sec.group, pal.Muted, pal.Bg, vt.AttrBold)
				y++
			}
			lastGroup = sec.group
		}
		if y >= c.h() {
			break
		}
		sel := i == p.secSel
		bg := pal.Bg
		fg := pal.TextDim
		attrs := vt.Attr(0)
		if sel && focused {
			bg = c.focusBG()
			fg = pal.Text
			attrs = vt.AttrBold
		} else if sel {
			fg = pal.Text
			attrs = vt.AttrBold
		}
		c.fillRect(0, y, c.w(), 1, ' ', fg, bg, 0)
		if sel {
			indCol := pal.Accent
			if focused {
				indCol = c.focusFG()
			}
			c.cell(1, y, '▸', indCol, bg, vt.AttrBold)
		}
		c.trunc(3, y, c.w()-7, sec.name, fg, bg, attrs)
		c.rightText(y, 1, fmt.Sprintf("%d", sec.count), pal.Muted, bg, 0)
		y++
	}
}

func (p *pagetonPage) drawContent(c canvas, focused bool) {
	pal := c.palette()
	sec := p.sections[p.secSel]

	// Monochrome-first heading with generous breathing room
	c.trunc(0, 0, c.w(), sec.name, pal.Text, pal.Bg, vt.AttrBold)
	c.hline(0, 1, min(c.w(), 32), '─', pal.Border, pal.Bg)

	y := 3
	if c.h() < 12 {
		y = 2
	}

	// Toast line if active
	if p.toast != "" && y < c.h()-2 {
		c.trunc(0, y, c.w(), p.toast, pal.Emerald, pal.Bg, vt.AttrBold)
		y += 2
	}

	// Spacious list of items in section
	for i, it := range sec.items {
		if y >= c.h() {
			break
		}
		sel := i == p.itemSel
		bg := pal.Bg
		fg := pal.Text
		if sel && focused {
			bg = c.focusBG()
		} else if sel {
			bg = pal.Surface
		}
		c.fillRect(0, y, c.w(), 1, ' ', fg, bg, 0)
		if sel && focused {
			c.cell(0, y, '▸', c.focusFG(), bg, vt.AttrBold)
		}
		titleW := max(10, c.w()-24)
		c.trunc(2, y, titleW, it.title, fg, bg, vt.AttrBold)
		if c.w() >= 42 {
			stCol := pal.TextDim
			if len(it.status) > 0 && it.status[0] == 0xE2 { // ✓ or ⚠ or ●
				stCol = pal.Emerald
			}
			c.trunc(c.w()-21, y, 12, it.status, stCol, bg, 0)
			c.rightText(y, 1, it.updated, pal.Muted, bg, 0)
		}
		y++
		// Breathing summary line for selected item
		if sel && y < c.h() && c.h() >= 10 {
			for _, wl := range wrapLines(it.summary, max(12, c.w()-4)) {
				if y >= c.h() {
					break
				}
				c.trunc(2, y, c.w()-3, wl, pal.TextDim, pal.Bg, 0)
				y++
			}
			y++
		}
	}
}

func (p *pagetonPage) drawStatusBar(c canvas, y int) {
	pal := c.palette()
	c.fillRect(0, y, c.w(), 1, ' ', pal.TextDim, pal.Surface, 0)
	x := c.text(1, y, c.w()-2, "● ", pal.Emerald, pal.Surface, vt.AttrBold)
	x = c.text(x, y, c.w()-x, "Connected", pal.Text, pal.Surface, 0)
	if c.w() >= 58 {
		x = c.text(x, y, c.w()-x, " │ 11 records │ ", pal.Muted, pal.Surface, 0)
	} else {
		x = c.text(x, y, c.w()-x, " │ ", pal.Muted, pal.Surface, 0)
	}
	for i, h := range p.Hints() {
		need := len(h.Key) + 1 + len(h.Label)
		if i > 0 {
			need += 2
		}
		if x+need > c.w()-1 {
			break
		}
		if i > 0 {
			x = c.text(x, y, c.w()-x, "  ", pal.Muted, pal.Surface, 0)
		}
		x = c.text(x, y, c.w()-x, h.Key, pal.Cyan, pal.Surface, vt.AttrBold)
		x = c.text(x, y, c.w()-x, " "+h.Label, pal.TextDim, pal.Surface, 0)
	}
}
