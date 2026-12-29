package tasks

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// The views that say what a card of a turn shows: closed, and open.
const (
	turnCardView = "turn.card"
	turnOpenView = "turn.open"
	// laneStripView is the lane squares under a task.
	laneStripView = "task.lanes"
	// threadDigestTurns is how many of the last turns the card of a thread sums up.
	threadDigestTurns = 4
)

// viewOf is the ID of the view that draws a row of the page: a card of a turn, or the lane
// squares under a task. It is "" for a row that no view draws.
func (p *Page) viewOf(rec domain.Record, s page.Snapshot) string {
	switch {
	case p.onThreadCard(rec, s):
		if p.expanded[rec.Ref()] {
			return p.index.chosenView(rec, "open", turnOpenView, s)
		}
		return p.index.chosenView(rec, "card", turnCardView, s)
	case rec.Kind == "task" && !p.lanesLayout(s):
		if _, drawn := p.index.laneStrip(rec, s); drawn {
			return p.index.chosenView(rec, "lanes", laneStripView, s)
		}
	}
	return ""
}

// onThreadCard reports whether a row is a card of the Threads tab.
func (p *Page) onThreadCard(rec domain.Record, s page.Snapshot) bool {
	return rec.Kind == "turn" && p.hubTab == threadTab && threadCardsEnabled(s)
}

func (m *hubMemo) chosenView(rec domain.Record, shape, fallback string, s page.Snapshot) string {
	m.of(s)
	return m.viewCache.Choose(m.gen, s, rec.Kind, shape, "", fallback)
}

// cardLines is the text of a card. What it shows of a turn is not decided here: the turn's
// view says it (turn.card closed, turn.open for every turn of an open card). The page only
// offers @tail, the last lines of the pane, for the newest turn, and on the closed card of a
// thread that shows its newest turn @thread, what happened in all of it, and @turns.
func (m *hubMemo) cardLines(card threadCard, iw int, open bool, pal render.Palette, s page.Snapshot) []threadCardLine {
	iw = max(8, iw)
	var lines []threadCardLine
	add := func(turn domain.Record, shape, fallback string, newest bool) {
		facts := domain.Facts{Page: "tasks"}
		if newest && card.paneID != "" {
			facts.Extra = map[string]string{"@tail": strings.Join(s.RecentLines(card.paneID, 6), "\n")}
			if !open && s.Flag(domain.ThreadCardSummarySetting, true) {
				facts.Extra["@thread"] = domain.ThreadDigest(card.turns, threadDigestTurns)
				facts.Extra["@turns"] = strconv.Itoa(len(card.turns))
			}
		}
		bound := m.viewCache.ForWithFallback(m.gen, s, turn, shape, "", fallback, facts)
		for _, l := range bound.Lines(iw) {
			fg, attr := l.Look(pal)
			lines = append(lines, threadCardLine{text: l.Text(), fg: fg, attr: attr, viewed: &l})
		}
	}
	if open {
		// card.turns is newest first; an open card reads from the oldest down.
		for ti, tr := range slices.Backward(card.turns) {
			if ti < len(card.turns)-1 {
				lines = append(lines, threadCardLine{text: strings.Repeat("·", min(iw, 24)), fg: pal.Border})
			}
			add(tr, "open", turnOpenView, ti == 0)
		}
	} else {
		add(card.rep, "card", turnCardView, card.turnIdx == 0)
	}
	if len(lines) == 0 {
		lines = []threadCardLine{{text: cmp.Or(card.rep.Title(), "(empty thread)"), fg: pal.Muted, attr: vt.AttrItalic}}
	}
	return lines
}
