package show

import (
	"encoding/json"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
	"bright/internal/view"
)

type kept struct {
	Ref             domain.Ref        `json:"ref"`
	Stack           []domain.Ref      `json:"stack,omitempty"`
	StackOverrides  []string          `json:"stackOverrides,omitempty"`
	PrevPage        string            `json:"prevPage,omitempty"`
	OriginView      string            `json:"originView,omitempty"`
	ViewOverride    string            `json:"viewOverride,omitempty"`
	OriginOverrides map[string]string `json:"originOverrides,omitempty"`
	NounShowViews   map[string]string `json:"nounShowViews,omitempty"`
	Search          string            `json:"search,omitempty"`
	Row             list.Kept         `json:"row"`
}

func spotID(b view.Bound) func(int) string {
	spots := b.Spots()
	return func(i int) string {
		file, _, _ := spots[i].File()
		return spots[i].Record().Ref().String() + "\n" + spots[i].Property() + "\n" + spots[i].Opens().String() + "\n" + file.Path
	}
}

func (p *Page) Keep(s page.Snapshot) any {
	if p.ref.IsZero() {
		return nil
	}
	p.refresh(s)
	return kept{
		Ref: p.ref, Stack: p.stack, StackOverrides: p.stackOverrides, PrevPage: p.prevPage, OriginView: p.originView,
		ViewOverride: p.viewOverride, OriginOverrides: p.originOverrides, NounShowViews: p.nounShowViews,
		Search: p.search.Text(), Row: p.cursor.Keep(p.bound.Len(), spotID(p.bound)),
	}
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k kept
	if !page.ReadKept(raw, &k) || k.Ref.Kind == "" || k.Ref.ID == "" {
		return
	}
	p.ref, p.prevPage, p.originView, p.viewOverride = k.Ref, k.PrevPage, k.OriginView, k.ViewOverride
	if len(k.Stack) == len(k.StackOverrides) {
		p.stack, p.stackOverrides = k.Stack, k.StackOverrides
	}
	p.originOverrides, p.nounShowViews = k.OriginOverrides, k.NounShowViews
	p.search.Return(k.Search)
	p.refresh(s)
	p.cursor.Return(k.Row, p.bound.Len(), spotID(p.bound))
}
