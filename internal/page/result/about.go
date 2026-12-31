package result

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/page"
)

func (p *Page) aboutReader(s page.Snapshot) *page.About {
	if p.view == viewRow {
		if r, ok := p.current(); ok {
			a := &page.About{
				Title: cmp.Or(r.name(), p.answer.Title, "Result Row"),
				Line:  "Row detail · " + cmp.Or(p.answer.Title, "Result"),
				Color: "cyan",
			}
			p.appendAnswerFacts(a)
			if part := r.partName(); part != "" {
				a.Facts = append(a.Facts, [2]string{"Part", part})
			}
			if n := r.fieldCount(); n > 0 {
				a.Facts = append(a.Facts, [2]string{"Fields", strconv.Itoa(n)})
			}
			addResultKey(a, s, "copy", "y", "copy text")
			a.Keys = append(a.Keys, [2]string{"esc", "back to list"})
			return a
		}
	}
	line := cmp.Or(p.answer.Message, "Text reader")
	a := &page.About{
		Title: cmp.Or(p.answer.Title, "Result"),
		Line:  line,
		Color: "cyan",
	}
	p.appendAnswerFacts(a)
	if p.body.size() > 0 {
		a.Facts = append(a.Facts, [2]string{"Rows", strconv.Itoa(p.body.size())})
	}
	if q := strings.TrimSpace(p.search.Text()); q != "" {
		a.Facts = append(a.Facts, [2]string{"Search", q})
	}
	addResultKey(a, s, "copy", "y", "copy text")
	if p.body.size() > 0 {
		addResultKey(a, s, "text", "J", "list view")
	}
	if p.answer.Action != "" {
		addResultKey(a, s, "again", "N", "run again")
	}
	if _, name := p.home(s); name != "" {
		addResultKey(a, s, "home", "O", "all on "+name)
	}
	a.Keys = append(a.Keys, [2]string{"esc", "back"})
	return a
}

func (p *Page) aboutRow(r row, s page.Snapshot) *page.About {
	line, tone := "Result item", "cyan"
	if r.isGone() {
		line, tone = "Record no longer exists", "muted"
	}
	a := &page.About{
		Title: cmp.Or(r.name(), p.answer.Title, "Result"),
		Line:  line,
		Color: tone,
	}
	p.appendAnswerFacts(a)
	if part := r.partName(); part != "" {
		a.Facts = append(a.Facts, [2]string{"Part", part})
	}
	if p.answer.Action != "" {
		addResultKey(a, s, "again", "N", "run again")
	}
	a.Keys = append(a.Keys, [2]string{"esc", "back"})
	return a
}

func (p *Page) aboutEmpty(s page.Snapshot) *page.About {
	line := "No action result yet"
	if p.ran {
		if q := strings.TrimSpace(p.search.Text()); q != "" {
			line = "No rows match filter"
		} else {
			line = "Empty result"
		}
	}
	a := &page.About{
		Title: cmp.Or(p.answer.Title, "Result"),
		Line:  line,
		Color: "muted",
	}
	if p.ran {
		p.appendAnswerFacts(a)
		if q := strings.TrimSpace(p.search.Text()); q != "" {
			a.Facts = append(a.Facts, [2]string{"Filter", q})
		}
		if p.answer.Action != "" {
			addResultKey(a, s, "again", "N", "run again")
		}
	}
	a.Keys = append(a.Keys, [2]string{"esc", "back"})
	return a
}

func (p *Page) appendAnswerFacts(a *page.About) {
	if p.answer.Action != "" {
		a.Facts = append(a.Facts, [2]string{"Action", p.answer.Action})
	}
	if k := p.body.kind(); k != "" {
		a.Facts = append(a.Facts, [2]string{"Noun", k})
	}
	if !p.answer.At.IsZero() {
		a.Facts = append(a.Facts, [2]string{"Ran", p.answer.At.Local().Format("15:04:05")})
	}
	if len(p.answer.Values) > 0 {
		parts := make([]string, 0, len(p.answer.Values))
		for _, v := range p.answer.Values {
			parts = append(parts, v.Label+": "+v.Text)
		}
		a.Facts = append(a.Facts, [2]string{"Values", strings.Join(parts, " · ")})
	}
	if len(p.answer.Warnings) > 0 {
		a.Facts = append(a.Facts, [2]string{"Warnings", fmt.Sprintf("%d", len(p.answer.Warnings))})
	}
}

func addResultKey(a *page.About, s page.Snapshot, cmd, fallback, label string) {
	if k := page.CommandKey(s, "result", cmd, 0, fallback); k != "" {
		a.Keys = append(a.Keys, [2]string{k, label})
	}
}
