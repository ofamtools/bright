package feed

import (
	"encoding/json"
	"slices"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/list"
)

type kept struct {
	Unread    bool              `json:"unread,omitempty"`
	Starred   bool              `json:"starred,omitempty"`
	Active    bool              `json:"active,omitempty"`
	Live      *bool             `json:"live,omitempty"` // nil follows the setting
	Task      bool              `json:"task,omitempty"`
	Signals   bool              `json:"signals,omitempty"`
	Composing bool              `json:"composing,omitempty"`
	Shown     domain.Ref        `json:"shown"`
	Row       list.Kept         `json:"row"`
	Expanded  map[string]bool   `json:"expanded,omitempty"`
	Views     map[string]int    `json:"views,omitempty"`
	Turns     map[string]string `json:"turns,omitempty"` // the turn that the card of a pane was paged to
	Promoted  map[string]string `json:"promoted,omitempty"`
	Column    string            `json:"column,omitempty"`
	Extra     int               `json:"extra,omitempty"`
}

// listed are the rows of the page as it is now, by a name that stays when a new turn comes in.
func (p *Page) listed(s page.Snapshot) (n int, id func(int) string) {
	if p.signalsView {
		all := p.signalRecords(s)
		return len(all), func(i int) string { return all[i].Ref().String() }
	}
	turns := p.filteredTurns(s)
	return len(turns), func(i int) string { return cardViewKey(turns[i]) }
}

func (p *Page) Keep(s page.Snapshot) any {
	k := kept{
		Unread: p.unreadOnly, Starred: p.starredOnly, Active: p.activeOnly, Task: p.taskOnly, Signals: p.signalsView,
		Composing: p.composing, Shown: p.shown, Expanded: p.expanded, Views: p.cardViews, Promoted: p.promotedChild,
		Column: sideFocusLabel(p.colFocus), Extra: p.extraIdx, Turns: map[string]string{},
	}
	if p.liveInit {
		k.Live = &p.liveOnly
	}
	for pane, at := range p.paneTurnIdx {
		if group := p.turnGroups(s).of(pane); at > 0 && at < len(group) {
			k.Turns[pane] = group[at].ID
		}
	}
	top := p.scroll
	if p.signalsView {
		top = p.signalsHost.Facts(s).Cursor.ViewTop
	}
	var rows list.List
	n, id := p.listed(s)
	rows.Return(list.Kept{At: p.cursor, Top: top}, n, nil)
	k.Row = rows.Keep(n, id)
	return k
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k kept
	if !page.ReadKept(raw, &k) {
		return
	}
	p.unreadOnly, p.starredOnly, p.activeOnly, p.taskOnly, p.signalsView = k.Unread, k.Starred, k.Active, k.Task, k.Signals
	p.composing, p.shown = k.Composing, k.Shown
	if k.Live != nil {
		p.liveOnly, p.liveInit = *k.Live, true
	}
	for id, on := range k.Expanded {
		p.setExpanded(id, on)
	}
	for key, view := range k.Views {
		p.cardViews[key] = view
	}
	for pane, child := range k.Promoted {
		p.promotedChild[pane] = child
	}
	if _, ok := page.Background(s); ok {
		p.resume = &k
		p.signalKey = ""
		return
	}
	p.restoreRows(k, s)
}

func (p *Page) restoreRows(k kept, s page.Snapshot) {
	for pane, turn := range k.Turns {
		group := p.turnGroups(s).of(pane)
		if at := slices.IndexFunc(group, func(t domain.Record) bool { return t.ID == turn }); at > 0 {
			p.paneTurnIdx[pane] = at
		}
	}
	var rows list.List
	n, id := p.listed(s)
	rows.Return(k.Row, n, id)
	p.cursor, p.scroll = rows.At(n), rows.Top()
	if sigRaw, err := json.Marshal(struct {
		Row list.Kept `json:"row"`
	}{Row: list.Kept{At: p.cursor, Top: p.scroll}}); err == nil {
		p.signalsHost.Resume(sigRaw, s)
	}
	if n == 0 || id(p.cursor) != k.Row.ID {
		return // another card: the panes beside it are others, too
	}
	for _, col := range []int{colShell, colExtra} {
		if sideFocusLabel(col) == k.Column {
			p.colFocus, p.extraIdx = col, max(0, k.Extra)
		}
	}
}

type keptCard struct {
	View   int  `json:"view,omitempty"`
	Scroll int  `json:"scroll,omitempty"`
	End    bool `json:"end,omitempty"`
	Shell  bool `json:"shell,omitempty"`
	Zoom   bool `json:"zoom,omitempty"`
}

// Keep is how the open card is read. The shell opens it on its record again.
func (m *Card) Keep(page.Snapshot) any {
	return keptCard{View: m.view, Scroll: m.scroll, End: m.atEnd, Shell: m.focusShell, Zoom: m.zoom}
}

func (m *Card) Resume(raw json.RawMessage, _ page.Snapshot) {
	var k keptCard
	if !page.ReadKept(raw, &k) || k.View < 0 || k.View >= expandedViewCount {
		return
	}
	m.view, m.scroll, m.atEnd, m.focusShell, m.zoom = k.View, max(0, k.Scroll), k.End, k.Shell, k.Zoom
}
