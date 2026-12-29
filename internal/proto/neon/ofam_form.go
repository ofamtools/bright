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

type ofamRefChoice struct {
	refKey string // stored underneath, never forced on user
	glyph  string
	title  string
	status string
}

type ofamForm struct {
	sel        int // 0=title, 1=status, 2=parent(ref), 3=pipeline(ref), 4=starStatus(bool), 5=pinStatus(bool), 6=id(text, Law 1!), 7=createdAt(text, Law 1!)
	editing    bool
	refOpen    bool
	refQuery   *textedit.Buffer
	refSel     int
	titleBuf   *textedit.Buffer
	idBuf      *textedit.Buffer
	createdBuf *textedit.Buffer
	statusIdx  int
	parentIdx  int
	pipeIdx    int
	starred    bool
	pinned     bool
	parents    []ofamRefChoice
	pipelines  []ofamRefChoice
	errMsg     string
	savedMsg   string
}

const ofamFormFields = 8

func newOfamForm() proto.Component {
	return &ofamForm{
		refQuery:   textedit.New(""),
		titleBuf:   textedit.New("Fix Terminal Resize Deadlock"),
		idBuf:      textedit.New("task_204_mux_resize"),
		createdBuf: textedit.New("2026-12-20 18:10 UTC"),
		statusIdx:  1,
		parentIdx:  0,
		pipeIdx:    0,
		starred:    true,
		pinned:     true,
		parents: []ofamRefChoice{
			{refKey: "task:core_runtime", glyph: "◆", title: "Core Runtime Stability", status: "active"},
			{refKey: "task:proto_showcase", glyph: "◆", title: "Prototypes Showcase", status: "review"},
			{refKey: "task:keybind_audit", glyph: "◆", title: "Zellij-Safe Keybindings", status: "open"},
			{refKey: "task:release_v04", glyph: "◆", title: "Bright v0.4 Release", status: "active"},
		},
		pipelines: []ofamRefChoice{
			{refKey: "pipeline:pr_gate", glyph: "◈", title: "PR Gate & Neon Review", status: "active"},
			{refKey: "pipeline:archtest", glyph: "◈", title: "Nightly Archtest Suite", status: "active"},
			{refKey: "pipeline:release", glyph: "◈", title: "Sign & Atomic Install", status: "ready"},
		},
	}
}

func (f *ofamForm) Title() string { return "Universal Property & Fuzzy Ref Form" }
func (f *ofamForm) Blurb() string {
	return "One uniform (Property, value) presenter with fuzzy title autocomplete for refs and zero hidden system fields."
}
func (f *ofamForm) Kind() proto.Kind { return proto.KindForm }

func (f *ofamForm) Hints() []proto.Hint {
	if f.refOpen {
		return []proto.Hint{
			{Key: "type", Label: "fuzzy title search"},
			{Key: "up/down", Label: "pick"},
			{Key: "enter", Label: "attach ref"},
			{Key: "esc", Label: "cancel"},
		}
	}
	if f.editing {
		return []proto.Hint{
			{Key: "type", Label: "edit"},
			{Key: "enter/esc", Label: "done"},
		}
	}
	return []proto.Hint{
		{Key: "j/k", Label: "property"},
		{Key: "enter/space", Label: "edit/pick/toggle"},
		{Key: "ctrl+s", Label: "save"},
		{Key: "ctrl+r", Label: "clear title"},
	}
}

func (f *ofamForm) activeBuf() *textedit.Buffer {
	switch f.sel {
	case 0:
		return f.titleBuf
	case 6:
		return f.idBuf
	case 7:
		return f.createdBuf
	default:
		return nil
	}
}

func (f *ofamForm) refCandidates() []ofamRefChoice {
	src := f.parents
	if f.sel == 3 {
		src = f.pipelines
	}
	q := strings.ToLower(strings.TrimSpace(f.refQuery.String()))
	var out []ofamRefChoice
	for _, ch := range src {
		if q == "" || strings.Contains(strings.ToLower(ch.title+" "+ch.status), q) {
			out = append(out, ch)
		}
	}
	return out
}

