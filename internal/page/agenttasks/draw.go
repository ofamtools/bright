package agenttasks

import (
	_ "embed"
	"fmt"
	"strconv"
	"strings"

	"github.com/mattn/go-runewidth"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/agenttasks/nested"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var viewRaw []byte

const (
	cardHeight  = 5
	wideEnough  = 90  // for the detail beside the list
	twoColumns  = 104 // for the prompts beside the updates
	statusWidth = 9
)

var text, flag = declarative.Text, declarative.Flag

func newPage() *Page {
	p := &Page{filter: filterAll, sortBy: sortRecent}
	p.host = declarative.New(declarative.Spec{
		View: viewRaw, Arrange: presenter.NewList, MinW: 30, MinH: 12,
		Read: p.readView, Do: func(page.Intent, page.Snapshot) ([]page.Effect, bool) { return nil, false },
		Painters: map[string]declarative.Painter{
			"context": func(at declarative.Place) { p.paintNested(at, sideContext) },
			"updates": func(at declarative.Place) { p.paintNested(at, sideUpdates) },
			"subagents": func(at declarative.Place) {
				if at.Line >= 0 && at.Line < len(p.shown) && p.shown[at.Line].pane() != "" {
					dotstrip.DrawSubagents(at.Canvas.Screen, at.Rect.X, at.Rect.Y, at.Rect.W, page.PaneRef(p.shown[at.Line].pane()), at.Back, at.Canvas.Palette, at.Snapshot)
				}
			},
		},
	})
	return p
}

// cardRows is the height of the card of t: one line more when its pane has the line of subagents.
func cardRows(t task, s page.Snapshot) int {
	if t.pane() == "" {
		return cardHeight
	}
	return cardHeight + dotstrip.SubagentRows(page.PaneRef(t.pane()), s)
}

// tallestCard is the height that the list counts with.
func (p *Page) tallestCard(s page.Snapshot) int {
	tall := cardHeight
	for _, t := range p.shown {
		tall = max(tall, cardRows(t, s))
	}
	return tall
}

func (p *Page) listHeight() int {
	if p.h >= 26 && p.w >= 60 {
		return max(0, p.h-5)
	}
	return max(0, p.h-3)
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	p.w, p.h, p.drawLive = c.Area.W, c.Area.H, c.Live
	p.drawTask, p.drawAt, p.drawHas = p.current(s)
	p.listW = max(0, p.w-2)
	if p.w >= wideEnough {
		p.listW = max(40, min((p.w-2)*2/5, 64))
	}
	p.host.Do(page.Settle{W: c.Area.W, H: c.Area.H}, s)
	p.host.ScrollTop(p.rows.Top())
	p.host.Draw(c, s)
}

func (p *Page) readView(s page.Snapshot) declarative.Reading {
	lines := make([]declarative.Line, len(p.shown))
	for i, t := range p.shown {
		idx, item := i, t
		lines[i] = declarative.Line{
			Key: item.id(), Height: cardRows(item, s), Record: item.record(),
			Values: func() []value.Field {
				glyph, stTone := item.status().Look()
				paneBadge, paneID, projBadge := "", item.pane(), ""
				if paneID != "" {
					paneBadge = " ▸ " + runewidth.Truncate(s.PaneTitle(paneID), max(8, (p.listW-8)/2), "…") + " "
				}
				if mark := s.ProjectMark(item.record()); mark.Assigned {
					projBadge = " " + runewidth.Truncate(mark.Title, max(1, (p.listW-8)/2), "…") + " "
				}
				chosen := idx == p.drawAt
				return []value.Field{
					flag("cardSel", chosen), flag("cardFocus", chosen && p.drawLive && p.side == sideList),
					text("cardID", item.id()), flag("starred", item.star()), flag("unread", item.unread()),
					text("firstLine", domain.FirstLine(item.request())),
					text("statusBadge", fmt.Sprintf(" %s %-*s ", glyph, statusWidth, item.status().Label())),
					text("stTone", stTone),
					text("prompts", fmt.Sprintf("%2d %s", len(item.from()), plural(len(item.from()), "prompt"))),
					text("age", domain.AgeSince(item.since(), s.Now())),
					text("paneBadge", paneBadge), text("paneID", paneID), text("projBadge", projBadge),
					flag("hasSubagents", cardRows(item, s) > cardHeight), {Name: "cardH", Value: value.IntOf(cardRows(item, s))},
				}
			},
		}
	}
	return declarative.Reading{Lines: lines, Values: p.pageValues}
}

func (p *Page) pageValues() []value.Field {
	counts := make([]int, len(filters))
	for i, f := range filters {
		for _, t := range p.tasks {
			if t.in(f.id) {
				counts[i]++
			}
		}
	}
	why := "No agent task yet. They are found in what you ask agents, once an exchange is over."
	if len(p.tasks) > 0 {
		why = "No agent task matches this filter and search."
	}
	detailW, detailH := max(1, p.w-2), max(1, p.listHeight())
	if p.w >= wideEnough {
		detailW = max(1, p.w-2-p.listW-1)
	}
	fullReq := ""
	if p.drawHas {
		if req := p.drawTask.request(); strings.Contains(req, "\n") || runewidth.StringWidth(req) > p.listW-8 {
			wrapped := render.Wrap(req, max(1, detailW-1))
			if room := max(1, detailH/4); len(wrapped) > room {
				wrapped = append(wrapped[:room-1], runewidth.Truncate(wrapped[room-1], max(1, detailW-3), "")+" …")
			}
			fullReq = strings.Join(wrapped, "\n")
		}
	}
	availH := max(6, detailH-2)
	if fullReq != "" {
		availH = max(6, availH-strings.Count(fullReq, "\n")-1)
	}
	fields := []value.Field{
		flag("showTiles", p.h >= 26 && p.w >= 60), text("filter", p.filter), text("sortLabel", " ⇅ "+p.sortBy+" "),
		flag("empty", !p.drawHas), text("emptyText", why), flag("wide", p.w >= wideEnough), flag("showList", p.side == sideList),
		flag("showDetail", p.w >= wideEnough || p.side != sideList),
		flag("hasFullReq", fullReq != ""), text("fullReq", fullReq),
		text("readLabel", map[bool]string{true: " Mark read ", false: " Mark unread "}[p.drawHas && p.drawTask.unread()]),
		text("starLabel", map[bool]string{true: " Unstar ", false: " Star "}[p.drawHas && p.drawTask.star()]),
		flag("twoCols", detailW >= twoColumns),
		{Name: "updatesH", Value: value.IntOf(max(5, min(availH/2, 4+3*len(p.drawTask.said()))))},
	}
	for i, f := range filters {
		fields = append(fields, text("f"+strconv.Itoa(i), fmt.Sprintf(" %s %d ", f.label, counts[i])))
		if f.figure != "" {
			fields = append(fields, text("t"+strconv.Itoa(i), fmt.Sprintf("%d %s", counts[i], f.figure)))
		}
	}
	return fields
}

func (p *Page) paintNested(at declarative.Place, side int) {
	style := view.StyleOf(at.Snapshot)
	key := fmt.Sprint(p.stamp, "\n", p.drawTask.id(), style)
	if side == sideContext {
		p.detail[side].Draw(at.Canvas.Screen, at.Rect, "CONTEXT & EVIDENCE", zoneContext,
			at.Canvas.Live && p.side == side, key, nested.Context(p.drawTask.from(), at.Snapshot.PaneTitle, style), at.Canvas.Palette)
		return
	}
	p.detail[side].Draw(at.Canvas.Screen, at.Rect, "AGENT STATUS UPDATES", zoneUpdates,
		at.Canvas.Live && p.side == side, key, nested.Updates(p.drawTask.status(), p.drawTask.said()), at.Canvas.Palette)
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}
