package neon

import (
	"fmt"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type ofamLiveLane struct {
	title   string
	harness string
	state   string // done, running, review
	ratio   float64
	series  []int
}

type ofamSignal struct {
	ts   string
	kind string // lane, pr, ask
	text string
}

type ofamFeedback struct {
	stageIdx   int // 0..3 in DAG
	lanes      []ofamLiveLane
	sel        int
	signals    []ofamSignal
	filterMode int // 0=all, 1=lanes, 2=signals
	paused     bool
	tick       int
	lastTick   time.Time
}

func newOfamFeedback() proto.Component {
	return &ofamFeedback{
		stageIdx: 2,
		lanes: []ofamLiveLane{
			{title: "Split Resize Lock", harness: "claude-opus", state: "done", ratio: 1.0, series: []int{40, 60, 80, 95, 100, 100, 100, 100}},
			{title: "Concurrent Race Suite", harness: "codex-sol", state: "done", ratio: 1.0, series: []int{20, 45, 70, 90, 100, 100, 100, 100}},
			{title: "Neon Pre-PR Review", harness: "gemini-neon", state: "running", ratio: 0.64, series: []int{28, 36, 48, 54, 62, 70, 68, 76}},
			{title: "Docs & Release Note", harness: "claude-fable", state: "review", ratio: 0.85, series: []int{30, 40, 55, 65, 72, 80, 84, 86}},
		},
		signals: []ofamSignal{
			{ts: "04:08:11", kind: "lane", text: "Split Resize Lock marked done (0 race warnings)"},
			{ts: "04:08:13", kind: "pr", text: "PR Split mux snapshot outside lock: 14/14 checks green"},
			{ts: "04:08:16", kind: "ask", text: "Owner answered question: Non-blocking snapshot copy -> Approved"},
			{ts: "04:08:18", kind: "lane", text: "Neon Pre-PR Review auditing diff boundaries"},
		},
	}
}

func (f *ofamFeedback) Title() string { return "Live DAG & Lane Dot Telemetry" }
func (f *ofamFeedback) Blurb() string {
	return "Relation-driven ASCII DAG ribbon, flat lane-dot progress rows with sparklines, and connected signals."
}
func (f *ofamFeedback) Kind() proto.Kind { return proto.KindFeedback }

func (f *ofamFeedback) Hints() []proto.Hint {
	state := "pause"
	if f.paused {
		state = "resume"
	}
	return []proto.Hint{
		{Key: "j/k", Label: "lane"},
		{Key: ".", Label: "advance stage"},
		{Key: "space", Label: state},
		{Key: "f", Label: "signals:" + f.filterName()},
	}
}

func (f *ofamFeedback) filterName() string {
	switch f.filterMode {
	case 1:
		return "lanes"
	case 2:
		return "pr+ask"
	default:
		return "all"
	}
}

func (f *ofamFeedback) Handle(k keymap.Key) bool {
	switch k.Name {
	case "esc":
		if f.filterMode != 0 {
			f.filterMode = 0
			return true
		}
		return false
	case "j", "down":
		if f.sel < len(f.lanes)-1 {
			f.sel++
		}
		return true
	case "k", "up":
		if f.sel > 0 {
			f.sel--
		}
		return true
	case ".", "enter":
		f.stageIdx = (f.stageIdx + 1) % 4
		stages := []string{"Plan", "Implement", "Neon Review", "Release"}
		f.signals = append(f.signals, ofamSignal{
			ts: "04:08:22", kind: "lane", text: "Pipeline advanced to stage: " + stages[f.stageIdx],
		})
		return true
	case "space":
		f.paused = !f.paused
		return true
	case "f":
		f.filterMode = (f.filterMode + 1) % 3
		return true
	}
	return false
}

func (f *ofamFeedback) Tick(now time.Time) bool {
	if f.paused {
		return false
	}
	if !f.lastTick.IsZero() && now.Sub(f.lastTick) < 260*time.Millisecond {
		return false
	}
	f.lastTick = now
	f.tick++
	for i := range f.lanes {
		if f.lanes[i].state == "running" {
			f.lanes[i].ratio += 0.03
			if f.lanes[i].ratio > 0.99 {
				f.lanes[i].ratio = 0.25
			}
			v := int(f.lanes[i].ratio*90) + 10
			f.lanes[i].series = append(f.lanes[i].series[1:], v)
		}
	}
	return true
}

func (f *ofamFeedback) filteredSignals() []ofamSignal {
	var out []ofamSignal
	for _, s := range f.signals {
		switch f.filterMode {
		case 1:
			if s.kind == "lane" {
				out = append(out, s)
			}
		case 2:
			if s.kind != "lane" {
				out = append(out, s)
			}
		default:
			out = append(out, s)
		}
	}
	return out
}

func (f *ofamFeedback) Draw(s *render.Screen, r render.Rect, pal render.Palette, live bool) {
	c := newCanvas(s, r, pal, live)
	c.fill(pal.Bg)
	if c.w() < 18 || c.h() < 6 {
		c.trunc(0, 0, c.w(), "DAG Telemetry", pal.Text, pal.Bg, vt.AttrBold)
		return
	}

	// Band 1: Hero + live pulse
	c.trunc(2, 0, c.w()-22, "◈ PR Gate & Neon Review Pipeline", pal.Text, pal.Bg, vt.AttrBold)
	if f.paused {
		c.rightText(0, 2, "PAUSED", pal.Amber, pal.Bg, vt.AttrBold)
	} else {
		frames := []rune{'⠋', '⠙', '⠹', '⠸', '⠼', '⠴', '⠦', '⠧', '⠇', '⠏'}
		c.rightText(0, 2, fmt.Sprintf("%c LIVE", frames[f.tick%len(frames)]), pal.Emerald, pal.Bg, vt.AttrBold)
	}

	// Band 2: Relation-driven ASCII DAG
	y := 2
	stages := []string{"Plan", "Implement", "Neon Review", "Release"}
	sx := 2
	for i, st := range stages {
		if sx >= c.w()-2 {
			break
		}
		if i > 0 {
			sx = c.text(sx, y, c.w()-sx, " ──▶ ", pal.Border, pal.Bg, 0)
		}
		dot, fg, bg, attr := "○ ", pal.Muted, pal.Bg, vt.Attr(0)
		if i < f.stageIdx {
			dot, fg = "● ", pal.Emerald
		} else if i == f.stageIdx {
			dot, fg, bg, attr = "◉ ", pal.Cyan, pal.SurfaceHi, vt.AttrBold
		}
		sx = c.text(sx, y, c.w()-sx, " "+dot+st+" ", fg, bg, attr)
	}
	y += 2

	// Band 3: Flat lane rows with 2-char dots + sub-cell bars + sparklines
	if y < c.h()-2 {
		c.trunc(2, y, c.w()-4, "ACTIVE LANES", pal.Muted, pal.Bg, vt.AttrBold)
		y++
	}
	barW := clamp(c.w()-54, 6, 20)
	for i, ln := range f.lanes {
		if y >= c.h()-2 {
			break
		}
		sel := i == f.sel
		bg := pal.Bg
		if sel {
			bg = c.focusBG()
		}
		c.fillRect(1, y, c.w()-2, 1, ' ', pal.Text, bg, 0)
		if sel {
			c.cell(1, y, '▎', c.focusFG(), bg, vt.AttrBold)
		}
		dot, dCol := ofamDotGlyph(pal, ln.state)
		c.text(3, y, 2, dot, dCol, bg, vt.AttrBold)
		nameW := min(24, max(10, c.w()-36))
		c.trunc(5, y, nameW, ln.title, pal.Text, bg, vt.AttrBold)
		if c.w() >= 60 {
			c.trunc(6+nameW, y, 12, ln.harness, pal.TextDim, bg, 0)
			c.drawSubCellBar(19+nameW, y, barW, ln.ratio, false, dCol, pal.Border, bg)
			c.trunc(20+nameW+barW, y, 5, fmt.Sprintf("%3.0f%%", ln.ratio*100), dCol, bg, vt.AttrBold)
			if c.w() >= 86 {
				c.drawSparkline(26+nameW+barW, y, 8, ln.series, 100, pal.Cyan, bg)
			}
		}
		y++
	}

	// Band 4: Connected Signals
	y++
	if y < c.h()-1 {
		c.trunc(2, y, c.w()-4, "CONNECTED SIGNALS  ["+f.filterName()+"]", pal.Muted, pal.Bg, vt.AttrBold)
		y++
	}
	sigs := f.filteredSignals()
	avail := max(0, c.h()-1-y)
	start := max(0, len(sigs)-avail)
	for i := start; i < len(sigs) && y < c.h()-1; i++ {
		sg := sigs[i]
		kCol := pal.Cyan
		if sg.kind == "pr" {
			kCol = pal.Pink
		} else if sg.kind == "ask" {
			kCol = pal.Amber
		}
		c.trunc(2, y, 8, sg.ts, pal.Muted, pal.Bg, 0)
		c.trunc(11, y, 5, sg.kind, kCol, pal.Bg, vt.AttrBold)
		c.trunc(17, y, max(1, c.w()-19), sg.text, pal.Text, pal.Bg, 0)
		y++
	}

	c.drawHintRow(c.h()-1, f.Hints(), pal.Surface)
}
