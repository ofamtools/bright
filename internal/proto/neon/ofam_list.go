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

type ofamQueueCard struct {
	band    string
	title   string
	status  string
	prState string
	pane    string
	lanes   []ofamLaneDot
}

type ofamList struct {
	items      []ofamQueueCard
	sel        int
	dotIdx     int // highlighted 2-char lane dot on the focused card (-1 = whole card)
	compact    bool
	filtering  bool
	filterBuf  *textedit.Buffer
	statusNote string
}

func newOfamList() proto.Component {
	return &ofamList{
		dotIdx:    -1,
		filterBuf: textedit.New(""),
		items: []ofamQueueCard{
			{
				band: "NOW · FAST TRACK", title: "Fix Terminal Resize Deadlock", status: "active",
				prState: "PR passing", pane: "Claude Opus",
				lanes: []ofamLaneDot{
					{title: "Split Resize Lock", harness: "claude-opus", state: "done"},
					{title: "Race Test Suite", harness: "codex-sol", state: "done"},
					{title: "Neon Review Gate", harness: "gemini-neon", state: "running"},
				},
			},
			{
				band: "NOW · FAST TRACK", title: "Bounded Inline Fuzzy Picker", status: "review",
				prState: "9/14 checks", pane: "Codex Sol",
				lanes: []ofamLaneDot{
					{title: "Height Clamping", harness: "codex-sol", state: "done"},
					{title: "TTY Receipt Cleanup", harness: "claude-fable", state: "running"},
				},
			},
			{
				band: "UP NEXT · REFINEMENT", title: "Zellij-Safe Keybinding Matrix", status: "open",
				prState: "draft", pane: "Claude Fable",
				lanes: []ofamLaneDot{
					{title: "Audit Reserved Keys", harness: "claude-fable", state: "done"},
					{title: "Write Matrix Spec", harness: "claude-fable", state: "blocked"},
				},
			},
			{
				band: "UP NEXT · REFINEMENT", title: "Universal Property Presenter Parity", status: "active",
				prState: "14/14 passing", pane: "Gemini Neon",
				lanes: []ofamLaneDot{
					{title: "Bool Badge Toggle", harness: "gemini-neon", state: "done"},
					{title: "Fuzzy Ref Picker", harness: "gemini-neon", state: "review"},
				},
			},
			{
				band: "PARKED", title: "Legacy Theme Import Helper", status: "done",
				prState: "merged", pane: "Codex Astra",
				lanes: []ofamLaneDot{
					{title: "Map Token Aliases", harness: "codex-astra", state: "done"},
				},
			},
		},
	}
}

func (l *ofamList) Title() string { return "Flat Card & 2-Char Dot Queue" }
func (l *ofamList) Blurb() string {
	return "Grouped queue bands with card-to-card flat focus, inspectable 2-char lane dots, and zero raw IDs."
}
func (l *ofamList) Kind() proto.Kind { return proto.KindList }

func (l *ofamList) Hints() []proto.Hint {
	if l.filtering {
		return []proto.Hint{
			{Key: "type", Label: "filter by title"},
			{Key: "enter", Label: "apply"},
			{Key: "esc", Label: "clear"},
		}
	}
	return []proto.Hint{
		{Key: "j/k", Label: "card"},
		{Key: "h/l", Label: "inspect lane dot"},
		{Key: "s", Label: "cycle status"},
		{Key: "/", Label: "filter"},
		{Key: "v", Label: "density"},
	}
}

func (l *ofamList) visibleIndices() []int {
	q := strings.ToLower(strings.TrimSpace(l.filterBuf.String()))
	var out []int
	for i, it := range l.items {
		if q == "" || strings.Contains(strings.ToLower(it.band+" "+it.title+" "+it.status+" "+it.pane), q) {
			out = append(out, i)
		}
	}
	return out
}

func (l *ofamList) Handle(k keymap.Key) bool {
	if l.filtering {
		switch k.Name {
		case "esc":
			l.filtering = false
			l.filterBuf.Clear()
			l.sel = 0
			l.dotIdx = -1
			return true
		case "enter":
			l.filtering = false
			return true
		default:
			if l.filterBuf.HandleReadline(k) {
				l.sel = 0
				l.dotIdx = -1
				return true
			}
			return false
		}
	}

	vis := l.visibleIndices()
	switch k.Name {
	case "esc":
		if l.dotIdx >= 0 {
			l.dotIdx = -1
			return true
		}
		if l.filterBuf.Len() > 0 {
			l.filterBuf.Clear()
			l.sel = 0
			return true
		}
		if l.statusNote != "" {
			l.statusNote = ""
			return true
		}
		return false
	case "/":
		l.filtering = true
		return true
	case "j", "down":
		if len(vis) > 0 && l.sel < len(vis)-1 {
			l.sel++
			l.dotIdx = -1
		}
		return true
	case "k", "up":
		if l.sel > 0 {
			l.sel--
			l.dotIdx = -1
		}
		return true
	case "l", "right":
		if l.sel >= 0 && l.sel < len(vis) {
			lanes := l.items[vis[l.sel]].lanes
			if len(lanes) > 0 {
				l.dotIdx = (l.dotIdx + 1) % len(lanes)
			}
		}
		return true
	case "h", "left":
		if l.dotIdx >= 0 {
			l.dotIdx--
		}
		return true
	case "s", "enter", "space":
		if l.sel >= 0 && l.sel < len(vis) {
			it := &l.items[vis[l.sel]]
			if l.dotIdx >= 0 && l.dotIdx < len(it.lanes) {
				ln := &it.lanes[l.dotIdx]
				switch ln.state {
				case "running":
					ln.state = "review"
				case "review":
					ln.state = "done"
				case "done":
					ln.state = "running"
				default:
					ln.state = "running"
				}
				l.statusNote = "Lane " + ln.title + " -> " + ln.state
			} else {
				switch it.status {
				case "open":
					it.status = "active"
				case "active":
					it.status = "review"
				case "review":
					it.status = "done"
				default:
					it.status = "open"
				}
				l.statusNote = it.title + " -> " + it.status
			}
		}
		return true
	case "v":
		l.compact = !l.compact
		return true
	}
	return false
}

