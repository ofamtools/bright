package checkouts

import (
	"encoding/json"
	"maps"
	"slices"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
)

type keptList struct {
	View   string          `json:"view,omitempty"`
	All    bool            `json:"all,omitempty"`
	Folded map[string]bool `json:"folded,omitempty"`
	Row    list.Kept       `json:"row"`
}

func treeID(rows []domain.WorkTree) func(int) string {
	return func(i int) string { return rows[i].ID }
}

func lineID(rows []line) func(int) string {
	return func(i int) string { return refOf(rows[i]).String() }
}

func (p *Trees) Keep(s page.Snapshot) any {
	k := keptList{View: treeViews[p.view].label, All: p.all, Row: p.back}
	if p.src.read() {
		rows := p.rows(s)
		k.Row = p.cursor.Keep(len(rows), treeID(rows))
	}
	return k
}

func (p *Trees) Resume(raw json.RawMessage, _ page.Snapshot) {
	var k keptList
	if !page.ReadKept(raw, &k) {
		return
	}
	for i, v := range treeViews {
		if v.label == k.View {
			p.view = i
		}
	}
	p.all, p.back = k.All, k.Row
}

func (p *Trees) goBack(s page.Snapshot) {
	if p.back != (list.Kept{}) && p.src.read() {
		rows := p.rows(s)
		p.cursor.Return(p.back, len(rows), treeID(rows))
		p.back = list.Kept{}
	}
}

func (p *Repos) Keep(s page.Snapshot) any {
	k := keptList{All: p.all, Folded: p.folded, Row: p.back}
	if p.src.read() {
		rows := p.rows(s)
		k.Row = p.cursor.Keep(len(rows), lineID(rows))
	}
	return k
}

func (p *Repos) Resume(raw json.RawMessage, _ page.Snapshot) {
	var k keptList
	if !page.ReadKept(raw, &k) {
		return
	}
	maps.Copy(p.folded, k.Folded)
	p.all, p.back = k.All, k.Row
}

func (p *Repos) goBack(s page.Snapshot) {
	if p.back != (list.Kept{}) && p.src.read() {
		rows := p.rows(s)
		p.cursor.Return(p.back, len(rows), lineID(rows))
		p.back = list.Kept{}
	}
}

type keptDirty struct {
	View  string    `json:"view"`
	Files list.Kept `json:"files"`
	Tree  string    `json:"tree,omitempty"` // the worktree that was open alone
	Away  bool      `json:"away,omitempty"`
	InOne list.Kept `json:"inOne"`
}

func (p *Dirty) Keep(s page.Snapshot) any {
	k := keptDirty{View: dirtyViews[p.view].label, Tree: p.one.ID, Away: p.away}
	if p.back != nil {
		k.Files, k.InOne, k.Tree, k.Away = p.back.Files, p.back.InOne, p.back.Tree, p.back.Away
		return k
	}
	k.Files = p.files.Keep(p.all(s, p.view))
	if p.alone() {
		k.InOne = p.inOne.Keep(p.rows(s))
	}
	return k
}

func (p *Dirty) Resume(raw json.RawMessage, _ page.Snapshot) {
	var k keptDirty
	if !page.ReadKept(raw, &k) {
		return
	}
	for i, v := range dirtyViews {
		if v.label == k.View {
			p.view = i
		}
	}
	p.back = &k
}

func (p *Dirty) goBack(s page.Snapshot) {
	to := *p.back
	p.back, p.search = nil, s.Search()
	p.files.GoBack(to.Files, p.all(s, p.view))
	if !slices.ContainsFunc(p.board.Trees, func(t domain.DirtyTree) bool { return t.WorktreeID == to.Tree }) {
		return
	}
	p.openTree(to.Tree, "", s)
	p.away = to.Away
	p.inOne.GoBack(to.InOne, p.rows(s))
}
