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

type ofamMenuItem struct {
	scope string
	title string
	key   string
}

type ofamOverlay struct {
	mode     int // 0=canvas, 1=scoped '.' fuzzy action menu, 2=fuzzy ref attach picker
	queryBuf *textedit.Buffer
	sel      int
	actions  []ofamMenuItem
	refs     []ofamRefChoice
	linked   []string
	receipt  string
}

func newOfamOverlay() proto.Component {
	return &ofamOverlay{
		mode:     1,
		queryBuf: textedit.New(""),
		actions: []ofamMenuItem{
			{scope: "Verb", title: "Set status -> review", key: "s"},
			{scope: "Verb", title: "Toggle star on task", key: "*"},
			{scope: "Verb", title: "Open All Properties drawer (Law 1)", key: "p"},
			{scope: "Verb", title: "Snooze until tomorrow morning", key: "z"},
			{scope: "Lane", title: "Focus lane: Split Resize Lock (done)", key: ""},
			{scope: "Lane", title: "Focus lane: Concurrent Race Suite (done)", key: ""},
			{scope: "Lane", title: "Focus lane: Neon Pre-PR Review (running)", key: ""},
			{scope: "Link", title: "Attach pane: Mux Resize Fix (Claude Opus)", key: "i"},
			{scope: "Link", title: "Open PR: Split mux snapshot outside lock", key: "o"},
			{scope: "Link", title: "Answer open question: Non-blocking copy?", key: "a"},
		},
		refs: []ofamRefChoice{
			{refKey: "doc:snapshot_inv", glyph: "✎", title: "Pane Snapshot Invariant", status: "synced"},
			{refKey: "doc:keybind_v2", glyph: "✎", title: "Zellij-Safe Keybinding Matrix", status: "draft"},
			{refKey: "pr:418", glyph: "⑂", title: "Split mux snapshot outside lock", status: "passing"},
			{refKey: "q:19", glyph: "?", title: "Default inline picker height?", status: "open"},
			{refKey: "pane:p14", glyph: "◉", title: "Mux Resize Fix (Claude Opus)", status: "running"},
		},
		linked:  []string{"◉ Mux Resize Fix (Claude Opus)", "⑂ Split mux snapshot outside lock"},
		receipt: "Focused unit: Fix Terminal Resize Deadlock (press . for scoped menu)",
	}
}

func (o *ofamOverlay) Title() string { return "Scoped '.' Menu & Ref Picker" }
func (o *ofamOverlay) Blurb() string {
	return "One reusable modal container serving 1-key '.' scoped fuzzy actions and human-title ref attachment."
}
func (o *ofamOverlay) Kind() proto.Kind { return proto.KindOverlay }

func (o *ofamOverlay) Hints() []proto.Hint {
	switch o.mode {
	case 1:
		return []proto.Hint{
			{Key: "type", Label: "fuzzy filter"},
			{Key: "up/down", Label: "select"},
			{Key: "enter", Label: "run verb"},
			{Key: "esc", Label: "close"},
		}
	case 2:
		return []proto.Hint{
			{Key: "type", Label: "search title"},
			{Key: "up/down", Label: "select"},
			{Key: "enter", Label: "attach"},
			{Key: "esc", Label: "close"},
		}
	default:
		return []proto.Hint{
			{Key: ".", Label: "scoped actions"},
			{Key: "@", Label: "attach ref by title"},
		}
	}
}

func (o *ofamOverlay) filteredActions() []ofamMenuItem {
	q := strings.ToLower(strings.TrimSpace(o.queryBuf.String()))
	var out []ofamMenuItem
	for _, a := range o.actions {
		if q == "" || strings.Contains(strings.ToLower(a.scope+" "+a.title), q) {
			out = append(out, a)
		}
	}
	return out
}

func (o *ofamOverlay) filteredRefs() []ofamRefChoice {
	q := strings.ToLower(strings.TrimSpace(o.queryBuf.String()))
	var out []ofamRefChoice
	for _, rf := range o.refs {
		if q == "" || strings.Contains(strings.ToLower(rf.title+" "+rf.status), q) {
			out = append(out, rf)
		}
	}
	return out
}

func (o *ofamOverlay) Handle(k keymap.Key) bool {
	if o.mode == 1 {
		items := o.filteredActions()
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
			if o.sel < len(items)-1 {
				o.sel++
			}
			return true
		case "enter":
			if o.sel >= 0 && o.sel < len(items) {
				o.receipt = "✓ Ran scoped action: " + items[o.sel].title
			}
			o.mode = 0
			o.queryBuf.Clear()
			o.sel = 0
			return true
		default:
			if o.queryBuf.HandleReadline(k) {
				o.sel = 0
				return true
			}
			return false
		}
	}

	if o.mode == 2 {
		items := o.filteredRefs()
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
			if o.sel < len(items)-1 {
				o.sel++
			}
			return true
		case "enter":
			if o.sel >= 0 && o.sel < len(items) {
				it := items[o.sel]
				o.linked = append(o.linked, it.glyph+" "+it.title)
				o.receipt = fmt.Sprintf("✓ Attached %s (ref %s)", it.title, it.refKey)
			}
			o.mode = 0
			o.queryBuf.Clear()
			o.sel = 0
			return true
		default:
			if o.queryBuf.HandleReadline(k) {
				o.sel = 0
				return true
			}
			return false
		}
	}

	switch k.Name {
	case "esc":
		return false
	case ".", "enter":
		o.mode = 1
		o.queryBuf.Clear()
		o.sel = 0
		return true
	case "@", "r":
		o.mode = 2
		o.queryBuf.Clear()
		o.sel = 0
		return true
	}
	return false
}