func (l *ofamList) Tick(time.Time) bool { return false }

func (l *ofamList) Draw(s *render.Screen, r render.Rect, pal render.Palette, live bool) {
	c := newCanvas(s, r, pal, live)
	c.fill(pal.Bg)
	if c.w() < 18 || c.h() < 5 {
		c.trunc(0, 0, c.w(), "Work Queue", pal.Text, pal.Bg, vt.AttrBold)
		return
	}

	vis := l.visibleIndices()
	c.trunc(2, 0, c.w()-22, "Unified Work Queue", pal.Text, pal.Bg, vt.AttrBold)
	mode := "spacious"
	if l.compact {
		mode = "outline"
	}
	c.rightText(0, 2, fmt.Sprintf("%d items · %s", len(vis), mode), pal.TextDim, pal.Bg, 0)

	y := 1
	if l.filtering || l.filterBuf.Len() > 0 {
		fbg := pal.Surface
		if l.filtering {
			fbg = c.focusBG()
		}
		c.fillRect(2, y, c.w()-4, 1, ' ', pal.Text, fbg, 0)
		c.text(2, y, 2, "/", c.focusFG(), fbg, vt.AttrBold)
		drawInputField(c, 4, y, max(1, c.w()-6), l.filterBuf, "fuzzy filter by human title…", l.filtering, fbg)
		y++
	}
	y++

	// Bottom context strip for 2-char dot value object or status note
	stripH := 1
	if c.h() >= 9 {
		stripH = 2
	}
	maxY := c.h() - stripH

	if len(vis) == 0 {
		c.trunc(2, y+1, c.w()-4, fmt.Sprintf("No work items match %q. Press Esc to clear.", l.filterBuf.String()), pal.Muted, pal.Bg, vt.AttrItalic)
	} else {
		l.sel = clamp(l.sel, 0, len(vis)-1)
		lastBand := ""
		for i, realIdx := range vis {
			if y >= maxY {
				break
			}
			it := l.items[realIdx]
			if it.band != lastBand {
				if lastBand != "" && !l.compact && y < maxY {
					y++
				}
				if y < maxY {
					c.trunc(2, y, c.w()-4, it.band, pal.Muted, pal.Bg, vt.AttrBold)
					y++
				}
				lastBand = it.band
			}
			if y >= maxY {
				break
			}

			sel := i == l.sel && !l.filtering
			bg := pal.Bg
			if sel {
				bg = c.focusBG()
			}
			cardH := 2
			if l.compact || c.h() < 14 {
				cardH = 1
			}
			drawH := min(cardH, maxY-y)
			c.fillRect(1, y, c.w()-2, drawH, ' ', pal.Text, bg, 0)
			if sel {
				for row := 0; row < drawH; row++ {
					c.cell(1, y+row, '▎', c.focusFG(), bg, vt.AttrBold)
				}
			}
			stCol := pal.SemanticColor(it.status)
			c.cell(3, y, '●', stCol, bg, vt.AttrBold)
			c.trunc(5, y, max(10, c.w()-26), it.title, pal.Text, bg, vt.AttrBold)
			c.rightText(y, 2, it.status, stCol, bg, vt.AttrBold)
			y++

			if cardH == 2 && y < maxY {
				x := 5
				for di, ln := range it.lanes {
					dot, dCol := ofamDotGlyph(pal, ln.state)
					dotBG := bg
					if sel && di == l.dotIdx {
						dotBG = pal.SurfaceHi
						dCol = c.focusFG()
					}
					x = c.text(x, y, c.w()-x, dot+" ", dCol, dotBG, vt.AttrBold)
				}
				x = c.text(x, y, c.w()-x, " ", pal.Muted, bg, 0)
				c.trunc(x, y, max(1, c.w()-x-2), it.pane+" · "+it.prState, pal.TextDim, bg, 0)
				y++
			}
		}
	}

	// Context strip revealing the full value object behind the 2-char dot!
	if stripH == 2 {
		msg := l.statusNote
		col := pal.Emerald
		if msg == "" && len(vis) > 0 {
			it := l.items[vis[l.sel]]
			if l.dotIdx >= 0 && l.dotIdx < len(it.lanes) {
				ln := it.lanes[l.dotIdx]
				msg = fmt.Sprintf("2-char dot value object: %s · harness %s · state %s (s to advance)", ln.title, ln.harness, ln.state)
				col = pal.Cyan
			} else {
				msg = fmt.Sprintf("Flat card focused: %s (%d linked lanes — press l to inspect dots)", it.title, len(it.lanes))
				col = pal.TextDim
			}
		}
		c.trunc(2, c.h()-2, c.w()-4, msg, col, pal.Bg, 0)
	}

	c.drawHintRow(c.h()-1, l.Hints(), pal.Surface)
}
