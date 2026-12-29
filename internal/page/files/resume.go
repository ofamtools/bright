package files

import (
	"encoding/json"

	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/list"
)

type kept struct {
	Dir       string            `json:"dir"`
	PrevDir   string            `json:"prevDir,omitempty"`
	Focused   string            `json:"focused,omitempty"`
	Cursors   map[string]string `json:"cursors,omitempty"`
	Visited   []string          `json:"visited,omitempty"`
	Marked    []string          `json:"marked,omitempty"`
	Expanded  map[string]bool   `json:"expanded,omitempty"`
	Search    string            `json:"search,omitempty"`
	Sort      string            `json:"sort,omitempty"`
	Hidden    bool              `json:"hidden,omitempty"`
	Recursive bool              `json:"recursive,omitempty"`
	Scope     string            `json:"scope,omitempty"` // the scope whose folder this was
	Preview   int               `json:"preview,omitempty"`

	View      string    `json:"view,omitempty"` // empty follows the setting
	Region    string    `json:"region,omitempty"`
	Searching bool      `json:"searching,omitempty"`
	Row       list.Kept `json:"row"`
}

func (s *pickerState) keep() kept {
	return kept{
		Dir: s.dir, PrevDir: s.prevDir, Focused: s.focusedPath, Cursors: s.cursorByDir, Visited: s.visited, Marked: s.markedPaths(),
		Expanded: s.expanded, Search: s.searchText(), Sort: s.sort.label(), Hidden: s.showHidden, Recursive: s.recursive,
		Scope: s.alignedScopeID, Preview: s.previewScroll,
	}
}

func (s *pickerState) resume(k kept) {
	for order := range sortModeCount {
		if order.label() == k.Sort {
			s.sort = order
		}
	}
	s.showHidden, s.recursive, s.alignedScopeID = k.Hidden, k.Recursive, k.Scope
	for _, path := range k.Marked {
		s.marked[path] = true
	}
	for dir, path := range k.Cursors {
		s.cursorByDir[dir] = path
	}
	for dir, on := range k.Expanded {
		s.expanded[dir] = on
	}
	s.search.Return(k.Search)
	s.setDir(k.Dir, k.Focused)
	if s.dir != k.Dir {
		s.reloadDir() // that folder is gone, but the order is as it was
		return
	}
	s.prevDir, s.visited = k.PrevDir, k.Visited
	if k.Focused != "" {
		s.focusedPath = k.Focused // it can be deeper in the tree
	}
	s.refreshPreview()
	s.scrollPreview(k.Preview)
}

// Keep is the same for the page and the modal, except how the files are shown.
func (p *Page) Keep(page.Snapshot) any {
	k := p.st.keep()
	k.Region, k.Searching, k.Row = p.focusRegion, p.searching, p.cursor.Keep(0, nil)
	if p.protoChosen {
		k.View = p.PrototypeID()
	}
	return k
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k kept
	if !page.ReadKept(raw, &k) || k.Dir == "" {
		return
	}
	if at, ok := protoIndexByID(k.View); ok && k.View != "" {
		p.protoIdx, p.protoChosen = at, true
	}
	p.st.resume(k)
	p.focusRegion, p.searching = k.Region, k.Searching
	p.syncFromSnapshot(s)
	p.st.syncSelectionForProto(p.protoIdx, p.st.searchText())
	p.cursor.Return(k.Row, 0, nil)
	p.syncCursor()
}
