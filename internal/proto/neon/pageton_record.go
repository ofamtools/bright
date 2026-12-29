package neon

import (
	"fmt"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type pagetonRecord struct {
	tab    int // 0=Overview, 1=Metadata, 2=History
	pinned bool
	status string
	scroll int
}

func newPagetonRecord() proto.Component {
	return &pagetonRecord{
		tab:    0,
		status: "active",
	}
}

func (r *pagetonRecord) Title() string { return "Editorial Document Dossier" }
func (r *pagetonRecord) Blurb() string {
	return "Tabbed detail view with generous spacing, aligned metadata, and logical-order Unicode notes."
}
func (r *pagetonRecord) Kind() proto.Kind { return proto.KindRecord }

func (r *pagetonRecord) Hints() []proto.Hint {
	return []proto.Hint{
		{Key: "1/2/3", Label: "tab"},
		{Key: "j/k", Label: "scroll"},
		{Key: "p", Label: "pin"},
		{Key: "s", Label: "cycle status"},
	}
}

func (r *pagetonRecord) Handle(k keymap.Key) bool {
	switch k.Name {
	case "esc":
		if r.tab != 0 {
			r.tab = 0
			r.scroll = 0
			return true
		}
		return false
	case "1":
		r.tab = 0
		r.scroll = 0
		return true
	case "2":
		r.tab = 1
		r.scroll = 0
		return true
	case "3":
		r.tab = 2
		r.scroll = 0
		return true
	case "tab", "]":
		r.tab = (r.tab + 1) % 3
		r.scroll = 0
		return true
	case "backtab", "[":
		r.tab = (r.tab + 2) % 3
		r.scroll = 0
		return true
	case "j", "down":
		r.scroll++
		return true
	case "k", "up":
		if r.scroll > 0 {
			r.scroll--
		}
		return true
	case "p":
		r.pinned = !r.pinned
		return true
	case "s", "enter":
		switch r.status {
		case "active":
			r.status = "review"
		case "review":
			r.status = "archived"
		default:
			r.status = "active"
		}
		return true
	}
	return false
}

func (r *pagetonRecord) Tick(time.Time) bool { return false }

func (r *pagetonRecord) Draw(s *render.Screen, rect render.Rect, pal render.Palette, live bool) {
	c := newCanvas(s, rect, pal, live)
	c.fill(pal.Bg)
	if c.w() < 16 || c.h() < 5 {
		c.trunc(0, 0, c.w(), "Document", pal.Text, pal.Bg, vt.AttrBold)
		return
	}

	// Title row (monochrome-first + quiet pin/status)
	pinMark := ""
	if r.pinned {
		pinMark = "◆ "
	}
	if live {
		c.cell(0, 0, '▎', c.focusFG(), pal.Bg, vt.AttrBold)
	}
	c.trunc(2, 0, c.w()-16, pinMark+"D-12 · Terminal Rendering & BiDi Spec", pal.Text, pal.Bg, vt.AttrBold)
	c.rightText(0, 2, r.status, pal.SemanticColor(r.status), pal.Bg, vt.AttrBold)

	// Tab bar
	tabs := []string{"Overview", "Metadata", "History"}
	tx := 2
	for i, name := range tabs {
		fg, attr := pal.Muted, vt.Attr(0)
		bg := pal.Bg
		if i == r.tab {
			fg = pal.Text
			attr = vt.AttrBold | vt.AttrUnderline
			bg = c.focusBG()
		}
		tx = c.text(tx, 2, c.w()-tx-2, " "+name+" ", fg, bg, attr) + 2
	}
	c.hline(2, 3, max(1, c.w()-4), '─', pal.Border, pal.Bg)

	body := c.sub(2, 5, max(8, c.w()-4), max(1, c.h()-6))
	var lines []string
	switch r.tab {
	case 0:
		lines = []string{
			"SUMMARY",
			"Bright renders every surface through display-width aware cells so wide CJK",
			"glyphs (设计规范), accented Latin (résumé), and status symbols stay aligned.",
			"",
			"LOGICAL TEXT & RTL POLICY",
			"Store Arabic and Hebrew text in logical order without manual reversal.",
			"Example note: مرحبا بالعالم (shaping belongs to the terminal emulator).",
			"",
			"LINKED ARTIFACTS",
			"• PR #418 — Split mux snapshot copy outside resize lock",
			"• Task T-204 — Fix terminal resize deadlock in pane mux",
		}
	case 1:
		lines = []string{
			fmt.Sprintf("Document ID:   D-12"),
			fmt.Sprintf("Status:        %s", r.status),
			fmt.Sprintf("Pinned:        %v", r.pinned),
			fmt.Sprintf("Author:        Gemini 4 Neon"),
			fmt.Sprintf("Updated:       2026-12-21 04:08 UTC"),
			fmt.Sprintf("Path:          docs/terminal-bidi-spec.md"),
			fmt.Sprintf("Min Grid:      80x24 baseline (degrades to 20x6)"),
		}
	default:
		lines = []string{
			"2026-12-21 04:08  Added display-width test matrix for CJK and emoji",
			"2026-12-20 22:15  Documented logical-order RTL rule (no manual reversal)",
			"2026-12-19 18:40  Linked PR #418 and Task T-204",
			"2026-12-18 11:05  Created initial specification draft",
		}
	}

	maxS := max(0, len(lines)-body.h())
	if r.scroll > maxS {
		r.scroll = maxS
	}
	for y := 0; y < body.h() && r.scroll+y < len(lines); y++ {
		line := lines[r.scroll+y]
		fg := pal.Text
		attrs := vt.Attr(0)
		if line == "SUMMARY" || line == "LOGICAL TEXT & RTL POLICY" || line == "LINKED ARTIFACTS" {
			fg = pal.Muted
			attrs = vt.AttrBold
		}
		body.trunc(0, y, body.w(), line, fg, pal.Bg, attrs)
	}

	c.drawHintRow(c.h()-1, r.Hints(), pal.Surface)
}