func (f *ofamForm) Handle(k keymap.Key) bool {
	if f.refOpen {
		cands := f.refCandidates()
		switch k.Name {
		case "esc":
			f.refOpen = false
			f.refQuery.Clear()
			return true
		case "up", "ctrl+k":
			if f.refSel > 0 {
				f.refSel--
			}
			return true
		case "down", "ctrl+j":
			if f.refSel < len(cands)-1 {
				f.refSel++
			}
			return true
		case "enter":
			if f.refSel >= 0 && f.refSel < len(cands) {
				picked := cands[f.refSel]
				src := f.parents
				if f.sel == 3 {
					src = f.pipelines
				}
				for i, s := range src {
					if s.refKey == picked.refKey {
						if f.sel == 2 {
							f.parentIdx = i
						} else {
							f.pipeIdx = i
						}
						break
					}
				}
				f.savedMsg = fmt.Sprintf("Linked %s (stored ref %s)", picked.title, picked.refKey)
			}
			f.refOpen = false
			f.refQuery.Clear()
			return true
		default:
			if f.refQuery.HandleReadline(k) {
				f.refSel = 0
				return true
			}
			return false
		}
	}

	if f.editing {
		switch k.Name {
		case "esc", "enter":
			f.editing = false
			return true
		case "tab":
			f.editing = false
			f.sel = (f.sel + 1) % ofamFormFields
			return true
		default:
			if buf := f.activeBuf(); buf != nil && buf.HandleReadline(k) {
				f.errMsg = ""
				f.savedMsg = ""
				return true
			}
			return false
		}
	}

	switch k.Name {
	case "esc":
		if f.errMsg != "" || f.savedMsg != "" {
			f.errMsg = ""
			f.savedMsg = ""
			return true
		}
		return false
	case "j", "down", "tab":
		f.sel = (f.sel + 1) % ofamFormFields
		return true
	case "k", "up", "backtab":
		f.sel = (f.sel + ofamFormFields - 1) % ofamFormFields
		return true
	case "left", "h":
		if f.sel == 1 {
			f.statusIdx = (f.statusIdx + 3) % 4
			return true
		}
	case "right", "l":
		if f.sel == 1 {
			f.statusIdx = (f.statusIdx + 1) % 4
			return true
		}
	case "enter", "space":
		switch f.sel {
		case 0, 6, 7:
			f.editing = true
		case 1:
			f.statusIdx = (f.statusIdx + 1) % 4
		case 2, 3:
			f.refOpen = true
			f.refQuery.Clear()
			f.refSel = 0
		case 4:
			f.starred = !f.starred
		case 5:
			f.pinned = !f.pinned
		}
		return true
	case "ctrl+s":
		if strings.TrimSpace(f.titleBuf.String()) == "" {
			f.errMsg = "title cannot be empty"
			f.sel = 0
			return true
		}
		f.errMsg = ""
		f.savedMsg = fmt.Sprintf("✓ Saved all 8 properties (parent=%s, pipeline=%s)",
			f.parents[f.parentIdx].title, f.pipelines[f.pipeIdx].title)
		return true
	case "ctrl+r":
		f.titleBuf.Clear()
		f.errMsg = "title cannot be empty"
		f.sel = 0
		return true
	}
	return false
}

func (f *ofamForm) Tick(time.Time) bool { return false }

