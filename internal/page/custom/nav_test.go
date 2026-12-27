package custom

import (
	"testing"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
)

func TestTheNavTemplateListsTheHeadingsOfAPage(t *testing.T) {
	body := "# One\n\na\n\n## Two\n\nb\n\n# Three\n\nc"
	s := data{pages: map[string]domain.Record{
		"nav":   doc("nav", map[string]any{"body": body, "template": "nav"}),
		"stack": doc("stack", map[string]any{"body": body}),
	}}
	p := &Page{}
	p.Do(page.Show{Record: s.pages["nav"]}, s)
	p.Do(page.Settle{W: 100, H: 30}, s)
	if f := p.Facts(s); f.Extra["inNav"] != "true" || f.Cursor.Size != 3 {
		t.Fatalf("the list must have the focus: %v %+v", f.Extra, f.Cursor)
	}
	p.Do(page.Select{Index: 2}, s)
	p.Do(page.Command{Name: "open"}, s)
	f := p.Facts(s)
	rec, _ := p.open(s)
	if lines := p.lines(rec, p.width, render.Palette{}, s); f.Extra["inNav"] != "" || lines[f.Cursor.At].nav != "Three" {
		t.Fatalf("enter must go to the text of Three: %v %+v", f.Extra, f.Cursor)
	}
	p.Do(page.Column{Step: -1}, s)
	if f := p.Facts(s); f.Extra["inNav"] != "true" || f.Cursor.At != 2 {
		t.Fatalf("h must go back to the list: %v %+v", f.Extra, f.Cursor)
	}
	p.Do(page.Show{Record: s.pages["stack"]}, s)
	p.Do(page.Settle{W: 100, H: 30}, s)
	if f := p.Facts(s); f.Extra["inNav"]+f.Extra["hubFocus"] != "" || p.width != 96 {
		t.Fatalf("without the template it is one column: %v, %d wide", f.Extra, p.width)
	}
}
