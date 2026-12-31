package checklists

import (
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/refpill"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// inside draws one panel on its canvas in the frame, syncing panel size if it changed.
func (p *Page) inside(panel **declarative.Host) declarative.Painter {
	return func(at declarative.Place) {
		if w, h := (*panel).Size(); w != at.Rect.W || h != at.Rect.H {
			(*panel).Do(page.Settle{W: at.Rect.W, H: at.Rect.H, Scrolloff: p.scrolloff}, at.Snapshot)
		}
		c := at.Canvas
		c.Area = at.Rect
		(*panel).Draw(c, at.Snapshot)
	}
}

func checklistsSidebarHints(s page.Snapshot, withL bool) string {
	ck := func(cmd, fb string) string { return page.CommandKey(s, "checklists", cmd, 0, fb) }
	itemsKeys := []string{ck("focus_items", "enter")}
	if withL {
		itemsKeys = append(itemsKeys, "l")
	}
	return page.JoinHints(
		page.Hint("new", ck("new_list", "N")),
		page.Hint("rename", ck("rename_list", "r")),
		page.Hint("states", ck("edit_states", "S")),
		page.Hint("items", itemsKeys...),
	)
}

func checklistsItemsHints(s page.Snapshot, narrow bool) string {
	ck := func(cmd string, step int, fb string) string { return page.CommandKey(s, "checklists", cmd, step, fb) }
	indent := page.Hint("indent", ck("indent_item", 0, "tab"), ck("outdent_item", 0, "S-tab"))
	if narrow {
		indent = page.Hint("indent", ck("indent_item", 0, "tab"))
	}
	parts := []string{
		page.Hint("item", ck("insert_item_below", 0, "o")),
		indent,
		page.Hint("cycle", ck("cycle_state", 1, "space")),
		page.Hint("fold", "za"),
		page.Hint("states", ck("edit_states", 0, "S")),
	}
	if narrow {
		parts = append(parts, page.Hint("lists", "h"))
	}
	return page.JoinHints(parts...)
}

// drawHints draws the dots of the list on the right of the first line, and the keys in what is left.
func (p *Page) drawHints(at declarative.Place) {
	c, s, x, end := at.Canvas, at.Snapshot, at.Rect.X, at.Rect.X+at.Rect.W
	lists := p.visibleLists(s)
	ck := func(cmd string, step int, fb string) string { return page.CommandKey(s, "checklists", cmd, step, fb) }
	hints := page.JoinHints(
		page.Hint("new list", ck("new_list", 0, "N")),
		page.Hint("states", ck("edit_states", 0, "S")),
		page.Hint("item", ck("insert_item_below", 0, "o")),
		page.Hint("indent", ck("indent_item", 0, "tab"), ck("outdent_item", 0, "S-tab")),
		page.Hint("cycle", ck("cycle_state", 1, "space")),
		page.Hint("fold", "za"),
		page.Hint("panel", "h", "l"),
	)
	if c.Area.W < 64 || !s.Flag("ui.checklists_split", true) {
		if hints = checklistsItemsHints(s, true); p.isListsFocused(lists) {
			hints = checklistsSidebarHints(s, true)
		}
	}
	if active, ok := p.activeList(lists); ok {
		end = page.DrawRightDots(c.Screen, x+12, end, at.Rect.Y, active, at.Back, c.Palette, s)
	}
	c.Screen.DrawTruncated(x, at.Rect.Y, end-x, hints, at.Fore, at.Back, at.Attrs)
}

// drawField draws the first line of the text that is edited, with the caret.
func (p *Page) drawField(at declarative.Place) {
	scr, r := at.Canvas.Screen, at.Rect
	lines, _, col := render.WrapCells(p.editBuf.String(), p.editBuf.Cursor(), max(1, r.W))
	scr.DrawText(r.X, r.Y, r.W, append(lines, "")[0], at.Canvas.Palette.Emerald, at.Back, vt.AttrBold)
	scr.SetCursor(r.X+min(col, max(r.W-1, 0)), r.Y, true)
}

// drawStates draws the field for the states behind its label, one cell wide at least.
func (p *Page) drawStates(at declarative.Place) {
	end := at.Rect.X + at.Rect.W
	at.Rect.X = at.Canvas.Screen.DrawText(at.Rect.X, at.Rect.Y, at.Rect.W, "States (comma-separated): ", at.Fore, at.Back, at.Attrs)
	at.Rect.W = max(1, end-at.Rect.X)
	p.drawField(at)
}

// drawTitle draws the name of a list with its dots, or the field to change it.
func (p *Page) drawTitle(at declarative.Place) {
	scr, pal, r, rec := at.Canvas.Screen, at.Canvas.Palette, at.Rect, p.lists.Record(at.Line)
	switch editing := p.editing == editListTitle && p.editID == rec.ID && at.Canvas.Live; {
	case editing && p.editBuf.Len() == 0:
		scr.DrawTruncated(r.X, r.Y, r.W, untitledChecklistLabel, pal.Muted, at.Back, vt.AttrItalic)
		scr.SetCursor(r.X, r.Y, true)
	case editing:
		p.drawField(at)
	default:
		end := page.DrawRightDots(scr, r.X+8, r.X+r.W, r.Y, rec, at.Back, pal, at.Snapshot)
		scr.DrawTruncated(r.X, r.Y, max(4, end-r.X), ChecklistTitle(rec), at.Fore, at.Back, at.Attrs)
	}
}

// drawText draws the lines of an item: its text with the pills in it, or what is edited with the caret.
func (p *Page) drawText(at declarative.Place, l look, r row) {
	scr, pal, x := at.Canvas.Screen, at.Canvas.Palette, at.Rect.X
	editing := p.editing == editItemText && p.editID == r.rec.ID && at.Canvas.Live
	lines, cut, more := textOf(l, r, at.Active)
	caret, col := 0, 0
	if editing {
		lines, caret, col = render.WrapCells(p.editBuf.String(), p.editBuf.Cursor(), r.editW)
	}
	for i, line := range lines {
		y := at.Rect.Y + i
		if y < at.Clip.Y || y >= at.Clip.Y+at.Clip.H {
			continue
		}
		switch {
		case editing:
			scr.DrawText(x, y, r.editW, line, pal.Emerald, at.Back, vt.AttrBold)
			if i == caret {
				scr.SetCursor(x+min(col, r.editW-1), y, true)
			}
		case more && i == len(lines)-1:
			scr.DrawTruncated(x, y, r.textW, line, pal.Muted, at.Back, vt.AttrItalic)
		case refpill.Has(line):
			look := refpill.Look{FG: at.Fore, BG: at.Back, Attrs: at.Attrs, Live: at.Active, Cut: cut, Scope: "page"}
			l.pills.Draw(scr, x, y, r.textW, line, look, pal)
		case cut:
			scr.DrawTruncated(x, y, r.textW, line, at.Fore, at.Back, at.Attrs)
		default:
			scr.DrawText(x, y, r.textW, line, at.Fore, at.Back, at.Attrs)
		}
	}
}
