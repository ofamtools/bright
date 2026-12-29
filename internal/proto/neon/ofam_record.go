package neon

import (
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type ofamProp struct {
	name    string
	kind    string // text, enum, bool, ref, timestamp
	value   string
	choices []string
}

type ofamRecord struct {
	allProps bool // Law 1: toggle between tailored canvas and ALL properties
	propSel  int
	props    []ofamProp
	note     string
}

func newOfamRecord() proto.Component {
	return &ofamRecord{
		props: []ofamProp{
			{name: "title", kind: "text", value: "Fix Terminal Resize Deadlock"},
			{name: "status", kind: "enum", value: "active", choices: []string{"open", "active", "review", "done"}},
			{name: "priority", kind: "enum", value: "P0", choices: []string{"P0", "P1", "P2"}},
			{name: "starStatus", kind: "bool", value: "on"},
			{name: "pinStatus", kind: "bool", value: "on"},
			{name: "archiveStatus", kind: "bool", value: "off"},
			{name: "pipeline", kind: "ref", value: "◈ PR Gate Pipeline", choices: []string{"◈ PR Gate Pipeline", "◈ Nightly Archtest", "◈ Release Sign"}},
			{name: "parent", kind: "ref", value: "◆ Core Runtime Milestone", choices: []string{"◆ Core Runtime Milestone", "◆ Prototypes Showcase", "◆ Keybind Overhaul"}},
			{name: "id", kind: "text", value: "task_204_mux_resize"},
			{name: "kind", kind: "text", value: "task"},
			{name: "createdAt", kind: "timestamp", value: "2026-12-20 18:10 UTC"},
			{name: "updatedAt", kind: "timestamp", value: "2026-12-21 04:08 UTC"},
		},
	}
}

func (r *ofamRecord) Title() string { return "Tailored Show + All Properties" }
func (r *ofamRecord) Blurb() string {
	return "Interconnected noun show page paired 1-key away with Law-1 editable All Properties (zero hidden fields)."
}
func (r *ofamRecord) Kind() proto.Kind { return proto.KindRecord }

func (r *ofamRecord) Hints() []proto.Hint {
	if r.allProps {
		return []proto.Hint{
			{Key: "j/k", Label: "property"},
			{Key: "enter/space", Label: "edit/toggle"},
			{Key: "p/esc", Label: "tailored view"},
		}
	}
	return []proto.Hint{
		{Key: "p", Label: "all properties"},
		{Key: "s", Label: "status"},
		{Key: "*", Label: "star"},
		{Key: "P", Label: "pin"},
	}
}

func (r *ofamRecord) propVal(name string) string {
	for _, pr := range r.props {
		if pr.name == name {
			return pr.value
		}
	}
	return ""
}

func (r *ofamRecord) setProp(name, v string) {
	for i := range r.props {
		if r.props[i].name == name {
			r.props[i].value = v
			return
		}
	}
}

func (r *ofamRecord) Handle(k keymap.Key) bool {
	if r.allProps {
		switch k.Name {
		case "esc", "p":
			r.allProps = false
			return true
		case "j", "down":
			if r.propSel < len(r.props)-1 {
				r.propSel++
			}
			return true
		case "k", "up":
			if r.propSel > 0 {
				r.propSel--
			}
			return true
		case "enter", "space", "right", "l":
			r.cycleProp(r.propSel, 1)
			return true
		case "left", "h":
			r.cycleProp(r.propSel, -1)
			return true
		}
		return false
	}

	switch k.Name {
	case "esc":
		if r.note != "" {
			r.note = ""
			return true
		}
		return false
	case "p", "tab", "enter":
		r.allProps = true
		return true
	case "s":
		r.cycleProp(1, 1)
		return true
	case "*":
		r.cycleProp(3, 1)
		return true
	case "P":
		r.cycleProp(4, 1)
		return true
	}
	return false
}

func (r *ofamRecord) cycleProp(idx, delta int) {
	if idx < 0 || idx >= len(r.props) {
		return
	}
	pr := &r.props[idx]
	switch pr.kind {
	case "bool":
		if pr.value == "on" {
			pr.value = "off"
		} else {
			pr.value = "on"
		}
	case "enum", "ref":
		cur := 0
		for i, ch := range pr.choices {
			if ch == pr.value {
				cur = i
				break
			}
		}
		pr.value = pr.choices[(cur+delta+len(pr.choices))%len(pr.choices)]
	default:
		// Even universal metadata fields are editable in OFAM (no immutable lockouts!)
		pr.value = pr.value + " *"
	}
	r.note = fmt.Sprintf("Updated %s = %s", pr.name, pr.value)
}

func (r *ofamRecord) Tick(time.Time) bool { return false }

func (r *ofamRecord) Draw(s *render.Screen, rect render.Rect, pal render.Palette, live bool) {
	c := newCanvas(s, rect, pal, live)
	c.fill(pal.Bg)
	if c.w() < 18 || c.h() < 5 {
		c.trunc(0, 0, c.w(), "Task Show", pal.Text, pal.Bg, vt.AttrBold)
		return
	}

	// Hero Band (zero raw IDs!)
	if live && !r.allProps {
		c.cell(0, 0, '▎', c.focusFG(), pal.Bg, vt.AttrBold)
	}
	c.trunc(2, 0, c.w()-24, r.propVal("parent")+" › Task", pal.Muted, pal.Bg, 0)
	c.rightText(0, 2, r.propVal("priority")+" · "+r.propVal("status"), pal.SemanticColor(r.propVal("status")), pal.Bg, vt.AttrBold)

	flags := ""
	if r.propVal("starStatus") == "on" {
		flags += "★ "
	}
	if r.propVal("pinStatus") == "on" {
		flags += "◆ "
	}
	c.trunc(2, 1, c.w()-4, flags+r.propVal("title"), pal.Text, pal.Bg, vt.AttrBold)
	c.hline(2, 2, max(1, c.w()-4), '─', pal.Border, pal.Bg)

	if r.allProps {
		r.drawAllProperties(c.sub(0, 3, c.w(), max(1, c.h()-4)))
	} else {
		r.drawInterconnectedCanvas(c.sub(0, 3, c.w(), max(1, c.h()-4)))
	}

	c.drawHintRow(c.h()-1, r.Hints(), pal.Surface)
}

func (r *ofamRecord) drawInterconnectedCanvas(c canvas) {
	pal := c.palette()
	y := 1
	if c.h() < 10 {
		y = 0
	}
	// Band A: Pipeline & Relations
	c.trunc(2, y, c.w()-4, "LIVE WEB OF RELATIONS", pal.Muted, pal.Bg, vt.AttrBold)
	y++
	rels := [][3]string{
		{"◈", "Pipeline", strings.TrimPrefix(r.propVal("pipeline"), "◈ ") + "  (Stage: Neon Review)"},
		{"◉", "Pane", "Mux Resize Fix (Claude Opus) · running"},
		{"⑂", "PR", "Split mux snapshot outside lock · 14/14 passing"},
		{"?", "Question", "Confirm non-blocking snapshot copy? · open"},
		{"✎", "Document", "Pane Snapshot Invariant · synced"},
	}
	for _, rl := range rels {
		if y >= c.h()-2 {
			break
		}
		c.text(2, y, 2, rl[0], pal.Cyan, pal.Bg, vt.AttrBold)
		c.trunc(4, y, 10, rl[1], pal.TextDim, pal.Bg, 0)
		c.trunc(15, y, max(1, c.w()-17), rl[2], pal.Text, pal.Bg, 0)
		y++
	}

	y++
	if y < c.h()-2 {
		c.trunc(2, y, c.w()-4, "ACTIVE LANES", pal.Muted, pal.Bg, vt.AttrBold)
		y++
		lanes := []ofamLaneDot{
			{title: "Split Resize Lock", harness: "claude-opus", state: "done"},
			{title: "Concurrent Race Suite", harness: "codex-sol", state: "done"},
			{title: "Neon Pre-PR Review", harness: "gemini-neon", state: "running"},
		}
		for _, ln := range lanes {
			if y >= c.h()-1 {
				break
			}
			dot, col := ofamDotGlyph(pal, ln.state)
			c.text(2, y, 2, dot, col, pal.Bg, vt.AttrBold)
			c.trunc(4, y, max(1, c.w()-6), ln.title+"  ·  "+ln.harness+"  ("+ln.state+")", pal.Text, pal.Bg, 0)
			y++
		}
	}

	if r.note != "" && c.h() >= 3 {
		c.trunc(2, c.h()-1, c.w()-4, "● "+r.note, pal.Emerald, pal.Bg, 0)
	}
}

func (r *ofamRecord) drawAllProperties(c canvas) {
	pal := c.palette()
	c.trunc(2, 0, c.w()-4, "ALL PROPERTIES  ·  every field editable (zero hidden / zero immutable)", pal.Accent, pal.Bg, vt.AttrBold)
	avail := max(1, c.h()-2)
	start, end := scrollWindow(r.propSel, len(r.props), avail)
	y := 1
	for i := start; i < end && y < c.h()-1; i++ {
		pr := r.props[i]
		sel := i == r.propSel
		bg := pal.Bg
		if sel {
			bg = c.focusBG()
		}
		c.fillRect(1, y, c.w()-2, 1, ' ', pal.Text, bg, 0)
		if sel {
			c.cell(1, y, '▸', c.focusFG(), bg, vt.AttrBold)
		}
		c.trunc(3, y, 14, pr.name, pal.TextDim, bg, 0)
		c.trunc(18, y, 9, pr.kind, pal.Muted, bg, 0)
		switch pr.kind {
		case "bool":
			drawToggle(c, 28, y, pr.value == "on", bg)
		case "ref":
			c.trunc(28, y, max(1, c.w()-30), pr.value, pal.Cyan, bg, vt.AttrBold)
		case "enum":
			c.trunc(28, y, max(1, c.w()-30), pr.value, pal.SemanticColor(pr.value), bg, vt.AttrBold)
		default:
			c.trunc(28, y, max(1, c.w()-30), pr.value, pal.Text, bg, 0)
		}
		y++
	}
	if r.note != "" {
		c.trunc(2, c.h()-1, c.w()-4, "● "+r.note, pal.Emerald, pal.Bg, 0)
	}
}
