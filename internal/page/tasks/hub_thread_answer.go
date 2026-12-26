package tasks

import (
	"cmp"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
)

// The views that say what a card of a turn shows: closed, and open.
const (
	turnCardView = "turn.card"
	turnOpenView = "turn.open"
)

// cardLines is the text of a card. What it shows of a turn is not decided here: the turn's
// view says it (turn.card closed, turn.open for every turn of an open card). The page only
// offers @tail, the last lines of the pane, for the newest turn.
func (m *hubMemo) cardLines(card threadCard, iw int, open bool, pal render.Palette, s page.Snapshot) []threadCardLine {
	iw = max(8, iw)
	var lines []threadCardLine
	add := func(turn domain.Record, shape, fallback string, newest bool) {
		facts := domain.Facts{Page: "tasks"}
		if newest && card.paneID != "" {
			facts.Extra = map[string]string{"@tail": strings.Join(s.RecentLines(card.paneID, 6), "\n")}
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
