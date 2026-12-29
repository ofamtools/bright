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

type ofamLaneDot struct {
	title   string
	harness string
	state   string // done, running, review, blocked
}

type ofamCard struct {
	id       string // stored underneath; shown only in All Properties (Law 1)
	title    string
	queue    string
	status   string
	stage    int // 0=Plan, 1=Build, 2=Review, 3=Release
	starred  bool
	pinned   bool
	paneName string
	prTitle  string
	prState  string
	docTitle string
	question string
	lanes    []ofamLaneDot
}

type ofamAction struct {
	group string
	label string
	key   string
	kind  string // status, star, pin, props, jump
}

type ofamPage struct {
	cards      []ofamCard
	sel        int
	showProps  bool
	compactOpt bool // opt-out layout setting inside one renderer
	menuOpen   bool
	menuBuf    *textedit.Buffer
	menuSel    int
	toast      string
}

func newOfamPage() proto.Component {
	return &ofamPage{
		menuBuf: textedit.New(""),
		cards: []ofamCard{
			{
				id: "task-204", title: "Fix Terminal Resize Deadlock", queue: "Fast Track", status: "active", stage: 2,
				starred: true, pinned: true, paneName: "Mux Resize Fix (Claude Opus)",
				prTitle: "Split mux snapshot outside lock", prState: "14/14 passing",
				docTitle: "Pane Snapshot Invariant", question: "Confirm non-blocking copy?",
				lanes: []ofamLaneDot{
					{title: "Split Resize Lock", harness: "claude-opus", state: "done"},
					{title: "Concurrent Race Suite", harness: "codex-sol", state: "done"},
					{title: "Neon Pre-PR Review", harness: "gemini-neon", state: "running"},
					{title: "Docs & Release Note", harness: "claude-fable", state: "review"},
				},
			},
			{
				id: "task-209", title: "Bounded Inline Fuzzy Picker", queue: "Fast Track", status: "review", stage: 2,
				paneName: "Inline Picker Audit (Codex Sol)",
				prTitle:  "Support 40% terminal height cap", prState: "9/14 running",
				docTitle: "Picker Ergonomics Brief", question: "Default 40% vs 50% height?",
				lanes: []ofamLaneDot{
					{title: "Viewport Height Clamping", harness: "codex-sol", state: "done"},
					{title: "TTY Receipt Cleanup", harness: "claude-fable", state: "running"},
				},
			},
			{
				id: "task-211", title: "Zellij-Safe Keybinding Matrix", queue: "Up Next", status: "open", stage: 1,
				paneName: "Keybind Spec Writer (Fable)",
				prTitle:  "Audit Ctrl collisions across muxes", prState: "draft",
				docTitle: "Keybinding Matrix v2", question: "Expose leader fallback?",
				lanes: []ofamLaneDot{
					{title: "Inventory Reserved Keys", harness: "claude-fable", state: "done"},
					{title: "Update Binding Guide", harness: "claude-fable", state: "blocked"},
				},
			},
			{
				id: "task-198", title: "Pipeline Retry Backoff Cap", queue: "Ready", status: "done", stage: 3,
				starred: true, paneName: "Pipeline Retry (Gemini Neon)",
				prTitle: "Cap exponential backoff at 30s", prState: "merged",
				docTitle: "Resilience Policy", question: "",
				lanes: []ofamLaneDot{
					{title: "Backoff Engine", harness: "gemini-neon", state: "done"},
					{title: "Archtest Verification", harness: "codex-astra", state: "done"},
				},
			},
		},
	}
}

func (p *ofamPage) Title() string { return "Interconnected Work Canvas" }
func (p *ofamPage) Blurb() string {
	return "Spacious horizontal bands weaving pipeline DAG, flat task cards, 2-char lane dots, '.' fuzzy menu, and 'p' all-properties."
}
func (p *ofamPage) Kind() proto.Kind { return proto.KindPage }

func (p *ofamPage) Hints() []proto.Hint {
	if p.menuOpen {
		return []proto.Hint{
			{Key: "type", Label: "fuzzy filter"},
			{Key: "up/down", Label: "pick"},
			{Key: "enter", Label: "run"},
			{Key: "esc", Label: "close"},
		}
	}
	propsLbl := "all props"
	if p.showProps {
		propsLbl = "relations"
	}
	return []proto.Hint{
		{Key: "j/k", Label: "card"},
		{Key: ".", Label: "actions"},
		{Key: "s", Label: "status"},
		{Key: "*", Label: "star"},
		{Key: "p", Label: propsLbl},
		{Key: "v", Label: "density"},
	}
}

