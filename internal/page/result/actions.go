package result

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

const (
	stripLines = 4  // the target, the actions, what will happen, and a free line
	stripFrom  = 18 // the height from which the page has room for them
)

// targets are the records that an action runs on: the selected ones, or the one under the
// cursor.
func (p *Page) targets() []domain.Record {
	var out []domain.Record
	if p.choice.size() > 0 {
		seen := map[domain.Ref]bool{}
		for _, r := range p.body.all() {
			if ref := r.ref(); p.choice.has(ref) && !seen[ref] {
				seen[ref] = true
				out = append(out, r.record())
			}
		}
	}
	if len(out) > 0 {
		return out
	}
	if r, ok := p.current(); ok && r.isRecord() && !r.isGone() {
		return []domain.Record{r.record()}
	}
	return nil
}

func (p *Page) pick(command string) []page.Effect {
	switch command {
	case "select":
		r, ok := p.current()
		if !ok || !r.isRecord() {
			return []page.Effect{page.Status{Text: page.JoinHints("This row is no record", page.Hint("shows all of it", "enter"))}}
		}
		p.choice.toggle(r.ref())
		if i, ok := p.host.Current(); ok && i+1 < len(p.shown) {
			p.host.Focus(strconv.Itoa(p.shown[i+1]))
		}
	case "select-all":
		for _, at := range p.shown {
			if r := p.body.at(at); r.isRecord() {
				p.choice.add(r.ref())
			}
		}
	case "select-none":
		p.choice.clear()
	}
	return nil
}

func kindsOf(recs []domain.Record) []string {
	var kinds []string
	for _, rec := range recs {
		if !slices.Contains(kinds, rec.Kind) {
			kinds = append(kinds, rec.Kind)
		}
	}
	return kinds
}

// offer brings the actions in line with what is selected.
func (p *Page) offer(s page.Snapshot) {
	doing, ok := s.(page.Doing)
	if !ok {
		return
	}
	recs := p.targets()
	kinds := kindsOf(recs)
	p.target = "nothing"
	switch {
	case len(recs) == 1:
		p.target = "“" + recs[0].Title() + "”"
	case len(kinds) == 1:
		p.target = fmt.Sprintf("%d %s", len(recs), strings.ToLower(cmp.Or(schemaOf(kinds[0], s).Plural, kinds[0]+"s")))
	case len(kinds) > 1:
		p.target = fmt.Sprintf("%d records", len(recs))
	}
	p.strip.offer(fmt.Sprint(kinds, len(recs) > 1), func() []page.Fit {
		if len(recs) == 0 {
			return nil
		}
		return doing.FitsFor(recs)
	})
}

func (p *Page) stripShown() bool {
	return !p.ask.isOpen() && !p.reading() && !p.strip.isEmpty() && p.lastH >= stripFrom
}

// acting is true when the keys go to the actions and not to the rows.
func (p *Page) acting() bool { return p.strip.hasFocus() && p.stripShown() }

// act runs an action on the targets, or opens the list of all actions.
func (p *Page) act(id string) []page.Effect {
	recs := p.targets()
	f, ok := p.strip.find(id)
	switch {
	case len(recs) == 0:
		return nil
	case !ok:
		return []page.Effect{p.everyAction(len(recs))}
	case f.Single && len(recs) > 1:
		return []page.Effect{page.Status{Text: page.JoinHints(f.Title+" works on one at a time", page.Hint("clears the selection", "esc")), IsErr: true}}
	}
	return []page.Effect{page.Each{Action: id, Records: recs}}
}

func (p *Page) everyAction(records int) page.Pick {
	pick := page.Pick{Title: "Do with " + p.target, Hint: "enter runs it", Arg: "act"}
	for _, f := range p.strip.all() {
		detail := f.About
		if f.Single && records > 1 {
			detail = "One at a time · " + detail
		}
		pick.Choices = append(pick.Choices, page.Choice{ID: f.Action, Label: f.Title, Detail: detail, Badge: f.Key})
	}
	return pick
}
