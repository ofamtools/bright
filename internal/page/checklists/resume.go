package checklists

import (
	"encoding/json"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
)

type keptEdit struct {
	What    editMode `json:"what"`
	ID      string   `json:"id"`
	Created bool     `json:"created,omitempty"`
	Saved   string   `json:"saved,omitempty"`
	Text    string   `json:"text"`
	Caret   int      `json:"caret"`
}

type kept struct {
	OnLists bool      `json:"onLists,omitempty"`
	List    string    `json:"list,omitempty"`
	Lists   list.Kept `json:"lists"`
	Item    list.Kept `json:"item"`
	Edit    *keptEdit `json:"edit,omitempty"`
}

func recordID(rows []domain.Record) func(int) string {
	return func(i int) string { return rows[i].ID }
}

func (p *Page) Keep(s page.Snapshot) any {
	lists := p.visibleLists(s)
	active, _ := p.activeList(lists)
	items := p.itemsFor(active, s)
	k := kept{
		OnLists: p.listsFocus, List: p.selectedListID,
		Lists: p.listCursor.Keep(len(lists), recordID(lists)), Item: p.itemCursor.Keep(len(items), recordID(items)),
	}
	if p.editing != editNone {
		k.Edit = &keptEdit{p.editing, p.editID, p.editCreated, p.editSaved, p.editBuf.String(), p.editBuf.Cursor()}
	}
	return k
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k kept
	if !page.ReadKept(raw, &k) {
		return
	}
	lists := p.visibleLists(s)
	p.listsFocus, p.selectedListID = k.OnLists, k.List
	p.listCursor.Return(k.Lists, len(lists), recordID(lists))
	active, _ := p.activeList(lists)
	items := p.itemsFor(active, s)
	p.itemCursor.Return(k.Item, len(items), recordID(items))
	if e := k.Edit; e != nil && e.What > editNone && e.What <= editItemText {
		p.editing, p.editID, p.editCreated, p.editSaved = e.What, e.ID, e.Created, e.Saved
		p.editBuf.Set(e.Text)
		p.editBuf.SetCursor(e.Caret)
	}
}
