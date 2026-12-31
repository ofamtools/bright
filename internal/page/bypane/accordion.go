package bypane

import (
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/talk"
)

func (p *Page) accordionActive() bool {
	if p.accordionSet {
		return p.accordionOn
	}
	return p.accordionSetting
}

func (p *Page) accordionLabel() string {
	if p.accordionActive() {
		return " " + talk.AccordionExpandedGlyph + " Paged "
	}
	return " " + talk.AccordionCollapsedGlyph + " Accordion "
}

func (p *Page) toggleAccordion() {
	p.accordionOn = !p.accordionActive()
	p.accordionSet = true
	p.accordionRev++
	p.read.ScrollBy(-p.read.Scroll())
}

func (p *Page) toggleAccordionTurn(id string) {
	if id == "" {
		return
	}
	if p.accordionExpanded == nil {
		p.accordionExpanded = map[string]bool{}
	}
	if p.accordionExpanded[id] {
		delete(p.accordionExpanded, id)
	} else {
		p.accordionExpanded[id] = true
	}
	p.accordionRev++
}

// chainFor returns the chronological continuation chain of exchanges containing ex.
func (p *Page) chainFor(ex talk.Exchange) []talk.Exchange {
	all := p.det.said()
	if len(all) < 2 {
		return nil
	}
	byID := make(map[string]talk.Exchange, len(all))
	turns := make([]domain.Record, 0, len(all))
	for _, item := range all {
		tr := item.Turn()
		byID[tr.ID] = item
		turns = append(turns, tr)
	}
	ordered := domain.TurnChain(turns, ex.Turn())
	if len(ordered) < 2 {
		return nil
	}
	out := make([]talk.Exchange, 0, len(ordered))
	for _, tr := range ordered {
		if item, ok := byID[tr.ID]; ok {
			out = append(out, item)
		}
	}
	return out
}
