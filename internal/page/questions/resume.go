package questions

import (
	"encoding/json"
	"maps"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/list"
)

type kept struct {
	Filter   string            `json:"filter"`
	OnGroups bool              `json:"onGroups,omitempty"`
	Group    list.Kept         `json:"group"`
	Item     list.Kept         `json:"item"`
	Drafts   map[string]string `json:"drafts,omitempty"`
	Editing  string            `json:"editing,omitempty"`
	Text     string            `json:"text,omitempty"`
	Caret    int               `json:"caret,omitempty"`
}

func (p *Page) Keep(s page.Snapshot) any {
	c := p.host.Facts(s).Cursor
	k := kept{
		Filter: p.filter, OnGroups: p.groupsFocus,
		Group:  list.Kept{At: c.At, Top: c.ViewTop},
		Item:   p.items.Keep(0, nil),
		Drafts: p.drafts,
	}
	if q, ok := p.focused(s); ok {
		k.Item.ID = q.ID
	}
	if p.editing {
		k.Editing, k.Text, k.Caret = p.editID, p.editor.String(), p.editor.Cursor()
	}
	return k
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k kept
	if !page.ReadKept(raw, &k) {
		return
	}
	if k.Filter != "" {
		p.filter = k.Filter
	}
	maps.Copy(p.drafts, k.Drafts)
	if groupRaw, err := json.Marshal(struct {
		Row list.Kept `json:"row"`
	}{Row: k.Group}); err == nil {
		p.host.Resume(groupRaw, s)
	}
	p.items.Return(k.Item, 0, nil)
	if k.Item.ID != "" {
		p.selectRecord(k.Item.ID, groupQuestions(p.filter, s), s)
	}
	p.groupsFocus = k.OnGroups
	if k.Editing == "" {
		return
	}
	if _, ok := s.Record(domain.Ref{Kind: "question", ID: k.Editing}); !ok {
		p.drafts[k.Editing] = k.Text
		return
	}
	p.editing, p.editID = true, k.Editing
	p.editor.Set(k.Text)
	p.editor.SetCursor(k.Caret)
}