func (o *ofamOverlay) Tick(time.Time) bool { return false }

func (o *ofamOverlay) Draw(s *render.Screen, r render.Rect, pal render.Palette, live bool) {
	c := newCanvas(s, r, pal, live)
	c.fill(pal.Bg)
	if c.w() < 18 || c.h() < 6 {
		c.trunc(0, 0, c.w(), "Scoped Menu", pal.Text, pal.Bg, vt.AttrBold)
		return
	}

	dim := vt.AttrDim
	if o.mode == 0 {
		dim = 0
		if live {
			c.cell(0, 0, '▎', c.focusFG(), pal.Bg, vt.AttrBold)
		}
	}
	c.trunc(2, 0, c.w()-4, "◆ Fix Terminal Resize Deadlock  ·  Fast Track", pal.Text, pal.Bg, vt.AttrBold|dim)
	c.hline(2, 1, max(1, c.w()-4), '─', pal.Border, pal.Bg)
	c.trunc(2, 3, c.w()-4, o.receipt, pal.Emerald, pal.Bg, dim)

	y := 5
	for _, lk := range o.linked {
		if y >= c.h()-2 {
			break
		}
		c.trunc(2, y, c.w()-4, lk, pal.Cyan, pal.Bg, dim)
		y++
	}

	if o.mode == 1 || o.mode == 2 {
		o.drawUniversalModal(c)
	}
	c.drawHintRow(c.h()-1, o.Hints(), pal.Surface)
}

func (o *ofamOverlay) drawUniversalModal(c canvas) {
	pal := c.palette()
	mw := min(c.w()-4, 66)
	mh := min(c.h()-3, 13)
	if mw < 20 || mh < 6 {
		return
	}
	m := c.sub((c.w()-mw)/2, max(1, (c.h()-1-mh)/2), mw, mh)
	m.box(0, 0, m.w(), m.h(), c.focusBorder(), pal.Surface, true)

	if o.mode == 1 {
		m.trunc(2, 0, m.w()-4, " . Scoped Actions · Fix Terminal Resize Deadlock ", pal.Text, pal.Surface, vt.AttrBold)
		m.text(2, 1, 2, ".", c.focusFG(), pal.Surface, vt.AttrBold)
		drawInputField(m, 4, 1, max(1, m.w()-6), o.queryBuf, "fuzzy search verbs, lanes, or links…", true, pal.Surface)
		m.hline(1, 2, m.w()-2, '─', pal.Border, pal.Surface)

		items := o.filteredActions()
		if len(items) == 0 {
			m.trunc(2, 3, m.w()-4, "No scoped actions match "+o.queryBuf.String(), pal.Muted, pal.Surface, vt.AttrItalic)
			return
		}
		o.sel = clamp(o.sel, 0, len(items)-1)
		start, end := scrollWindow(o.sel, len(items), max(1, m.h()-4))
		y := 3
		for i := start; i < end; i++ {
			it := items[i]
			sel := i == o.sel
			bg := pal.Surface
			if sel {
				bg = m.focusBG()
			}
			m.fillRect(1, y, m.w()-2, 1, ' ', pal.Text, bg, 0)
			if sel {
				m.cell(1, y, '▸', m.focusFG(), bg, vt.AttrBold)
			}
			m.trunc(3, y, 6, it.scope, pal.Muted, bg, 0)
			m.trunc(10, y, max(1, m.w()-15), it.title, pal.Text, bg, 0)
			if it.key != "" {
				m.rightText(y, 2, it.key, pal.Cyan, bg, vt.AttrBold)
			}
			y++
		}
		return
	}

	m.trunc(2, 0, m.w()-4, " @ Attach Record by Human Title ", pal.Text, pal.Surface, vt.AttrBold)
	m.text(2, 1, 2, "@", c.focusFG(), pal.Surface, vt.AttrBold)
	drawInputField(m, 4, 1, max(1, m.w()-6), o.queryBuf, "search by title (zero raw IDs)…", true, pal.Surface)
	m.hline(1, 2, m.w()-2, '─', pal.Border, pal.Surface)

	items := o.filteredRefs()
	if len(items) == 0 {
		m.trunc(2, 3, m.w()-4, "No records match "+o.queryBuf.String(), pal.Muted, pal.Surface, vt.AttrItalic)
		return
	}
	o.sel = clamp(o.sel, 0, len(items)-1)
	start, end := scrollWindow(o.sel, len(items), max(1, m.h()-4))
	y := 3
	for i := start; i < end; i++ {
		it := items[i]
		sel := i == o.sel
		bg := pal.Surface
		if sel {
			bg = m.focusBG()
		}
		m.fillRect(1, y, m.w()-2, 1, ' ', pal.Text, bg, 0)
		if sel {
			m.cell(1, y, '▸', m.focusFG(), bg, vt.AttrBold)
		}
		m.text(3, y, 2, it.glyph, pal.Cyan, bg, vt.AttrBold)
		m.trunc(5, y, max(1, m.w()-16), it.title, pal.Text, bg, vt.AttrBold)
		m.rightText(y, 2, it.status, pal.SemanticColor(it.status), bg, 0)
		y++
	}
}
