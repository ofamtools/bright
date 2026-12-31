package feed

import (
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/refpill"
	"ofam.dev/mabuchii/internal/page/talk"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
)

func accordionPillLabel(active bool) string {
	if active {
		return " " + talk.AccordionExpandedGlyph + " Paged "
	}
	return " " + talk.AccordionCollapsedGlyph + " Accordion "
}

func (m *Card) accordionActive(s page.Snapshot) bool {
	if m.accordionSet {
		return m.accordionOn
	}
	return s != nil && s.Flag(domain.TurnThreadAccordionSetting, false)
}

func (m *Card) toggleAccordion(s page.Snapshot) {
	m.accordionOn = !m.accordionActive(s)
	m.accordionSet = true
	m.scroll = 0
	m.atEnd = false
}

func (m *Card) toggleAccordionTurn(id string) {
	if id == "" {
		return
	}
	if m.accordionExpanded == nil {
		m.accordionExpanded = map[string]bool{}
	}
	if m.accordionExpanded[id] {
		delete(m.accordionExpanded, id)
	} else {
		m.accordionExpanded[id] = true
	}
}

func expandedAccordionKey(expanded map[string]bool) string {
	if len(expanded) == 0 {
		return ""
	}
	ids := make([]string, 0, len(expanded))
	for id, on := range expanded {
		if on {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return ""
	}
	slices.Sort(ids)
	return strings.Join(ids, ",")
}

func (m *Card) turnChain(rec domain.Record, s page.Snapshot) []domain.Record {
	target := rec
	turns := m.history
	if len(turns) == 0 {
		turns = turnsForCard(rec, s)
	}
	if target.Kind == "pane" {
		if len(turns) == 0 {
			return nil
		}
		target = turns[0]
	}
	if target.Kind != "turn" {
		return nil
	}
	return domain.TurnChain(turns, target)
}

func (m *Card) summaryLines(rec domain.Record, width int, pal render.Palette, s page.Snapshot) []talk.Line {
	chain := m.turnChain(rec, s)
	if m.accordionActive(s) && len(chain) > 1 {
		senders := talk.LoadSenders(s)
		exchanges := make([]talk.Exchange, 0, len(chain))
		for _, tr := range chain {
			if shown, ok := s.Record(tr.Ref()); ok {
				tr = shown
			}
			exchanges = append(exchanges, senders.Exchange(s, tr))
		}
		look := talk.Look{
			Topics: talk.LoadTopics(s),
			Now:    time.Now(),
			Pills:  refpill.For(s),
			Style:  view.StyleOf(s),
		}
		return talk.AccordionBody(exchanges, m.accordionExpanded, look, max(width, 12), pal)
	}
	return summaryTalkLines(rec, width, pal, s)
}