func (p *ofamPage) scopedActions() []ofamAction {
	card := p.cards[p.sel]
	acts := []ofamAction{
		{group: "Verbs", label: "Cycle status (" + card.status + ")", key: "s", kind: "status"},
		{group: "Verbs", label: "Toggle star", key: "*", kind: "star"},
		{group: "Verbs", label: "Toggle pin", key: "P", kind: "pin"},
		{group: "Verbs", label: "Inspect All Properties (Law 1)", key: "p", kind: "props"},
		{group: "Linked", label: "Attach pane: " + card.paneName, key: "i", kind: "jump"},
		{group: "Linked", label: "Open PR: " + card.prTitle, key: "o", kind: "jump"},
		{group: "Linked", label: "Open doc: " + card.docTitle, key: "d", kind: "jump"},
	}
	for _, ln := range card.lanes {
		acts = append(acts, ofamAction{
			group: "Lanes",
			label: "Focus lane: " + ln.title + " (" + ln.state + ")",
			kind:  "jump",
		})
	}
	q := strings.ToLower(strings.TrimSpace(p.menuBuf.String()))
	if q == "" {
		return acts
	}
	var out []ofamAction
	for _, a := range acts {
		if strings.Contains(strings.ToLower(a.group+" "+a.label), q) {
			out = append(out, a)
		}
	}
	return out
}

func (p *ofamPage) Handle(k keymap.Key) bool {
	if p.menuOpen {
		acts := p.scopedActions()
		switch k.Name {
		case "esc":
			if p.menuBuf.Len() > 0 {
				p.menuBuf.Clear()
				p.menuSel = 0
				return true
			}
			p.menuOpen = false
			return true
		case "up", "ctrl+k":
			if p.menuSel > 0 {
				p.menuSel--
			}
			return true
		case "down", "ctrl+j":
			if p.menuSel < len(acts)-1 {
				p.menuSel++
			}
			return true
		case "enter":
			if p.menuSel >= 0 && p.menuSel < len(acts) {
				p.runAction(acts[p.menuSel])
			}
			p.menuOpen = false
			p.menuBuf.Clear()
			p.menuSel = 0
			return true
		default:
			if p.menuBuf.HandleReadline(k) {
				p.menuSel = 0
				return true
			}
			return false
		}
	}

	switch k.Name {
	case "esc":
		if p.toast != "" {
			p.toast = ""
			return true
		}
		if p.showProps {
			p.showProps = false
			return true
		}
		return false
	case ".":
		p.menuOpen = true
		p.menuBuf.Clear()
		p.menuSel = 0
		return true
	case "j", "down":
		if p.sel < len(p.cards)-1 {
			p.sel++
		}
		return true
	case "k", "up":
		if p.sel > 0 {
			p.sel--
		}
		return true
	case "s":
		p.cycleStatus()
		return true
	case "*":
		p.cards[p.sel].starred = !p.cards[p.sel].starred
		p.toast = "Updated star on " + p.cards[p.sel].title
		return true
	case "P":
		p.cards[p.sel].pinned = !p.cards[p.sel].pinned
		p.toast = "Updated pin on " + p.cards[p.sel].title
		return true
	case "p", "tab":
		p.showProps = !p.showProps
		return true
	case "v":
		p.compactOpt = !p.compactOpt
		return true
	case "enter":
		p.menuOpen = true
		p.menuBuf.Clear()
		p.menuSel = 0
		return true
	}
	return false
}

func (p *ofamPage) cycleStatus() {
	c := &p.cards[p.sel]
	switch c.status {
	case "open":
		c.status = "active"
		c.stage = 1
	case "active":
		c.status = "review"
		c.stage = 2
	case "review":
		c.status = "done"
		c.stage = 3
	default:
		c.status = "open"
		c.stage = 0
	}
	p.toast = c.title + " -> " + c.status
}

func (p *ofamPage) runAction(a ofamAction) {
	switch a.kind {
	case "status":
		p.cycleStatus()
	case "star":
		p.cards[p.sel].starred = !p.cards[p.sel].starred
		p.toast = "Toggled star on " + p.cards[p.sel].title
	case "pin":
		p.cards[p.sel].pinned = !p.cards[p.sel].pinned
		p.toast = "Toggled pin on " + p.cards[p.sel].title
	case "props":
		p.showProps = !p.showProps
	default:
		p.toast = "Jumped: " + a.label
	}
}

func (p *ofamPage) Tick(time.Time) bool { return false }

