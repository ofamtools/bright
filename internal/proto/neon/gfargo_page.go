package neon

import (
	"fmt"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type gfPaneRow struct {
	id      string
	name    string
	harness string
	state   string
	diff    []string
	logs    []string
	env     []string
}

type gfTaskRow struct {
	id     string
	title  string
	prio   string
	status string
}

type gfUndoEntry struct {
	kind  string
	index int
	prev  string
}

type gfargoPage struct {
	focusPanel int // 0=panes, 1=tasks, 2=inspector
	subTab     int // 0=Diff, 1=Log, 2=Env
	paneSel    int
	taskSel    int
	inspScroll int
	ascii      bool
	showHelp   bool
	statusMsg  string
	panes      []gfPaneRow
	tasks      []gfTaskRow
	undoStack  []gfUndoEntry
}

func newGfargoPage() proto.Component {
	return &gfargoPage{
		focusPanel: 0,
		subTab:     0,
		panes: []gfPaneRow{
			{
				id: "p-14", name: "mux-resize-fix", harness: "claude", state: "RUN",
				diff: []string{
					"@@ internal/mux/resize.go:41 @@",
					"- m.mu.Lock(); defer m.mu.Unlock(); s.Resize(w, h)",
					"+ s := m.lookup(id)",
					"+ if s != nil { s.Resize(w, h) }",
				},
				logs: []string{
					"04:08:11  running go test -race ./internal/mux/...",
					"04:08:12  PASS TestResizeConcurrentSnapshot (0.41s)",
					"04:08:13  PASS TestDrainOnClose (0.12s)",
					"04:08:14  ready for review on branch fix/pane-scroll",
				},
				env: []string{
					"BRIGHT_PANE=p-14",
					"BRIGHT_HARNESS=claude-opus",
					"BRIGHT_CWD=~/proj/bright",
					"BRIGHT_TASK=T-204",
				},
			},
			{
				id: "p-19", name: "pr-418-audit", harness: "codex", state: "WAIT",
				diff: []string{
					"@@ internal/render/screen.go:188 @@",
					"- s.SetCell(r.X+x, r.Y+y, cell)",
					"+ if x < r.W && y < r.H { s.SetCell(r.X+x, r.Y+y, cell) }",
				},
				logs: []string{
					"04:05:02  checked 14 files in PR #418",
					"04:05:19  waiting on owner answer for Q-19",
				},
				env: []string{
					"BRIGHT_PANE=p-19",
					"BRIGHT_HARNESS=codex-sol",
					"BRIGHT_TASK=T-209",
				},
			},
			{
				id: "p-22", name: "pipeline-retry", harness: "neon", state: "OK",
				diff: []string{
					"@@ internal/pipeline/engine.go:94 @@",
					"- maxRetries = 1",
					"+ maxRetries = 3",
				},
				logs: []string{
					"03:59:10  retry backoff verified",
					"03:59:44  all 28 unit tests passed",
				},
				env: []string{
					"BRIGHT_PANE=p-22",
					"BRIGHT_HARNESS=gemini-neon",
					"BRIGHT_TASK=T-198",
				},
			},
			{
				id: "p-25", name: "doc-keybinds", harness: "claude", state: "ERR",
				diff: []string{
					"@@ docs/keybindings.md:12 @@",
					"- ctrl+p  palette",
					"+ : / ctrl+p  command palette (Zellij-safe)",
				},
				logs: []string{
					"04:01:02  lint failed: broken anchor #modal-esc",
					"04:01:03  exit status 1",
				},
				env: []string{
					"BRIGHT_PANE=p-25",
					"BRIGHT_HARNESS=claude-fable",
					"BRIGHT_TASK=T-211",
				},
			},
		},
		tasks: []gfTaskRow{
			{id: "T-204", title: "Fix resize deadlock in mux", prio: "P0", status: "ACTIVE"},
			{id: "T-209", title: "Review PR #418 screen clip", prio: "P1", status: "REVIEW"},
			{id: "T-198", title: "Add pipeline backoff cap", prio: "P1", status: "DONE"},
			{id: "T-211", title: "Document Zellij-safe keys", prio: "P2", status: "OPEN"},
		},
	}
}

func (p *gfargoPage) Title() string { return "Multi-Panel Workbench" }
func (p *gfargoPage) Blurb() string {
	return "Lazygit-style numbered panels with heavy focus borders, responsive collapse, and undo."
}
func (p *gfargoPage) Kind() proto.Kind { return proto.KindPage }

func (p *gfargoPage) Hints() []proto.Hint {
	if p.showHelp {
		return []proto.Hint{
			{Key: "esc/?", Label: "close help"},
		}
	}
	base := []proto.Hint{
		{Key: "1/2/3", Label: "panel"},
		{Key: "j/k", Label: "move"},
	}
	switch p.focusPanel {
	case 0:
		base = append(base, proto.Hint{Key: "space", Label: "pause/run"})
	case 1:
		base = append(base, proto.Hint{Key: "space", Label: "cycle status"})
	default:
		base = append(base, proto.Hint{Key: "[/]", Label: "sub-tab"})
	}
	base = append(base,
		proto.Hint{Key: "z", Label: "undo"},
		proto.Hint{Key: "a", Label: "ascii"},
		proto.Hint{Key: "?", Label: "help"},
	)
	return base
}

func (p *gfargoPage) Handle(k keymap.Key) bool {
	if p.showHelp {
		if k.Name == "esc" || k.Name == "?" || k.Name == "q" {
			p.showHelp = false
			return true
		}
		return false
	}

	switch k.Name {
	case "esc":
		if p.statusMsg != "" {
			p.statusMsg = ""
			return true
		}
		return false
	case "?":
		p.showHelp = true
		return true
	case "a":
		p.ascii = !p.ascii
		if p.ascii {
			p.statusMsg = "ASCII border fallback enabled"
		} else {
			p.statusMsg = "Unicode single/heavy borders enabled"
		}
		return true
	case "1":
		p.focusPanel = 0
		return true
	case "2":
		p.focusPanel = 1
		return true
	case "3":
		p.focusPanel = 2
		return true
	case "tab":
		p.focusPanel = (p.focusPanel + 1) % 3
		return true
	case "backtab":
		p.focusPanel = (p.focusPanel + 2) % 3
		return true
	case "[":
		p.subTab = (p.subTab + 2) % 3
		p.inspScroll = 0
		return true
	case "]":
		p.subTab = (p.subTab + 1) % 3
		p.inspScroll = 0
		return true
	case "j", "down":
		switch p.focusPanel {
		case 0:
			if p.paneSel < len(p.panes)-1 {
				p.paneSel++
				p.inspScroll = 0
			}
		case 1:
			if p.taskSel < len(p.tasks)-1 {
				p.taskSel++
			}
		case 2:
			p.inspScroll++
		}
		return true
	case "k", "up":
		switch p.focusPanel {
		case 0:
			if p.paneSel > 0 {
				p.paneSel--
				p.inspScroll = 0
			}
		case 1:
			if p.taskSel > 0 {
				p.taskSel--
			}
		case 2:
			if p.inspScroll > 0 {
				p.inspScroll--
			}
		}
		return true
	case "space", "enter":
		if p.focusPanel == 0 && len(p.panes) > 0 {
			cur := &p.panes[p.paneSel]
			p.undoStack = append(p.undoStack, gfUndoEntry{kind: "pane", index: p.paneSel, prev: cur.state})
			if cur.state == "RUN" {
				cur.state = "WAIT"
			} else {
				cur.state = "RUN"
			}
			p.statusMsg = fmt.Sprintf("✓ %s -> %s (z to undo)", cur.id, cur.state)
			return true
		}
		if p.focusPanel == 1 && len(p.tasks) > 0 {
			cur := &p.tasks[p.taskSel]
			p.undoStack = append(p.undoStack, gfUndoEntry{kind: "task", index: p.taskSel, prev: cur.status})
			switch cur.status {
			case "OPEN":
				cur.status = "ACTIVE"
			case "ACTIVE":
				cur.status = "REVIEW"
			case "REVIEW":
				cur.status = "DONE"
			default:
				cur.status = "OPEN"
			}
			p.statusMsg = fmt.Sprintf("✓ %s -> %s (z to undo)", cur.id, cur.status)
			return true
		}
		if p.focusPanel == 2 {
			p.subTab = (p.subTab + 1) % 3
			p.inspScroll = 0
			return true
		}
	case "z":
		if len(p.undoStack) == 0 {
			p.statusMsg = "! Nothing to undo"
			return true
		}
		last := p.undoStack[len(p.undoStack)-1]
		p.undoStack = p.undoStack[:len(p.undoStack)-1]
		if last.kind == "pane" && last.index < len(p.panes) {
			p.panes[last.index].state = last.prev
			p.statusMsg = fmt.Sprintf("✓ Undid %s -> %s", p.panes[last.index].id, last.prev)
		} else if last.kind == "task" && last.index < len(p.tasks) {
			p.tasks[last.index].status = last.prev
			p.statusMsg = fmt.Sprintf("✓ Undid %s -> %s", p.tasks[last.index].id, last.prev)
		}
		return true
	}
	return false
}

func (p *gfargoPage) Tick(time.Time) bool { return false }

func (p *gfargoPage) Draw(s *render.Screen, r render.Rect, pal render.Palette, live bool) {
	c := newCanvas(s, r, pal, live)
	c.fill(pal.Bg)

	if c.w() < 22 || c.h() < 7 {
		c.trunc(1, 1, c.w()-2, "terminal too small", pal.Amber, pal.Bg, vt.AttrBold)
		c.trunc(1, 2, c.w()-2, "need 22x7", pal.TextDim, pal.Bg, 0)
		if live {
			c.cell(0, 1, '▎', c.focusFG(), pal.Bg, vt.AttrBold)
		}
		return
	}

	// Persistent context header (1 row)
	c.trunc(1, 0, c.w()-22, "bright  proto/neon", pal.Text, pal.Bg, vt.AttrBold)
	modeLabel := fmt.Sprintf("panel %d/3", p.focusPanel+1)
	if p.ascii {
		modeLabel += " · ASCII"
	}
	c.rightText(0, 1, modeLabel, pal.TextDim, pal.Bg, 0)

	// Footer: optional status line + contextual hint line
	footH := 1
	if p.statusMsg != "" && c.h() >= 10 {
		footH = 2
	}
	bodyH := max(3, c.h()-1-footH)
	bodyC := c.sub(0, 1, c.w(), bodyH)

	// Responsive breakpoint ladder:
	// Wide/Standard (>= 64 cols): left stacked [1]+[2], right [3] Inspector.
	// Narrow (< 64 cols): single focused panel with top jump strip.
	if bodyC.w() >= 64 {
		leftW := clamp(bodyC.w()*38/100, 26, 44)
		rightW := bodyC.w() - leftW
		topH := max(3, bodyC.h()/2)
		botH := max(3, bodyC.h()-topH)

		p.drawPanesBox(bodyC.sub(0, 0, leftW, topH), p.focusPanel == 0)
		p.drawTasksBox(bodyC.sub(0, topH, leftW, botH), p.focusPanel == 1)
		p.drawInspectorBox(bodyC.sub(leftW, 0, rightW, bodyC.h()), p.focusPanel == 2)
	} else {
		// Narrow single-pane collapse with jump tabs
		names := []string{"1 Panes", "2 Tasks", "3 Detail"}
		tx := 1
		for i, nm := range names {
			fg, bg, attr := pal.TextDim, pal.Bg, vt.Attr(0)
			if i == p.focusPanel {
				fg, bg, attr = pal.Text, c.focusBG(), vt.AttrBold
			}
			tx = c.text(tx, 1, bodyC.w()-tx, " "+nm+" ", fg, bg, attr) + 1
		}
		single := bodyC.sub(0, 1, bodyC.w(), max(3, bodyC.h()-1))
		switch p.focusPanel {
		case 0:
			p.drawPanesBox(single, true)
		case 1:
			p.drawTasksBox(single, true)
		default:
			p.drawInspectorBox(single, true)
		}
	}

	if footH == 2 {
		col := pal.Emerald
		if len(p.statusMsg) > 0 && p.statusMsg[0] == '!' {
			col = pal.Amber
		}
		c.trunc(1, c.h()-2, c.w()-2, p.statusMsg, col, pal.Bg, 0)
	}
	drawGfargoFooter(c, c.h()-1, p.Hints(), p.ascii)

	if p.showHelp {
		p.drawHelpModal(c)
	}
}

func (p *gfargoPage) drawPanelFrame(c canvas, title string, focused bool) {
	pal := c.palette()
	borderFG := pal.Border
	titleFG := pal.TextDim
	titleAttr := vt.Attr(0)
	if focused {
		borderFG = c.focusBorder()
		titleFG = pal.Text
		titleAttr = vt.AttrBold
	}
	if p.ascii {
		c.asciiBox(0, 0, c.w(), c.h(), borderFG, pal.Bg, true)
	} else if focused {
		c.heavyBox(0, 0, c.w(), c.h(), borderFG, pal.Bg, true)
	} else {
		c.sharpBox(0, 0, c.w(), c.h(), borderFG, pal.Bg, true)
	}
	prefix := " "
	if focused {
		if p.ascii {
			prefix = " > "
		} else {
			prefix = " ▸ "
		}
	}
	c.trunc(1, 0, max(1, c.w()-3), prefix+title+" ", titleFG, pal.Bg, titleAttr)
}

func (p *gfargoPage) drawPanesBox(c canvas, focused bool) {
	pal := c.palette()
	p.drawPanelFrame(c, fmt.Sprintf("[1] Panes (%d/%d)", p.paneSel+1, len(p.panes)), focused)
	inner := c.sub(1, 1, max(0, c.w()-2), max(0, c.h()-2))
	start, end := scrollWindow(p.paneSel, len(p.panes), inner.h())
	y := 0
	for i := start; i < end; i++ {
		row := p.panes[i]
		sel := i == p.paneSel
		bg := pal.Bg
		fg := pal.Text
		attrs := vt.Attr(0)
		if sel && focused {
			bg = c.focusBG()
			attrs = vt.AttrBold
		} else if sel {
			bg = pal.SurfaceHi
		}
		inner.fillRect(0, y, inner.w(), 1, ' ', fg, bg, 0)
		stateCol := gfStateColor(pal, row.state)
		inner.trunc(0, y, 5, row.state, stateCol, bg, vt.AttrBold)
		inner.trunc(6, y, 5, row.id, pal.TextDim, bg, 0)
		inner.trunc(12, y, max(1, inner.w()-12), row.name, fg, bg, attrs)
		y++
	}
}

func (p *gfargoPage) drawTasksBox(c canvas, focused bool) {
	pal := c.palette()
	p.drawPanelFrame(c, fmt.Sprintf("[2] Tasks (%d/%d)", p.taskSel+1, len(p.tasks)), focused)
	inner := c.sub(1, 1, max(0, c.w()-2), max(0, c.h()-2))
	start, end := scrollWindow(p.taskSel, len(p.tasks), inner.h())
	y := 0
	for i := start; i < end; i++ {
		row := p.tasks[i]
		sel := i == p.taskSel
		bg := pal.Bg
		fg := pal.Text
		attrs := vt.Attr(0)
		if sel && focused {
			bg = c.focusBG()
			attrs = vt.AttrBold
		} else if sel {
			bg = pal.SurfaceHi
		}
		inner.fillRect(0, y, inner.w(), 1, ' ', fg, bg, 0)
		inner.trunc(0, y, 3, row.prio, pal.SemanticColor(row.prio), bg, vt.AttrBold)
		inner.trunc(4, y, 6, row.status, gfStateColor(pal, row.status), bg, 0)
		inner.trunc(11, y, max(1, inner.w()-11), row.title, fg, bg, attrs)
		y++
	}
}

func (p *gfargoPage) drawInspectorBox(c canvas, focused bool) {
	pal := c.palette()
	tabs := []string{"Diff", "Log", "Env"}
	pane := p.panes[p.paneSel]
	p.drawPanelFrame(c, fmt.Sprintf("[3] %s · %s", pane.id, pane.name), focused)
	inner := c.sub(1, 1, max(0, c.w()-2), max(0, c.h()-2))
	if inner.h() < 2 {
		return
	}

	// Sub-tab bar inside right panel (lazygit pattern)
	tx := 0
	for i, name := range tabs {
		fg, attr := pal.TextDim, vt.Attr(0)
		if i == p.subTab {
			fg, attr = pal.Cyan, vt.AttrBold|vt.AttrUnderline
		}
		tx = inner.text(tx, 0, inner.w()-tx, name, fg, pal.Bg, attr)
		tx = inner.text(tx, 0, inner.w()-tx, "   ", pal.Muted, pal.Bg, 0)
	}
	inner.rightText(0, 0, pane.harness, pal.Muted, pal.Bg, 0)

	var lines []string
	switch p.subTab {
	case 0:
		lines = pane.diff
	case 1:
		lines = pane.logs
	default:
		lines = pane.env
	}

	avail := max(0, inner.h()-2)
	maxS := max(0, len(lines)-avail)
	if p.inspScroll > maxS {
		p.inspScroll = maxS
	}
	for row := 0; row < avail && p.inspScroll+row < len(lines); row++ {
		line := lines[p.inspScroll+row]
		col := pal.Text
		if len(line) > 0 {
			switch line[0] {
			case '+':
				col = pal.Emerald
			case '-':
				col = pal.Rose
			case '@':
				col = pal.Cyan
			}
		}
		inner.trunc(0, 2+row, inner.w(), line, col, pal.Bg, 0)
	}
}

func (p *gfargoPage) drawHelpModal(c canvas) {
	pal := c.palette()
	mw := min(c.w()-4, 58)
	mh := min(c.h()-2, 13)
	if mw < 20 || mh < 6 {
		return
	}
	modal := c.sub((c.w()-mw)/2, max(1, (c.h()-mh)/2), mw, mh)
	if p.ascii {
		modal.asciiBox(0, 0, modal.w(), modal.h(), c.focusBorder(), pal.Surface, true)
	} else {
		modal.heavyBox(0, 0, modal.w(), modal.h(), c.focusBorder(), pal.Surface, true)
	}
	modal.trunc(2, 0, modal.w()-4, " Keybindings (Esc to close) ", pal.Text, pal.Surface, vt.AttrBold)
	rows := [][2]string{
		{"1 / 2 / 3", "Jump directly to panel"},
		{"Tab", "Cycle panel focus"},
		{"j / k", "Move selection or scroll"},
		{"[ / ]", "Switch Diff / Log / Env sub-tab"},
		{"Space", "Toggle pane state or task status"},
		{"z", "Undo last state change"},
		{"a", "Toggle ASCII border fallback"},
	}
	for i, rw := range rows {
		if 2+i >= modal.h()-1 {
			break
		}
		modal.trunc(2, 2+i, 12, rw[0], pal.Cyan, pal.Surface, vt.AttrBold)
		modal.trunc(15, 2+i, modal.w()-17, rw[1], pal.Text, pal.Surface, 0)
	}
}

func gfStateColor(pal render.Palette, state string) vt.Color {
	switch state {
	case "RUN", "ACTIVE", "OK", "DONE", "PASS":
		return pal.Emerald
	case "WAIT", "REVIEW", "STALE", "WARN":
		return pal.Amber
	case "ERR", "FAIL":
		return pal.Rose
	default:
		return pal.Blue
	}
}

func drawGfargoFooter(c canvas, y int, hints []proto.Hint, ascii bool) {
	pal := c.palette()
	c.fillRect(0, y, c.w(), 1, ' ', pal.TextDim, pal.Surface, 0)
	sep := " ⋅ "
	if ascii {
		sep = " | "
	}
	x := 1
	for i, h := range hints {
		piece := h.Key + " " + h.Label
		need := len(piece)
		if i > 0 {
			need += len(sep)
		}
		if x+need >= c.w() && i > 0 {
			break
		}
		if i > 0 {
			x = c.text(x, y, c.w()-x, sep, pal.Muted, pal.Surface, 0)
		}
		x = c.text(x, y, c.w()-x, h.Key, pal.Text, pal.Surface, vt.AttrBold)
		x = c.text(x, y, c.w()-x, " "+h.Label, pal.TextDim, pal.Surface, 0)
	}
}
