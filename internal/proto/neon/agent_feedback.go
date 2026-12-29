package neon

import (
	"fmt"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type agentEventRow struct {
	ts    string
	kind  string
	level string // "info", "tool", "error"
	msg   string
}

type agentFeedback struct {
	loaderStyle int // 0=spinner, 1=gradient, 2=minimal
	running     bool
	tick        int
	lastTick    time.Time
	tokensUsed  int
	tokensMax   int
	retrying    bool
	retryStep   int
	retryTicks  int
	filterMode  int // 0=all, 1=tools, 2=errors
	compacted   bool
	events      []agentEventRow
}

func newAgentFeedback() proto.Component {
	return &agentFeedback{
		loaderStyle: 1, // start on gradient shimmer to showcase create-agent-tui
		running:     true,
		tokensUsed:  53800,
		tokensMax:   64000,
		events: []agentEventRow{
			{ts: "04:08:11", kind: "text_delta", level: "info", msg: "Streaming synthesis for PR #418 (142 tok/s)"},
			{ts: "04:08:12", kind: "tool_call", level: "tool", msg: "file_read internal/mux/resize.go (offset=1, limit=60)"},
			{ts: "04:08:12", kind: "tool_result", level: "tool", msg: "file_read completed in 0.1s (184 lines)"},
			{ts: "04:08:14", kind: "tool_call", level: "tool", msg: "shell go test -race ./internal/mux/... [approved]"},
			{ts: "04:08:15", kind: "tool_result", level: "tool", msg: "shell exit 0 in 1.4s"},
			{ts: "04:08:16", kind: "reasoning", level: "info", msg: "Context usage crossed 80% threshold (53.8k / 64k)"},
		},
	}
}

func (f *agentFeedback) Title() string { return "Stream, Loader & Context Budget" }
func (f *agentFeedback) Blurb() string {
	return "Live loader animations, token compaction meter, retry backoff, and structured event log."
}
func (f *agentFeedback) Kind() proto.Kind { return proto.KindFeedback }

func (f *agentFeedback) Hints() []proto.Hint {
	state := "pause"
	if !f.running {
		state = "resume"
	}
	return []proto.Hint{
		{Key: "l", Label: "loader:" + agentLoaderStyleName(f.loaderStyle)},
		{Key: "space", Label: state},
		{Key: "c", Label: "/compact"},
		{Key: "e", Label: "simulate 429"},
		{Key: "f", Label: "log:" + f.filterName()},
	}
}

func (f *agentFeedback) filterName() string {
	switch f.filterMode {
	case 1:
		return "tools"
	case 2:
		return "errors"
	default:
		return "all"
	}
}

func (f *agentFeedback) Handle(k keymap.Key) bool {
	switch k.Name {
	case "esc":
		if f.filterMode != 0 {
			f.filterMode = 0
			return true
		}
		if f.retrying {
			f.retrying = false
			return true
		}
		return false
	case "l":
		f.loaderStyle = (f.loaderStyle + 1) % 3
		return true
	case "space":
		f.running = !f.running
		return true
	case "c":
		f.tokensUsed = 19600
		f.compacted = true
		f.events = append(f.events, agentEventRow{
			ts: "04:08:20", kind: "compact", level: "info",
			msg: "Compacted 18 earlier turns -> 19.6k / 64k (31%)",
		})
		return true
	case "e":
		f.retrying = true
		f.retryStep = 1
		f.retryTicks = 15
		f.events = append(f.events, agentEventRow{
			ts: "04:08:21", kind: "rate_limit", level: "error",
			msg: "HTTP 429 from openrouter; exponential backoff retry 1/3",
		})
		return true
	case "f":
		f.filterMode = (f.filterMode + 1) % 3
		return true
	}
	return false
}

func (f *agentFeedback) Tick(now time.Time) bool {
	if !f.running && !f.retrying {
		return false
	}
	if !f.lastTick.IsZero() && now.Sub(f.lastTick) < 120*time.Millisecond {
		return false
	}
	f.lastTick = now
	f.tick++
	if f.retrying {
		f.retryTicks--
		if f.retryTicks <= 0 {
			f.retrying = false
			f.events = append(f.events, agentEventRow{
				ts: "04:08:23", kind: "retry_ok", level: "info",
				msg: "Retry succeeded; stream resumed",
			})
		}
	} else if f.tokensUsed < f.tokensMax-400 && f.tick%5 == 0 {
		f.tokensUsed += 120
	}
	return true
}

func (f *agentFeedback) filteredEvents() []agentEventRow {
	var out []agentEventRow
	for _, ev := range f.events {
		switch f.filterMode {
		case 1:
			if ev.level == "tool" {
				out = append(out, ev)
			}
		case 2:
			if ev.level == "error" {
				out = append(out, ev)
			}
		default:
			out = append(out, ev)
		}
	}
	return out
}

func (f *agentFeedback) Draw(s *render.Screen, r render.Rect, pal render.Palette, live bool) {
	c := newCanvas(s, r, pal, live)
	c.fill(pal.Bg)
	if c.w() < 12 || c.h() < 5 {
		c.trunc(0, 0, c.w(), "Agent Stream", pal.Text, pal.Bg, vt.AttrBold)
		return
	}

	// Top active loader strip
	bandBG := pal.Surface
	if live {
		bandBG = c.focusBG()
	}
	c.fillRect(1, 0, c.w()-2, 1, ' ', pal.Text, bandBG, 0)
	if live {
		c.cell(1, 0, '▎', c.focusFG(), bandBG, vt.AttrBold)
	}
	if f.retrying {
		msg := fmt.Sprintf("HTTP 429 · retry %d/3 in %.1fs", f.retryStep, float64(f.retryTicks)*0.12)
		c.trunc(3, 0, c.w()-5, msg, pal.Rose, bandBG, vt.AttrBold)
	} else if f.running {
		drawAgentLoader(c, 3, 0, c.w()-16, f.loaderStyle, f.tick, "Working on PR #418", bandBG)
		c.rightText(0, 2, agentLoaderStyleName(f.loaderStyle), pal.TextDim, bandBG, 0)
	} else {
		c.trunc(3, 0, c.w()-5, "⏸ Paused · press space to resume", pal.Muted, bandBG, 0)
	}

	y := 2
	// Context window & compaction meter
	ratio := float64(f.tokensUsed) / float64(f.tokensMax)
	barCol := pal.Cyan
	stateLabel := "healthy"
	if ratio >= 0.80 {
		barCol = pal.Amber
		stateLabel = "compact recommended (c)"
	}
	if f.compacted && ratio < 0.50 {
		barCol = pal.Emerald
		stateLabel = "compacted"
	}
	if y < c.h()-2 {
		c.trunc(2, y, c.w()-4, fmt.Sprintf("CONTEXT  %s / %s (%.0f%%)  ·  %s",
			fmtTokens(f.tokensUsed), fmtTokens(f.tokensMax), ratio*100, stateLabel), barCol, pal.Bg, vt.AttrBold)
		y++
	}
	if y < c.h()-2 {
		c.drawBar(2, y, max(6, c.w()-4), ratio, barCol, pal.Border, pal.Bg)
		y += 2
	}

	// Structured event log
	if y < c.h()-1 {
		c.trunc(2, y, c.w()-4, "STRUCTURED EVENTS  ["+f.filterName()+"]", pal.TextDim, pal.Bg, vt.AttrBold)
		y++
	}
	evs := f.filteredEvents()
	if len(evs) == 0 && y < c.h()-1 {
		c.trunc(2, y, c.w()-4, "No "+f.filterName()+" events yet. Press e to simulate 429 or f to switch filter.", pal.Muted, pal.Bg, vt.AttrItalic)
	} else {
		avail := max(0, c.h()-1-y)
		start := max(0, len(evs)-avail)
		for i := start; i < len(evs) && y < c.h()-1; i++ {
			ev := evs[i]
			col := pal.TextDim
			switch ev.level {
			case "tool":
				col = pal.Amber
			case "error":
				col = pal.Rose
			default:
				if ev.kind == "compact" || ev.kind == "retry_ok" {
					col = pal.Emerald
				}
			}
			c.trunc(2, y, 8, ev.ts, pal.Muted, pal.Bg, 0)
			c.trunc(11, y, 12, ev.kind, col, pal.Bg, vt.AttrBold)
			c.trunc(24, y, max(1, c.w()-26), ev.msg, pal.Text, pal.Bg, 0)
			y++
		}
	}

	c.drawHintRow(c.h()-1, f.Hints(), pal.Surface)
}