func (p *ofamPage) Draw(s *render.Screen, r render.Rect, pal render.Palette, live bool) {
	c := newCanvas(s, r, pal, live)
	c.fill(pal.Bg)
	if c.w() < 18 || c.h() < 6 {
		c.trunc(0, 0, c.w(), "OFAM Canvas", pal.Text, pal.Bg, vt.AttrBold)
		return
	}

	// Band 1: Spacious Hero Band (no raw IDs, breadcrumb + human title + status)
	c.trunc(2, 0, c.w()-24, "Workspace › Core Runtime", pal.Muted, pal.Bg, 0)
	c.rightText(0, 2, "4 tasks · 3 active panes", pal.TextDim, pal.Bg, 0)
	c.trunc(2, 1, c.w()-20, "◈ Bright Release Readiness", pal.Text, pal.Bg, vt.AttrBold)
	c.rightText(1, 2, "active", pal.Emerald, pal.Bg, vt.AttrBold)

	// Band 2: Pipeline Stage Ribbon (Hatchet ASCII DAG ribbon)
	y := 3
	if c.h() >= 14 {
		curStage := p.cards[p.sel].stage
		stages := []string{"Plan", "Build", "Neon Review", "Release"}
		sx := 2
		for i, st := range stages {
			if sx >= c.w()-2 {
				break
			}
			if i > 0 {
				sx = c.text(sx, y, c.w()-sx, " ──▶ ", pal.Border, pal.Bg, 0)
			}
			dot := "○ "
			fg, bg, attr := pal.Muted, pal.Bg, vt.Attr(0)
			if i < curStage {
				dot, fg = "● ", pal.Emerald
			} else if i == curStage {
				dot, fg, bg, attr = "◉ ", pal.Cyan, pal.SurfaceHi, vt.AttrBold
			}
			sx = c.text(sx, y, c.w()-sx, " "+dot+st+" ", fg, bg, attr)
		}
		y += 2
	}

	// Band 3: Asymmetric Left (Flat Task Cards) + Right (Live Relations / All Props Rail)
	footH := 1
	if p.toast != "" && c.h() >= 10 {
		footH = 2
	}
	bodyH := max(2, c.h()-y-footH)
	bodyC := c.sub(0, y, c.w(), bodyH)

	showRail := bodyC.w() >= 84
	if showRail {
		leftW := bodyC.w() * 64 / 100
		p.drawCardList(bodyC.sub(1, 0, leftW-2, bodyH))
		bodyC.vline(leftW, 0, bodyH, '│', pal.Border, pal.Bg)
		p.drawRail(bodyC.sub(leftW+2, 0, bodyC.w()-leftW-3, bodyH))
	} else if p.showProps {
		// 60-col floor fallback: rail becomes full-width toggleable drawer!
		p.drawRail(bodyC.sub(2, 0, bodyC.w()-4, bodyH))
	} else {
		p.drawCardList(bodyC.sub(1, 0, bodyC.w()-2, bodyH))
	}

	if footH == 2 {
		c.trunc(2, c.h()-2, c.w()-4, "● "+p.toast, pal.Emerald, pal.Bg, 0)
	}
	c.drawHintRow(c.h()-1, p.Hints(), pal.Surface)

	if p.menuOpen {
		p.drawScopedMenu(c)
	}
}

func (p *ofamPage) drawCardList(c canvas) {
	pal := c.palette()
	y := 0
	for i, card := range p.cards {
		if y >= c.h() {
			break
		}
		sel := i == p.sel && !p.menuOpen
		bg := pal.Bg
		if sel {
			bg = c.focusBG()
		}
		cardH := 2
		if p.compactOpt || c.h() < 12 {
			cardH = 1
		}
		// Flat card-to-card focus: whole card is ONE unit!
		c.fillRect(0, y, c.w(), min(cardH, c.h()-y), ' ', pal.Text, bg, 0)
		if sel {
			for row := 0; row < min(cardH, c.h()-y); row++ {
				c.cell(0, y+row, '▎', c.focusFG(), bg, vt.AttrBold)
			}
		}

		// Row 1: status dot + human title + star + queue
		flags := ""
		if card.starred {
			flags += "★ "
		}
		stCol := pal.SemanticColor(card.status)
		c.cell(2, y, '●', stCol, bg, vt.AttrBold)
		titleMax := max(10, c.w()-24)
		c.trunc(4, y, titleMax, flags+card.title, pal.Text, bg, vt.AttrBold)
		c.rightText(y, 1, card.status+" · "+card.queue, stCol, bg, 0)
		y++

		// Row 2: 2-char lane dots + connected pane/PR context
		if cardH == 2 && y < c.h() {
			x := 4
			for _, ln := range card.lanes {
				dot, col := ofamDotGlyph(pal, ln.state)
				x = c.text(x, y, c.w()-x, dot+" ", col, bg, vt.AttrBold)
			}
			x = c.text(x, y, c.w()-x, " ", pal.Muted, bg, 0)
			ctx := card.paneName + "  ·  " + card.prState
			c.trunc(x, y, max(1, c.w()-x-1), ctx, pal.TextDim, bg, 0)
			y++
		}
		if !p.compactOpt && y < c.h() {
			y++ // spacious breathing row between cards
		}
	}
}

