package neon

import (
	"fmt"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type gfWorkerProg struct {
	name  string
	ratio float64
	state string // RUN, DONE, FAIL
}

type gfargoFeedback struct {
	workers       []gfWorkerProg
	logs          []string
	following     bool
	scroll        int
	unreadNew     int
	wrapLogs      bool
	ascii         bool
	reducedMotion bool
	stateMode     int // 0=live, 1=loading, 2=partial, 3=stale, 4=error, 5=empty
	tick          int
	lastTick      time.Time
}

func newGfargoFeedback() proto.Component {
	return &gfargoFeedback{
		following: true,
		workers: []gfWorkerProg{
			{name: "pkg/mux", ratio: 1.0, state: "DONE"},
			{name: "pkg/render", ratio: 0.68, state: "RUN"},
			{name: "pkg/proto", ratio: 0.41, state: "RUN"},
			{name: "pkg/archtest", ratio: 0.15, state: "RUN"},
		},
		logs: []string{
			"04:08:01  [mux]      PASS TestResizeConcurrentSnapshot (0.41s)",
			"04:08:02  [render]   checking wide-rune right-edge clipping",
			"04:08:03  [proto]    running 300-key stream conformance",
			"04:08:04  [archtest] scanning cross-receiver field boundaries",
		},
	}
}

func (f *gfargoFeedback) Title() string { return "Multi-Progress, Follow Log & States" }
func (f *gfargoFeedback) Blurb() string {
	return "Sub-cell progress bars, follow/paused log viewer, reduced-motion & ASCII modes, and all canonical states."
}
func (f *gfargoFeedback) Kind() proto.Kind { return proto.KindFeedback }

func (f *gfargoFeedback) Hints() []proto.Hint {
	follow := "follow"
	if f.following {
		follow = "FOLLOWING"
	}
	return []proto.Hint{
		{Key: "k/j", Label: "scroll log"},
		{Key: "F/G", Label: follow},
		{Key: "s", Label: "state:" + f.stateName()},
		{Key: "a", Label: "ascii"},
		{Key: "m", Label: "motion"},
		{Key: "w", Label: "wrap"},
	}
}

func (f *gfargoFeedback) stateName() string {
	switch f.stateMode {
	case 1:
		return "loading"
	case 2:
		return "partial"
	case 3:
		return "stale"
	case 4:
		return "error"
	case 5:
		return "empty"
	default:
		return "live"
	}
}

func (f *gfargoFeedback) Handle(k keymap.Key) bool {
	switch k.Name {
	case "esc":
		if f.stateMode != 0 {
			f.stateMode = 0
			return true
		}
		return false
	case "k", "up":
		if f.following {
			f.following = false
			f.scroll = max(0, len(f.logs)-5)
		} else if f.scroll > 0 {
			f.scroll--
		}
		return true
	case "j", "down":
		if !f.following {
			f.scroll++
			if f.scroll >= max(0, len(f.logs)-4) {
				f.following = true
				f.unreadNew = 0
			}
		}
		return true
	case "F", "G", "end":
		f.following = true
		f.unreadNew = 0
		return true
	case "s":
		f.stateMode = (f.stateMode + 1) % 6
		return true
	case "a":
		f.ascii = !f.ascii
		return true
	case "m":
		f.reducedMotion = !f.reducedMotion
		return true
	case "w":
		f.wrapLogs = !f.wrapLogs
		return true
	case "r":
		f.stateMode = 0
		return true
	}
	return false
}

func (f *gfargoFeedback) Tick(now time.Time) bool {
	if f.stateMode == 4 || f.stateMode == 5 {
		return false
	}
	if !f.lastTick.IsZero() && now.Sub(f.lastTick) < 240*time.Millisecond {
		return false
	}
	f.lastTick = now
	f.tick++

	if f.stateMode == 0 || f.stateMode == 2 {
		for i := range f.workers {
			if f.workers[i].state == "RUN" {
				f.workers[i].ratio += 0.03
				if f.workers[i].ratio >= 1.0 {
					f.workers[i].ratio = 0.08
				}
			}
		}
		if f.tick%4 == 0 {
			line := fmt.Sprintf("04:08:%02d  [proto]    verified frame #%d at 80x24 and 60x18", 5+(f.tick%54), f.tick)
			f.logs = append(f.logs, line)
			if len(f.logs) > 80 {
				f.logs = f.logs[len(f.logs)-80:]
			}
			if !f.following {
				f.unreadNew++
			}
		}
	}
	return true
}

func (f *gfargoFeedback) Draw(s *render.Screen, r render.Rect, pal render.Palette, live bool) {
	c := newCanvas(s, r, pal, live)
	c.fill(pal.Bg)
	if c.w() < 16 || c.h() < 5 {
		c.trunc(0, 0, c.w(), "Feedback", pal.Text, pal.Bg, vt.AttrBold)
		return
	}

	// Header with canonical state badge
	if live {
		c.cell(0, 0, '▎', c.focusFG(), pal.Bg, vt.AttrBold)
	}
	c.trunc(2, 0, c.w()-24, "Pipeline Checks · "+f.stateName(), pal.Text, pal.Bg, vt.AttrBold)

	switch f.stateMode {
	case 1:
		spin := "Working..."
		if !f.reducedMotion {
			frames := []rune{'⠋', '⠙', '⠹', '⠸', '⠼', '⠴', '⠦', '⠧', '⠇', '⠏'}
			spin = fmt.Sprintf("%c loading %ds", frames[f.tick%len(frames)], 1+f.tick/4)
		}
		c.rightText(0, 1, spin, pal.Cyan, pal.Bg, vt.AttrBold)
	case 2:
		c.rightText(0, 1, "! 3 of 4 workers", pal.Amber, pal.Bg, vt.AttrBold)
	case 3:
		c.rightText(0, 1, "STALE 2m · r retry", pal.Amber, pal.Bg, vt.AttrBold)
	case 4:
		c.rightText(0, 1, "✗ ERROR", pal.Rose, pal.Bg, vt.AttrBold)
	case 5:
		c.rightText(0, 1, "EMPTY", pal.Muted, pal.Bg, vt.AttrBold)
	default:
		tag := "LIVE"
		if f.reducedMotion {
			tag = "REDUCED-MOTION"
		}
		c.rightText(0, 1, tag, pal.Emerald, pal.Bg, vt.AttrBold)
	}

	rule := '─'
	if f.ascii {
		rule = '-'
	}
	c.hline(1, 1, c.w()-2, rule, pal.Border, pal.Bg)

	if f.stateMode == 4 {
		c.trunc(2, 3, c.w()-4, "✗ Cannot connect to bright daemon (socket closed)", pal.Rose, pal.Bg, vt.AttrBold)
		c.trunc(2, 4, c.w()-4, "Press r to retry or Esc to return to live view.", pal.TextDim, pal.Bg, 0)
		drawGfargoFooter(c, c.h()-1, f.Hints(), f.ascii)
		return
	}
	if f.stateMode == 5 {
		c.trunc(2, 3, c.w()-4, "No pipeline runs in current filter.", pal.Text, pal.Bg, vt.AttrBold)
		c.trunc(2, 4, c.w()-4, "Press s to switch state or Esc to resume live stream.", pal.TextDim, pal.Bg, 0)
		drawGfargoFooter(c, c.h()-1, f.Hints(), f.ascii)
		return
	}

	dim := vt.Attr(0)
	if f.stateMode == 3 {
		dim = vt.AttrDim
	}

	// Multi-progress section
	y := 2
	barW := clamp(c.w()-30, 6, 36)
	for i, wk := range f.workers {
		if y >= c.h()-4 {
			break
		}
		if f.stateMode == 2 && i == 3 {
			c.trunc(2, y, 14, wk.name, pal.Amber, pal.Bg, vt.AttrBold)
			c.trunc(17, y, c.w()-19, "! worker unreachable (r retry)", pal.Amber, pal.Bg, 0)
			y++
			continue
		}
		c.trunc(2, y, 14, wk.name, pal.Text, pal.Bg, dim)
		col := pal.Cyan
		suffix := fmt.Sprintf("%3.0f%%", wk.ratio*100)
		if wk.state == "DONE" {
			col = pal.Emerald
			suffix = "100% ✓"
			if f.ascii {
				suffix = "100% OK"
			}
		}
		c.drawSubCellBar(17, y, barW, wk.ratio, f.ascii, col, pal.Border, pal.Bg)
		c.trunc(18+barW, y, 10, suffix, col, pal.Bg, vt.AttrBold|dim)
		y++
	}

	// Log follow-mode section
	y++
	if y < c.h()-2 {
		c.trunc(2, y, 22, "STREAM LOG", pal.TextDim, pal.Bg, vt.AttrBold)
		if f.following {
			c.rightText(y, 2, "FOLLOWING", pal.Emerald, pal.Bg, vt.AttrBold)
		} else {
			badge := fmt.Sprintf("PAUSED  ▾ %d new (G to follow)", f.unreadNew)
			if f.ascii {
				badge = fmt.Sprintf("PAUSED  v %d new (G to follow)", f.unreadNew)
			}
			c.rightText(y, 2, badge, pal.Amber, pal.Bg, vt.AttrBold)
		}
		y++
	}

	avail := max(0, c.h()-1-y)
	start := max(0, len(f.logs)-avail)
	if !f.following {
		start = clamp(f.scroll, 0, max(0, len(f.logs)-avail))
	}
	for i := start; i < len(f.logs) && y < c.h()-1; i++ {
		if f.wrapLogs && c.w() > 8 {
			for _, wl := range wrapLines(f.logs[i], c.w()-4) {
				if y >= c.h()-1 {
					break
				}
				c.trunc(2, y, c.w()-4, wl, pal.TextDim, pal.Bg, dim)
				y++
			}
		} else {
			c.trunc(2, y, c.w()-4, f.logs[i], pal.TextDim, pal.Bg, dim)
			y++
		}
	}

	drawGfargoFooter(c, c.h()-1, f.Hints(), f.ascii)
}
