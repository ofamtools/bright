package checklists

import (
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// Fold collapses or expands a checklist item's subtree (toggle, collapse, expand, collapse_all, expand_all).
func Fold(state, itemID string) page.Intent {
	if state == "" {
		state = "toggle"
	}
	return page.Command{Name: "fold:" + state, Arg: itemID}
}

func (p *Page) isCollapsed(id string) bool { return !p.items.Open(id) }

func (p *Page) setCollapsed(id string, on bool) { p.items.SetOpen(id, !on) }

// expandAncestors opens what an item is in.
func (p *Page) expandAncestors(id string, s page.Snapshot) {
	_, rows := p.tree(s)
	for i := rowOf(rows, id); i >= 0; i = rows[i].under - 1 {
		if rows[i].rec.ID != id {
			p.setCollapsed(rows[i].rec.ID, false)
		}
	}
}

func rowOf(rows []row, id string) int {
	for i, r := range rows {
		if r.rec.ID == id {
			return i
		}
	}
	return -1
}

func subitemWord(n int) string {
	if n == 1 {
		return "item"
	}
	return "items"
}

func (p *Page) fold(state, itemID string, active domain.Record, s page.Snapshot) []page.Effect {
	if !s.Flag("ui.checklists_tree_folding", true) {
		return status("Checklist tree folding is disabled (ui.checklists_tree_folding)")
	}
	cur := p.itemAtCursor(p.visibleItems(s)).ID
	_, rows := p.tree(s)
	if rowOf(rows, itemID) >= 0 {
		cur = itemID
	}
	at := rowOf(rows, cur)
	pick := func(id string) {
		if i := indexOf(p.visibleItems(s), id); i >= 0 {
			p.items.Select(i)
		}
	}
	n := 0
	switch {
	case state == "collapse_all":
		for _, r := range rows {
			if r.nested > 0 {
				p.setCollapsed(r.rec.ID, true)
				n++
			}
		}
		if n == 0 {
			return status("No checklist subtrees to collapse")
		}
		pick(rows[rows[at].root-1].rec.ID)
		return status("Collapsed all checklist trees (%d)", n)
	case state == "expand_all":
		for _, it := range p.allItemsFor(active, s) {
			if p.isCollapsed(it.ID) {
				p.setCollapsed(it.ID, false)
				n++
			}
		}
		pick(cur)
		if n == 0 {
			return status("All checklist trees already expanded")
		}
		return status("Expanded all checklist trees (%d)", n)
	case at < 0:
		return nil
	}
	r, closed := rows[at], p.isCollapsed(cur)
	if state == "expand" || state != "collapse" && closed && r.nested > 0 {
		switch {
		case r.nested == 0:
			return status("No nested items to expand")
		case !closed:
			return status("%s already expanded", ItemTitle(r.rec))
		}
		p.setCollapsed(cur, false)
		pick(cur)
		return status("Expanded %s (%d %s)", ItemTitle(r.rec), r.nested, subitemWord(r.nested))
	}
	switch { // one that has nothing to close closes what it is in
	case r.nested > 0 && !closed:
	case r.under > 0:
		r = rows[r.under-1]
	case r.nested > 0:
		return status("%s already collapsed", ItemTitle(r.rec))
	case state == "collapse":
		return status("No nested items to collapse")
	default:
		return status("No nested items to fold")
	}
	p.setCollapsed(r.rec.ID, true)
	pick(r.rec.ID)
	return status("Collapsed %s (%d %s hidden)", ItemTitle(r.rec), r.nested, subitemWord(r.nested))
}