func (p *ofamPage) drawRail(c canvas) {
	pal := c.palette()
	card := p.cards[p.sel]
	if p.showProps {
		c.trunc(0, 0, c.w(), "ALL PROPERTIES (LAW 1)", pal.Accent, pal.Bg, vt.AttrBold)
		props := [][2]string{
			{"id", card.id},
			{"kind", "task"},
			{"title", card.title},
			{"status", card.status},
			{"queue", card.queue},
			{"starStatus", fmt.Sprintf("%v", card.starred)},
			{"pinStatus", fmt.Sprintf("%v", card.pinned)},
			{"createdAt", "2026-12-20 18:10"},
			{"updatedAt", "2026-12-21 04:08"},
			{"pane", card.paneName},
			{"pr", card.prTitle},
		}
		for i, kv := range props {
			if 2+i >= c.h() {
				break
			}
			c.trunc(0, 2+i, 12, kv[0], pal.Muted, pal.Bg, 0)
			c.trunc(13, 2+i, max(1, c.w()-13), kv[1], pal.Text, pal.Bg, 0)
		}
		return
	}

	c.trunc(0, 0, c.w(), "CONNECTED GRAPH", pal.TextDim, pal.Bg, vt.AttrBold)
	y := 2
	rel := func(glyph, label, val string, col vt.Color) {
		if y >= c.h() || val == "" {
			return
		}
		c.text(0, y, 2, glyph, col, pal.Bg, vt.AttrBold)
		c.trunc(2, y, 9, label, pal.Muted, pal.Bg, 0)
		c.trunc(11, y, max(1, c.w()-11), val, pal.Text, pal.Bg, 0)
		y++
	}
	rel("◉", "Pane", card.paneName, pal.Cyan)
	rel("◈", "PR", card.prTitle, pal.Pink)
	rel("✎", "Doc", card.docTitle, pal.Violet)
	rel("?", "Ask", card.question, pal.Amber)

	y++
	if y < c.h() {
		c.trunc(0, y, c.w(), "LANES (2-CHAR DOTS)", pal.TextDim, pal.Bg, vt.AttrBold)
		y++
		for _, ln := range card.lanes {
			if y >= c.h() {
				break
			}
			dot, col := ofamDotGlyph(pal, ln.state)
			c.text(0, y, 2, dot, col, pal.Bg, vt.AttrBold)
			c.trunc(2, y, max(1, c.w()-2), ln.title+" · "+ln.harness, pal.TextDim, pal.Bg, 0)
			y++
		}
	}
}

func (p *ofamPage) drawScopedMenu(c canvas) {
	pal := c.palette()
	mw := min(c.w()-4, 62)
	mh := min(c.h()-3, 13)
	if mw < 20 || mh < 6 {
		return
	}
	m := c.sub((c.w()-mw)/2, max(1, (c.h()-1-mh)/2), mw, mh)
	m.box(0, 0, m.w(), m.h(), c.focusBorder(), pal.Surface, true)
	m.trunc(2, 0, m.w()-4, " Actions · "+p.cards[p.sel].title+" ", pal.Text, pal.Surface, vt.AttrBold)
	m.text(2, 1, 2, ".", c.focusFG(), pal.Surface, vt.AttrBold)
	drawInputField(m, 4, 1, max(1, m.w()-6), p.menuBuf, "fuzzy filter actions or linked jumps…", true, pal.Surface)
	m.hline(1, 2, m.w()-2, '─', pal.Border, pal.Surface)

	acts := p.scopedActions()
	if len(acts) == 0 {
		m.trunc(2, 3, m.w()-4, "No scoped actions match "+p.menuBuf.String(), pal.Muted, pal.Surface, vt.AttrItalic)
		return
	}
	p.menuSel = clamp(p.menuSel, 0, len(acts)-1)
	start, end := scrollWindow(p.menuSel, len(acts), max(1, m.h()-4))
	y := 3
	for i := start; i < end; i++ {
		a := acts[i]
		sel := i == p.menuSel
		bg := pal.Surface
		if sel {
			bg = m.focusBG()
		}
		m.fillRect(1, y, m.w()-2, 1, ' ', pal.Text, bg, 0)
		if sel {
			m.cell(1, y, '▸', m.focusFG(), bg, vt.AttrBold)
		}
		m.trunc(3, y, 7, a.group, pal.Muted, bg, 0)
		m.trunc(11, y, max(1, m.w()-16), a.label, pal.Text, bg, 0)
		if a.key != "" {
			m.rightText(y, 2, a.key, pal.Cyan, bg, vt.AttrBold)
		}
		y++
	}
}

func ofamDotGlyph(pal render.Palette, state string) (string, vt.Color) {
	switch state {
	case "done":
		return "●", pal.Emerald
	case "running":
		return "◐", pal.Cyan
	case "review":
		return "◉", pal.Amber
	case "blocked":
		return "✗", pal.Rose
	default:
		return "○", pal.Muted
	}
}
