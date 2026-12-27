package checklists

import (
	"encoding/json"
	"maps"
	"slices"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
)

type keptEdit struct {
	What    editMode `json:"what"`
	ID      string   `json:"id"`
	Created bool     `json:"created,omitempty"`
	Saved   string   `json:"saved,omitempty"`
	Title   bool     `json:"title,omitempty"` // the item has a title of its own, which stays
	Text    string   `json:"text"`
	Caret   int      `json:"caret"`
}

type kept struct {
	OnLists bool      `json:"onLists,omitempty"`
	Folded  []string  `json:"folded,omitempty"`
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
		OnLists: p.listsFocus, Folded: slices.Sorted(maps.Keys(p.collapsed)), List: p.selectedListID,
		Lists: p.listCursor.Keep(len(lists), recordID(lists)), Item: p.itemCursor.Keep(len(items), recordID(items)),
	}
	if p.editing != editNone {
		k.Edit = &keptEdit{p.editing, p.editID, p.editCreated, p.editSaved, p.keepTitle, p.editBuf.String(), p.editBuf.Cursor()}
	}
	return k
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k kept
	if !page.ReadKept(raw, &k) {
		return
	}
	for _, id := range k.Folded {
		p.setCollapsed(id, true)
	}
	lists := p.visibleLists(s)
	p.listsFocus, p.selectedListID = k.OnLists, k.List
	p.listCursor.Return(k.Lists, len(lists), recordID(lists))
	if e := k.Edit; e != nil && e.What > editNone && e.What <= editItemText {
		p.editing, p.editID, p.editCreated, p.editSaved, p.keepTitle = e.What, e.ID, e.Created, e.Saved, e.Title
		p.editBuf.Set(e.Text)
		p.editBuf.SetCursor(e.Caret)
	}
	active, _ := p.activeList(lists)
	items := p.itemsFor(active, s) // an open editor has a say in which rows show
	p.itemCursor.Return(k.Item, len(items), recordID(items))
}
