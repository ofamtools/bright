package nested

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/talk"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
	"ofam.dev/o-term/vt"

	"github.com/mattn/go-runewidth"
)

const statusWidth = 9 // of the longest status

// DrawStatus paints what the agent said last as a badge. All of them are equally wide, so what
// follows stands in one column.
func DrawStatus(sc *render.Screen, x, y, end int, status domain.AgentTaskStatus, pal render.Palette) int {
	glyph, tone := status.Look()
	return sc.DrawBadge(x, y, end, fmt.Sprintf("%s %-*s", glyph, statusWidth, status.Label()), pal.Bg, pal.SemanticColor(tone), true)
}

// line is one line of a section: words, a head with a badge and links, or a part of a prompt.
type line struct {
	stop        int
	text        string
	fg          vt.Color
	status      domain.AgentTaskStatus
	turn, pane  string
	name        string // of the pane
	said        *talk.Line
	bold, isTop bool
}

func (l line) marked() bool     { return l.said != nil && l.said.Marked() }
func (l line) of(stop int) bool { return l.isTop && l.stop == stop }

func (l line) draw(sc *render.Screen, x, y, w int, chosen bool, zone string, pal render.Palette) {
	bg, end := pal.Surface, x+w
	if chosen {
		bg = pal.FocusBg
		sc.FillRect(render.Rect{X: x, Y: y, W: w, H: 1}, ' ', pal.Text, bg, 0)
	}
	if l.said != nil {
		l.said.DrawOn(sc, x, y, w, bg, pal.Teal, pal)
		return
	}
	if l.status != "" {
		x = DrawStatus(sc, x, y, end, l.status, pal) + 1
	}
	attr := vt.Attr(0)
	if l.bold {
		attr = vt.AttrBold
	}
	if l.isTop {
		x = sc.DrawBadgeHitZone(x, y, end, l.text, l.fg, bg, l.bold, "page", zone, "", l.stop) + 1
	} else {
		x = sc.DrawTruncated(x, y, end-x, l.text, l.fg, bg, attr) + 1
	}
	if l.turn != "" {
		x = sc.DrawBadgeHitZone(x, y, end, "turn", pal.Sky, pal.Bg, false, "page", ZoneOpen, "turn:"+l.turn, l.stop) + 1
	}
	if l.pane != "" {
		sc.DrawBadgeHitZone(x, y, end, "▸ "+runewidth.Truncate(l.name, max(1, end-x-4), "…"), pal.Cyan, pal.Bg, false, "page", ZoneOpen, "pane:"+l.pane, l.stop)
	}
}

func timeOf(at time.Time) string {
	if at.IsZero() {
		return "no time"
	}
	return at.Local().Format("02 Jan 15:04")
}

// Context has the prompts that a request was found in, the oldest first. Only the words
// that are about it are bright.
func Context(evidence []domain.AgentTaskEvidence, paneTitle func(id string) string, style view.MarkdownStyle) Content {
	return func(w int, pal render.Palette) (out []line, starts []int) {
		add := func(stop int, lines []talk.Line) {
			for _, l := range lines {
				out = append(out, line{stop: stop, said: &l})
			}
		}
		for i, e := range evidence {
			if i > 0 {
				out = append(out, line{stop: i})
			}
			starts = append(starts, len(out))
			out = append(out, line{stop: i, isTop: true, bold: true, text: timeOf(e.When()), fg: pal.Text, turn: e.TurnID, pane: e.PaneID, name: paneTitle(e.PaneID)})
			part := e.Part
			if part != nil && part.In != "prompt" {
				part = nil
			}
			prompt, found := talk.Highlighted(e.Prompt, part, style, w, pal)
			add(i, prompt)
			if quote := strings.TrimSpace(cmp.Or(e.Quote, e.Highlight)); quote != "" && !found {
				from := "You said"
				if e.Part != nil && e.Part.In == "response" {
					from = "The agent said"
				}
				whole := domain.NewTopicPart("prompt", quote, 0, len(quote))
				lines, _ := talk.Highlighted(quote, &whole, style, w, pal)
				out = append(out, line{stop: i, text: from, fg: pal.Muted})
				add(i, lines)
			}
		}
		if len(out) == 0 {
			out = []line{{text: "No prompt is recorded for this.", fg: pal.Muted}}
		}
		return out, starts
	}
}

// Updates begins with what the agent said last. Below it stands all that it said, in order.
func Updates(last domain.AgentTaskStatus, updates []domain.AgentTaskUpdate) Content {
	return func(w int, pal render.Palette) (out []line, starts []int) {
		out = append(out, line{stop: -1, status: last, text: "is what the agent said last", fg: pal.TextDim}, line{stop: -1})
		for i, u := range updates {
			starts = append(starts, len(out))
			out = append(out, line{stop: i, isTop: true, text: timeOf(u.When()), fg: pal.Text, status: u.Status, turn: u.TurnID})
			for _, text := range render.Wrap(domain.ShowControls(strings.TrimSpace(u.Summary)), max(1, w-2)) {
				out = append(out, line{stop: i, text: "  " + text, fg: pal.Text})
			}
		}
		if len(updates) == 0 {
			out = append(out, line{stop: -1, text: "The agent has said nothing about it yet.", fg: pal.Muted})
		}
		return out, starts
	}
}
