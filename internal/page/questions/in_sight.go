package questions

import (
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// InSight are the questions of the open group that are on the screen.
func (p *Page) InSight(s page.Snapshot) []domain.Record {
	grp, ok := p.active(groupQuestions(p.filter, s))
	if !ok {
		return nil
	}
	top, last := p.items.ViewRange(len(grp.questions) + 1) // the last row is the submit button
	return grp.questions[min(top, len(grp.questions)):min(last+1, len(grp.questions))]
}
