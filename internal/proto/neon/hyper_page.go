package neon

import (
	"fmt"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type hyperWorkflow struct {
	name      string
	status    string
	tokRate   []int
	latencyMs []int
	queue     int
	gpuAvail  bool
	gpuPct    int
	runs      []string
}

type hyperPage struct {
	focus     int // 0=sidebar, 1=telemetry, 2=results
	jumpMode  bool
	wfSel     int
	resSel    int
	workflows []hyperWorkflow
	freshSec  int
	paused    bool
	lastTick  time.Time
	opNote    string
}

func newHyperPage() proto.Component {
	return &hyperPage{
		focus: 0,
		workflows: []hyperWorkflow{
			{
				name: "pr-gate", status: "active", queue: 3, gpuAvail: true, gpuPct: 64,
				tokRate:   []int{42, 55, 78, 92, 85, 110, 128, 120, 144, 136, 152, 148, 160, 155, 168, 162},
				latencyMs: []int{320, 290, 310, 280, 260, 275, 240, 250, 230, 245, 220, 235, 225, 210, 218, 205},
				runs: []string{
					"run-904  PR #418  PASS  14/14 checks  1.4s",
					"run-903  PR #422  FAIL   6/14 checks  2.1s",
					"run-902  PR #421  RUN    9/14 checks  0.9s",
					"run-901  PR #415  PASS  14/14 checks  1.2s",
				},
			},
			{
				name: "archtest-nightly", status: "active", queue: 0, gpuAvail: false, gpuPct: 0,
				tokRate:   []int{18, 22, 20, 24, 30, 28, 26, 22, 19, 21, 25, 24, 20, 18, 22, 20},
				latencyMs: []int{410, 420, 395, 405, 390, 388, 412, 400, 392, 385, 380, 390, 378, 382, 375, 370},
				runs: []string{
					"run-882  encapsulation   PASS  0 violations  0.8s",
					"run-881  proto-boundary  PASS  0 violations  0.3s",
					"run-880  surface-parity  PASS  100% match    0.5s",
				},
			},
			{
				name: "proto-visual", status: "paused", queue: 5, gpuAvail: true, gpuPct: 82,
				tokRate:   []int{80, 95, 112, 108, 124, 140, 135, 118, 102, 98, 115, 128, 142, 138, 146, 150},
				latencyMs: []int{190, 205, 198, 215, 220, 210, 195, 188, 192, 185, 180, 178, 184, 175, 172, 170},
				runs: []string{
					"run-710  create-agent-tui  PASS  6/6 kinds  0.5s",
					"run-709  tui-design-gfargo PASS  6/6 kinds  0.8s",
					"run-708  hyperskills       RUN   3/6 kinds  0.4s",
				},
			},
			{
				name: "release-sign", status: "idle", queue: 0, gpuAvail: false, gpuPct: 0,
				tokRate:   []int{0, 0, 4, 8, 12, 6, 0, 0, 0, 2, 0, 0, 0, 0, 0, 0},
				latencyMs: []int{120, 118, 125, 130, 122, 115, 112, 110, 114, 116, 110, 108, 112, 110, 109, 108},
				runs: []string{
					"run-512  v0.4.2-mac  SIGNED  Developer ID  3.2s",
					"run-511  v0.4.1-mac  SIGNED  Developer ID  3.1s",
				},
			},
		},
	}
}

func (p *hyperPage) Title() string { return "Jump-Mode Telemetry Studio" }
func (p *hyperPage) Blurb() string {
	return "Mixed-weight panels with Posting direct-jump labels (f), live sparklines, and explicit n/a vs zero."
}
func (p *hyperPage) Kind() proto.Kind { return proto.KindPage }

func (p *hyperPage) Hints() []proto.Hint {
	if p.jumpMode {
		return []proto.Hint{
			{Key: "a/b/c", Label: "jump to panel"},
			{Key: "r", Label: "trigger run"},
			{Key: "esc", Label: "cancel jump"},
		}
	}
	return []proto.Hint{
		{Key: "f", Label: "jump labels"},
		{Key: "tab", Label: "panel"},
		{Key: "j/k", Label: "select"},
		{Key: "space", Label: "pause/resume"},
		{Key: "r", Label: "run"},
	}
}

func (p *hyperPage) Handle(k keymap.Key) bool {
	if p.jumpMode {
		switch k.Name {
		case "esc":
			p.jumpMode = false
			return true
		case "a", "A":
			p.focus = 0
			p.jumpMode = false
			return true
		case "b", "B":
			p.focus = 1
			p.jumpMode = false
			return true
		case "c", "C":
			p.focus = 2
			p.jumpMode = false
			return true
		case "r", "R":
			p.triggerRun()
			p.jumpMode = false
			return true
		}
		p.jumpMode = false
		return true
	}

	switch k.Name {
	case "esc":
		if p.opNote != "" {
			p.opNote = ""
			return true
		}
		return false
	case "f", "ctrl+k":
		p.jumpMode = true
		return true
	case "tab":
		p.focus = (p.focus + 1) % 3
		return true
	case "backtab":
		p.focus = (p.focus + 2) % 3
		return true
	case "j", "down":
		if p.focus == 0 && p.wfSel < len(p.workflows)-1 {
			p.wfSel++
			p.resSel = 0
		} else if p.focus == 2 {
			wf := p.workflows[p.wfSel]
			if p.resSel < len(wf.runs)-1 {
				p.resSel++
			}
		}
		return true
	case "k", "up":
		if p.focus == 0 && p.wfSel > 0 {
			p.wfSel--
			p.resSel = 0
		} else if p.focus == 2 && p.resSel > 0 {
			p.resSel--
		}
		return true
	case "space":
		p.paused = !p.paused
		return true
	case "r", "enter":
		p.triggerRun()
		return true
	}
	return false
}

func (p *hyperPage) triggerRun() {
	wf := &p.workflows[p.wfSel]
	entry := fmt.Sprintf("run-%d  %s  QUEUED  manual trigger", 905+len(wf.runs), wf.name)
	wf.runs = append([]string{entry}, wf.runs...)
	wf.queue++
	p.freshSec = 0
	p.opNote = "Queued " + wf.name + " (idempotent request)"
}

func (p *hyperPage) Tick(now time.Time) bool {
	if !p.lastTick.IsZero() && now.Sub(p.lastTick) < 350*time.Millisecond {
		return false
	}
	p.lastTick = now
	if p.paused {
		p.freshSec++
		return true
	}
	p.freshSec = 0
	for i := range p.workflows {
		wf := &p.workflows[i]
		if wf.status == "active" && len(wf.tokRate) > 0 {
			last := wf.tokRate[len(wf.tokRate)-1]
			next := clamp(last+((len(wf.runs)+p.wfSel+i)%3-1)*9+4, 15, 190)
			if next > 175 {
				next = 110
			}
			wf.tokRate = append(wf.tokRate[1:], next)
		}
	}
	return true
}

func (p *hyperPage) Draw(s *render.Screen, r render.Rect, pal render.Palette, live bool) {
	c := newCanvas(s, r, pal, live)
	c.fill(pal.Bg)
	if c.w() < 18 || c.h() < 6 {
		c.trunc(0, 0, c.w(), "Telemetry Studio", pal.Text, pal.Bg, vt.AttrBold)
		return
	}

	// Top bar: freshness + jump hint
	c.trunc(1, 0, c.w()-24, "SilkCircuit Telemetry Studio", pal.Text, pal.Bg, vt.AttrBold)
	fresh := "fresh: live"
	freshCol := pal.Emerald
	if p.paused {
		fresh = fmt.Sprintf("stale: %ds (paused)", p.freshSec)
		freshCol = pal.Amber
	}
	c.rightText(0, 1, fresh, freshCol, pal.Bg, vt.AttrBold)

	bodyH := max(3, c.h()-2)
	bodyC := c.sub(0, 1, c.w(), bodyH)

	if bodyC.w() >= 76 && bodyC.h() >= 12 {
		sideW := clamp(bodyC.w()*28/100, 22, 32)
		mainW := bodyC.w() - sideW
		topH := max(7, bodyC.h()*54/100)
		botH := max(4, bodyC.h()-topH)

		p.drawSidebar(bodyC.sub(0, 0, sideW, bodyC.h()), p.focus == 0)
		p.drawTelemetry(bodyC.sub(sideW, 0, mainW, topH), p.focus == 1)
		p.drawResults(bodyC.sub(sideW, topH, mainW, botH), p.focus == 2)
	} else {
		// Narrow responsive fallback: focused panel only
		switch p.focus {
		case 0:
			p.drawSidebar(bodyC, true)
		case 1:
			p.drawTelemetry(bodyC, true)
		default:
			p.drawResults(bodyC, true)
		}
	}

	c.drawHintRow(c.h()-1, p.Hints(), pal.Surface)
}

func (p *hyperPage) drawJumpTag(c canvas, tag string) {
	if !p.jumpMode {
		return
	}
	pal := c.palette()
	c.badge(max(1, c.w()-6), 1, 5, tag, pal.Bg, pal.Amber, true)
}

func (p *hyperPage) drawSidebar(c canvas, focused bool) {
	pal := c.palette()
	if focused {
		c.mixedHeaderBox(0, 0, c.w(), c.h(), "Workflows", c.focusBorder(), pal.Border, pal.Bg)
	} else {
		c.sharpBox(0, 0, c.w(), c.h(), pal.Border, pal.Bg, true)
		c.trunc(2, 0, c.w()-4, " Workflows ", pal.TextDim, pal.Bg, 0)
	}
	p.drawJumpTag(c, "A")

	startY := 1
	if focused && c.h() >= 4 {
		startY = 3
	}
	inner := c.sub(1, startY, max(0, c.w()-2), max(0, c.h()-startY-1))
	for i, wf := range p.workflows {
		if i >= inner.h() {
			break
		}
		sel := i == p.wfSel
		bg := pal.Bg
		if sel && focused {
			bg = c.focusBG()
		} else if sel {
			bg = pal.SurfaceHi
		}
		inner.fillRect(0, i, inner.w(), 1, ' ', pal.Text, bg, 0)
		dot, dotCol := '○', pal.Muted
		switch wf.status {
		case "active":
			dot, dotCol = '●', pal.Emerald
		case "paused":
			dot, dotCol = '◆', pal.Amber
		}
		inner.cell(1, i, dot, dotCol, bg, vt.AttrBold)
		inner.trunc(3, i, max(1, inner.w()-4), wf.name, pal.Text, bg, 0)
	}
}

func (p *hyperPage) drawTelemetry(c canvas, focused bool) {
	pal := c.palette()
	wf := p.workflows[p.wfSel]
	title := "Telemetry · " + wf.name
	if focused {
		c.mixedHeaderBox(0, 0, c.w(), c.h(), title, c.focusBorder(), pal.Border, pal.Bg)
	} else {
		c.sharpBox(0, 0, c.w(), c.h(), pal.Border, pal.Bg, true)
		c.trunc(2, 0, c.w()-4, " "+title+" ", pal.TextDim, pal.Bg, 0)
	}
	p.drawJumpTag(c, "B")

	startY := 1
	if focused && c.h() >= 4 {
		startY = 3
	}
	inner := c.sub(2, startY, max(0, c.w()-4), max(0, c.h()-startY-1))
	if inner.h() < 2 || inner.w() < 12 {
		return
	}

	y := 0
	// Token rate vertical sparkline
	curTok := wf.tokRate[len(wf.tokRate)-1]
	inner.trunc(0, y, 14, "Tok/s", pal.TextDim, pal.Bg, vt.AttrBold)
	sparkW := clamp(inner.w()-26, 6, 28)
	inner.drawSparkline(14, y, sparkW, wf.tokRate, 180, pal.Cyan, pal.Bg)
	inner.trunc(15+sparkW, y, 12, fmt.Sprintf("%3d tok/s", curTok), pal.Text, pal.Bg, vt.AttrBold)
	y++

	// Latency braille sparkline
	if y < inner.h() {
		curLat := wf.latencyMs[len(wf.latencyMs)-1]
		inner.trunc(0, y, 14, "Latency", pal.TextDim, pal.Bg, vt.AttrBold)
		inner.drawBrailleSpark(14, y, sparkW, wf.latencyMs, 450, pal.Violet, pal.Bg)
		inner.trunc(15+sparkW, y, 12, fmt.Sprintf("%3d ms", curLat), pal.Text, pal.Bg, 0)
		y += 2
	}

	// Explicit unavailable vs zero (Hyperskills core invariant!)
	if y < inner.h() {
		inner.trunc(0, y, 14, "Queue depth", pal.TextDim, pal.Bg, 0)
		qText := fmt.Sprintf("%d pending", wf.queue)
		qCol := pal.Text
		if wf.queue == 0 {
			qText = "0 (drained)"
			qCol = pal.Emerald
		}
		inner.trunc(14, y, inner.w()-14, qText, qCol, pal.Bg, vt.AttrBold)
		y++
	}
	if y < inner.h() {
		inner.trunc(0, y, 14, "GPU Worker", pal.TextDim, pal.Bg, 0)
		if !wf.gpuAvail {
			inner.trunc(14, y, inner.w()-14, "n/a (remote harness — unavailable ≠ 0)", pal.Muted, pal.Bg, vt.AttrItalic)
		} else {
			railW := clamp(inner.w()-24, 6, 22)
			drawThinRail(inner, 14, y, railW, float64(wf.gpuPct)/100.0, pal.Amber, pal.Border, pal.Bg)
			inner.trunc(15+railW, y, 8, fmt.Sprintf("%2d%%", wf.gpuPct), pal.Amber, pal.Bg, vt.AttrBold)
		}
	}
}

func (p *hyperPage) drawResults(c canvas, focused bool) {
	pal := c.palette()
	wf := p.workflows[p.wfSel]
	title := fmt.Sprintf("Recent Runs (%d)", len(wf.runs))
	if focused {
		c.mixedHeaderBox(0, 0, c.w(), c.h(), title, c.focusBorder(), pal.Border, pal.Bg)
	} else {
		c.sharpBox(0, 0, c.w(), c.h(), pal.Border, pal.Bg, true)
		c.trunc(2, 0, c.w()-4, " "+title+" ", pal.TextDim, pal.Bg, 0)
	}
	p.drawJumpTag(c, "C")

	startY := 1
	if focused && c.h() >= 4 {
		startY = 3
	}
	inner := c.sub(1, startY, max(0, c.w()-2), max(0, c.h()-startY-1))
	y := 0
	if p.opNote != "" && y < inner.h() {
		inner.trunc(1, y, inner.w()-2, "✓ "+p.opNote, pal.Emerald, pal.Bg, vt.AttrBold)
		y++
	}
	for i, line := range wf.runs {
		if y >= inner.h() {
			break
		}
		sel := i == p.resSel
		bg := pal.Bg
		if i%2 == 1 {
			bg = pal.Surface
		}
		if sel && focused {
			bg = c.focusBG()
		}
		inner.fillRect(0, y, inner.w(), 1, ' ', pal.Text, bg, 0)
		inner.trunc(1, y, inner.w()-2, line, pal.Text, bg, 0)
		y++
	}
}

func drawThinRail(c canvas, x, y, w int, ratio float64, fillFG, emptyFG, bg vt.Color) {
	if w <= 0 {
		return
	}
	filled := clamp(int(ratio*float64(w)+0.5), 0, w)
	for i := range w {
		switch {
		case i < filled-1:
			c.cell(x+i, y, '━', fillFG, bg, 0)
		case i == filled-1 && filled > 0:
			c.cell(x+i, y, '╸', fillFG, bg, 0)
		default:
			c.cell(x+i, y, '─', emptyFG, bg, 0)
		}
	}
}