func (f *ofamForm) Draw(s *render.Screen, r render.Rect, pal render.Palette, live bool) {
	c := newCanvas(s, r, pal, live)
	c.fill(pal.Bg)
	if c.w() < 18 || c.h() < 6 {
		c.trunc(0, 0, c.w(), "Property Form", pal.Text, pal.Bg, vt.AttrBold)
		return
	}

	// Spacious header — zero web-chrome buttons!
	c.trunc(2, 0, c.w()-24, "Edit Task · Universal Properties", pal.Text, pal.Bg, vt.AttrBold)
	c.rightText(0, 2, "one presenter · zero hidden", pal.Muted, pal.Bg, 0)
	c.hline(2, 1, max(1, c.w()-4), '─', pal.Border, pal.Bg)

	labels := []string{"title", "status", "parent", "pipeline", "starStatus", "pinStatus", "id", "createdAt"}
	types := []string{"text", "enum", "ref", "ref", "bool", "bool", "text", "time"}
	statuses := []string{"open", "active", "review", "done"}

	avail := max(1, c.h()-4)
	start, end := scrollWindow(f.sel, ofamFormFields, avail)
	y := 2
	for i := start; i < end && y < c.h()-2; i++ {
		sel := i == f.sel && !f.refOpen
		bg := pal.Bg
		if sel {
			bg = c.focusBG()
		}
		c.fillRect(1, y, c.w()-2, 1, ' ', pal.Text, bg, 0)
		if sel {
			c.cell(1, y, '▎', c.focusFG(), bg, vt.AttrBold)
		}
		c.trunc(3, y, 12, labels[i], pal.TextDim, bg, 0)
		if c.w() >= 64 {
			c.trunc(16, y, 6, types[i], pal.Muted, bg, 0)
		}
		valX := 16
		if c.w() >= 64 {
			valX = 23
		}
		valW := max(8, c.w()-valX-2)

		switch i {
		case 0:
			drawInputField(c, valX, y, valW, f.titleBuf, "human title…", sel && f.editing, bg)
		case 1:
			drawSegmented(c, valX, y, valW, statuses, f.statusIdx, bg)
		case 2:
			par := f.parents[f.parentIdx]
			c.trunc(valX, y, valW, par.glyph+" "+par.title+"  (enter: fuzzy pick)", pal.Cyan, bg, vt.AttrBold)
		case 3:
			pp := f.pipelines[f.pipeIdx]
			c.trunc(valX, y, valW, pp.glyph+" "+pp.title+"  (enter: fuzzy pick)", pal.Cyan, bg, vt.AttrBold)
		case 4:
			drawToggle(c, valX, y, f.starred, bg)
		case 5:
			drawToggle(c, valX, y, f.pinned, bg)
		case 6:
			drawInputField(c, valX, y, valW, f.idBuf, "id", sel && f.editing, bg)
		case 7:
			drawInputField(c, valX, y, valW, f.createdBuf, "timestamp", sel && f.editing, bg)
		}
		y++
	}

	if f.errMsg != "" {
		c.trunc(2, c.h()-2, c.w()-4, "✗ "+f.errMsg, pal.Rose, pal.Bg, vt.AttrBold)
	} else if f.savedMsg != "" {
		c.trunc(2, c.h()-2, c.w()-4, f.savedMsg, pal.Emerald, pal.Bg, 0)
	}
	c.drawHintRow(c.h()-1, f.Hints(), pal.Surface)

	if f.refOpen {
		f.drawRefPicker(c)
	}
}

func (f *ofamForm) drawRefPicker(c canvas) {
	pal := c.palette()
	mw := min(c.w()-4, 58)
	mh := min(c.h()-3, 10)
	if mw < 20 || mh < 6 {
		return
	}
	m := c.sub((c.w()-mw)/2, max(1, (c.h()-1-mh)/2), mw, mh)
	m.box(0, 0, m.w(), m.h(), c.focusBorder(), pal.Surface, true)
	kind := "Parent Task"
	if f.sel == 3 {
		kind = "Pipeline"
	}
	m.trunc(2, 0, m.w()-4, " Fuzzy Title Picker · "+kind+" ", pal.Text, pal.Surface, vt.AttrBold)
	m.text(2, 1, 2, "/", c.focusFG(), pal.Surface, vt.AttrBold)
	drawInputField(m, 4, 1, max(1, m.w()-6), f.refQuery, "type human title (never raw ID)…", true, pal.Surface)
	m.hline(1, 2, m.w()-2, '─', pal.Border, pal.Surface)

	cands := f.refCandidates()
	if len(cands) == 0 {
		m.trunc(2, 3, m.w()-4, "No records match "+f.refQuery.String(), pal.Muted, pal.Surface, vt.AttrItalic)
		return
	}
	f.refSel = clamp(f.refSel, 0, len(cands)-1)
	for i, ch := range cands {
		if 3+i >= m.h()-1 {
			break
		}
		sel := i == f.refSel
		bg := pal.Surface
		if sel {
			bg = m.focusBG()
		}
		m.fillRect(1, 3+i, m.w()-2, 1, ' ', pal.Text, bg, 0)
		if sel {
			m.cell(1, 3+i, '▸', m.focusFG(), bg, vt.AttrBold)
		}
		m.text(3, 3+i, 2, ch.glyph, pal.Cyan, bg, vt.AttrBold)
		m.trunc(5, 3+i, max(1, m.w()-17), ch.title, pal.Text, bg, vt.AttrBold)
		m.rightText(3+i, 2, ch.status, pal.SemanticColor(ch.status), bg, 0)
	}
}
