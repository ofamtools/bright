package feed

import (
	"slices"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
)

// Keep one layout per pane (or ungrouped turn). Resizing and paging replace
// entries instead of retaining each geometry and each selected turn.
func (p *Page) layout(tr domain.Record, s page.Snapshot) *cardLayout {
	version, settings := p.layoutReads.Version(s, "turn", "setting", "step", "step_signal"), p.layoutSettings.Stamp(s, "ui.*")
	turns := page.Version(s, "turn")
	if reads, ok := s.(TurnReads); ok {
		turns = reads.RecordsVersion("turn")
	}
	if p.layouts == nil || p.layoutVersion != version || p.layoutTurns != turns || p.layoutLook != settings {
		p.layouts = make(map[string]*cardLayout)
		p.layoutVersion, p.layoutTurns, p.layoutLook = version, turns, settings
	}
	key := cardViewKey(tr)
	if p.layouts[key] == nil {
		p.layouts[key] = &cardLayout{}
	}
	return p.layouts[key]
}

type cardLayout struct {
	turn                   string
	width, limit, height   int
	columns                bool
	tail, prompt, response []string

	conversationWidth int
	palette           render.Palette
	conversationTail  []string
	lines             []turnViewLine
}

// A zero limit means the configured summary view. Expanded cards depend
// on the space below the composer. Dot focus and loading are live, so
// the caller always measures those rows outside the cached box.
func (l *cardLayout) measure(tr domain.Record, innerW int, columns bool, maxRespLines int, s page.Snapshot) (promptLines, respLines []string, height int) {
	var tail []string
	if pid := tr.StringProp("paneId"); pid != "" {
		n := unflippedRespMaxLines
		if maxRespLines > 0 {
			n = maxRespLines
		}
		tail = s.RecentLines(pid, n)
	}
	if l.turn == tr.ID && l.width == innerW && l.columns == columns && l.limit == maxRespLines && slices.Equal(l.tail, tail) {
		return l.prompt, l.response, l.height
	}
	if maxRespLines == 0 {
		promptLines, respLines = previewWithTail(tr, innerW, s, view.Tail("feed", tail))
	} else {
		prompt := tr.StringProp("prompt")
		promptLines = wrapText(prompt, innerW)
		if len(promptLines) > 4 {
			promptLines = promptLines[:4]
		}
		rawLines := splitNonEmpty(domain.AnswerWithNote(tr))
		if len(rawLines) == 0 {
			rawLines = tail
		}
		for _, l := range rawLines {
			respLines = append(respLines, wrapText(l, innerW-2)...)
		}
		if len(respLines) > maxRespLines && domain.AnswerFromAgent(tr) {
			// A whole answer is read from its beginning; the opened card has the rest.
			respLines = append(respLines[:maxRespLines-1], "…")
		}
		if len(respLines) > maxRespLines {
			respLines = respLines[len(respLines)-maxRespLines:]
		}
	}
	height = 3 + max(1, len(promptLines)+len(respLines))
	if columns {
		if len(tr.Tags()) > 0 {
			height++
		}
		height = max(6, height)
	} else {
		height = max(5, height)
	}
	l.turn, l.width, l.columns, l.limit = tr.ID, innerW, columns, maxRespLines
	l.tail, l.prompt, l.response, l.height = slices.Clone(tail), promptLines, respLines, height
	return promptLines, respLines, height
}

// The conversation includes all turns of the pane, even when the feed
// filters admit only some of them.
func (l *cardLayout) conversation(tr domain.Record, width int, pal render.Palette, s page.Snapshot) []turnViewLine {
	var tail []string
	if pid := tr.StringProp("paneId"); pid != "" {
		tail = s.RecentLines(pid, 8)
	}
	if l.lines == nil || l.conversationWidth != width || l.palette != pal || !slices.Equal(l.conversationTail, tail) {
		l.lines = buildConversationLines(turnsForCard(tr, s), width, pal, s)
		l.conversationWidth, l.palette, l.conversationTail = width, pal, slices.Clone(tail)
	}
	return l.lines
}
