package astra

import (
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/o-edit/textedit"
)

func folioSet() proto.Set {
	return set("tui-design-pageton", "Folio", "A quiet document workspace pairs generous margins with a fixed status strip, composable filters and explicit save states.", library, catalog, document, newDoc, archive, indexer)
}
func folio(c canvas, p palette, w, h int, title, state, info, hint string) int {
	x := max(3, (w-74)/2)
	c.title(x, 1, p.Text, title)
	y := h - 2
	r := c.strip(0, y, w, p.SurfaceHi)
	right := max(16, w-25)
	r.col(2, y, 12, p.Accent, state)
	r.col(16, y, right-18, p.TextDim, info)
	r.line(right, y, p.Text, hint)
	return x
}
func papers() []string {
	return []string{"Keyboard review", "Release checklist", "Replay notes", "Agent handoff", "Pane lifecycle", "Queue design", "Release notes", "Search shortcuts", "Replay fixtures", "Build policy", "Queue handoff", "Launch notes"}
}
func author(id int) string { return []string{"Mina", "Rui", "Lin", "Kai"}[id%4] }
func library() proto.Component {
	tabs := []string{"Recent", "Pinned", "Archive"}
	pos := [3]int{}
	pinned := []int{0, 3}
	tab := 0
	all := func() []int { return [][]int{{0, 1, 2, 3, 4}, pinned, nil}[tab] }
	return view{proto.KindPage, "Reading room", "Pin handoffs and browse collections without losing your place.", func(c canvas, p palette, w, h int) {
		ids := all()
		x := folio(c, p, w, h, "Bright    /    Documents", "Library", fmt.Sprintf("%d documents", len(ids)), "Tab  switch collection")
		for i, t := range tabs {
			col := x + 14*i
			active := choose(len(ids) == 0, p.Focus, p.Accent)
			c.line(col, 4, choose(tab == i, active, p.TextDim), t)
			if tab == i {
				c.line(col, 5, p.Accent, strings.Repeat("━", len(t)))
			}
		}
		if len(ids) == 0 {
			c.title(x, 8, p.Text, choose(tab == 1, "No pins yet", "Archive is empty"))
			c.line(x, 10, p.TextDim, choose(tab == 1, "Pin a document in Recent.", "Archived drafts will appear here."))
			return
		}
		wide := w >= 72
		for i, id := range ids {
			y := 7 + i*choose(h < 21 || !wide, 1, 2)
			r := c.pick(x-1, y, 30, i == pos[tab])
			r.col(x+2, y, 22, p.Text, papers()[id])
			if slices.Contains(pinned, id) {
				r.line(x+25, y, p.Accent, "★")
			}
		}
		id := ids[pos[tab]]
		col, y := x+34, 7
		if !wide {
			col = x
			y = 13
		}
		c.title(col, y, p.Text, "Preview")
		c.line(col, y+2, p.TextDim, author(id)+"    /    "+[]string{"Today", "Today", "Yesterday", "Mon", "Sun"}[id])
		c.line(col, y+4, p.Text, []string{"Reserve Esc for going back.", "Verify the signed build.", "Reproduce the resize timeout.", "Pass the open PR to Mina.", "Restore focus after reconnect."}[id])
		c.line(col, y+6, p.Accent, fmt.Sprintf("Linked to task %d", 42+id))
	}, func() (b bindings) {
		b.add("tab", "collection", cycle(&tab, 3))
		ids := all()
		b.browse(&pos[tab], len(ids))
		if len(ids) > 0 {
			id := ids[pos[tab]]
			at := slices.Index(pinned, id)
			b.add("p", choose(at < 0, "pin", "unpin"), func() {
				if at < 0 {
					pinned = append(pinned, id)
				} else {
					pinned = slices.Delete(pinned, at, at+1)
					pos[1] = min(pos[1], max(0, len(pinned)-1))
				}
			})
		}
		return
	}, nil}
}

func catalog() proto.Component {
	pos, order := 0, 0
	buf := textedit.New("")
	typing := false
	names := papers()
	ids := func() []int {
		var out []int
		for i, name := range names {
			match := true
			for _, term := range strings.Fields(strings.ToLower(strings.ReplaceAll(buf.String(), "+", " "))) {
				if !strings.Contains(strings.ToLower(name+" "+author(i)), term) {
					match = false
					break
				}
			}
			if match {
				out = append(out, i)
			}
		}
		if order != 0 {
			slices.SortStableFunc(out, func(a, b int) int { return strings.Compare(names[a], names[b]) * (3 - 2*order) })
		}
		return out
	}
	const page = 6
	return view{proto.KindList, "Document index", "Combine terms with +, sort titles and move between pages.", func(c canvas, p palette, w, h int) {
		rows := ids()
		start := pos / page * page
		end := min(start+page, len(rows))
		info := fmt.Sprintf("Rows %d–%d of %d", min(start+1, end), end, len(rows))
		x := folio(c, p, w, h, "Documents    /    Index", choose(typing, "Filter", "Browse"), info, choose(typing, "Enter  keep terms", "1  sort    /  filter"))
		c.line(x, 3, choose(typing, p.Focus, p.TextDim), "Filter")
		c.input(x+10, 3, w-x-12, p.Text, buf, typing)
		c.line(x+3, 5, p.TextDim, "Title "+[]string{"", "▲", "▼"}[order])
		c.line(x+36, 5, p.TextDim, "Author")
		if w >= 65 {
			c.line(x+52, 5, p.TextDim, "Revision")
		}
		for i, id := range rows[start:end] {
			y := 7 + i*choose(h < 21, 1, 2)
			r := c.pick(x, y, min(66, w-x-1), pos == start+i && !typing)
			r.col(x+3, y, 30, p.Text, names[id])
			r.col(x+36, y, 12, p.Text, author(id))
			if w >= 65 {
				r.line(x+52, y, p.TextDim, fmt.Sprintf("v%02d", 17-id))
			}
		}
		if len(rows) == 0 {
			c.title(x, 8, p.Text, "No matching documents")
			c.line(x, 10, p.TextDim, "Remove a term or clear the filter with Esc.")
		}
	}, func() (b bindings) {
		reset := func() { typing = false; buf.Clear(); pos = 0 }
		if typing {
			b.input(buf, "terms", func() { pos = 0 })
			b.add("enter", "keep", toggle(&typing))
			b.add("esc", "reset", reset)
			return
		}
		rows := ids()
		b.add("1", "sort", func() {
			order = (order + 1) % 3
			if len(rows) > 0 {
				pos = slices.Index(ids(), rows[pos])
			}
		})
		b.add("/", "filter", toggle(&typing))
		b.browse(&pos, len(rows))
		if pos/page > 0 {
			b.add("[", "previous page", func() { pos -= page })
		}
		if (pos/page+1)*page < len(rows) {
			b.add("]", "next page", func() { pos = min(pos+page, len(rows)-1) })
		}
		if buf.Len() > 0 {
			b.add("esc", "reset", reset)
		}
		return
	}, nil}
}

func document() proto.Component {
	section := 0
	notes := [3]bool{}
	revisions := false
	return view{proto.KindRecord, "Reading copy", "Move between sections, bookmark a paragraph and inspect its revision.", func(c canvas, p palette, w, h int) {
		x := folio(c, p, w, h, "Pane lifecycle", "Reading", fmt.Sprintf("Section %d of 3", section+1), choose(revisions, "Esc  return", "v  revision"))
		c.line(x, 3, p.TextDim, "Design note    /    v04    /    Mina")
		c.title(x, 6, p.Focus, []string{"01    Start", "02    Detach", "03    Resume"}[section]+choose(notes[section], "    ★", ""))
		body := [][2]string{{"A pane belongs to the task that opened it.", "Keep the task link when the title changes."}, {"Switching tabs leaves the agent running.", "Hold the last visible frame for the preview."}, {"Restore the cursor after the first full frame.", "Send pending input only after the prompt returns."}}
		for i, line := range body[section] {
			c.line(x+6, 9+i, p.Text, line)
		}
		if revisions {
			c.line(x+6, 13, p.Accent, "Revision 04   /   Lin")
			c.line(x+6, 15, p.TextDim, []string{"Explained task ownership.", "Added the tab switch case.", "Clarified input order."}[section])
		}
	}, func() (b bindings) {
		if revisions {
			b.add("esc", "return", toggle(&revisions))
			return
		}
		b.add("right", "next", cycle(&section, 3))
		b.add("left", "previous", func() { section = (section + 2) % 3 })
		b.add("b", choose(notes[section], "unmark", "bookmark"), toggle(&notes[section]))
		b.add("v", "revision", toggle(&revisions))
		return
	}, nil}
}

func newDoc() proto.Component {
	title := textedit.New("")
	pos, kind := 0, 0
	pin, invalid, review := false, false, false
	saved := ""
	kinds := []string{"Note", "Decision", "Handoff"}
	return view{proto.KindForm, "New document", "Choose a format, review the draft and explicitly save.", func(c canvas, p palette, w, h int) {
		x := folio(c, p, w, h, "Documents    /    Create", choose(review, "Review", "Draft"), choose(pin, "Pin to library", "Unpinned"), choose(review, "Enter  save", "Tab next   Ctrl+s save"))
		if review {
			c.title(x, 5, p.Text, title.String())
			c.line(x, 7, p.TextDim, kinds[kind]+choose(pin, "   ·   pinned", ""))
			c.title(x, 11, p.Focus, "› Save document")
			return
		}
		c.line(x, 4, p.TextDim, "Title *")
		r := c.pick(x, 5, min(w-x-2, 58), pos == 0)
		r.input(x+3, 5, min(w-x-6, 52), p.Text, title, pos == 0)
		if invalid {
			c.line(x+3, 6, p.Rose, "× Enter a title.")
		}
		c.line(x, 8, p.TextDim, "Format")
		r = c.pick(x, 9, min(w-x-2, 58), pos == 1)
		for i, k := range kinds {
			r.col(x+3+15*i, 9, 14, choose(i == kind, p.Accent, p.Text), choose(i == kind, "● ", "○ ")+k)
		}
		c.pick(x, 12, 25, pos == 2).line(x+3, 12, p.Text, choose(pin, "[x]", "[ ]")+" Pin to library")
		c.line(x, 15, p.Emerald, saved)
	}, func() (b bindings) {
		validate := func() bool {
			invalid = strings.TrimSpace(title.String()) == ""
			if invalid {
				pos = 0
				saved = ""
			}
			return !invalid
		}
		save := func() {
			if validate() {
				saved = "✓ Saved " + kinds[kind] + choose(pin, " and pinned", "") + "   ·   " + title.String()
				review = false
				title.Clear()
				pos = 0
			}
		}
		if review {
			b.add("enter", "save", save)
			b.add("esc", "edit", toggle(&review))
			return
		}
		switch pos {
		case 0:
			b.input(title, "title", func() { invalid = false; saved = "" })
		case 1:
			b.add("right/space", "format", cycle(&kind, 3))
			b.add("left", "previous", func() { kind = (kind + 2) % 3 })
		case 2:
			b.add("space", "pin", toggle(&pin))
		}
		b.add("tab", "next", cycle(&pos, 3))
		b.add("backtab", "prev", func() { pos = (pos + 2) % 3 })
		if pos == 2 {
			b.add("enter", "review", func() { review = validate() })
		} else {
			b.add("enter", "next", cycle(&pos, 3))
		}
		b.add("ctrl+s", "save", save)
		return
	}, nil}
}
func archive() proto.Component {
	open, confirm, archived := true, false, false
	return view{proto.KindOverlay, "Archive draft", "Check the destination before moving a draft out of Recent.", func(c canvas, p palette, w, h int) {
		x := folio(c, p, w, h, "Documents    /    Replay notes", choose(archived, "Archived", "Recent"), "Draft   ·   Lin", choose(open, "Esc  cancel", choose(archived, "Enter  restore", "Enter  archive")))
		if !open {
			c.title(x, 6, p.Focus, choose(archived, "› Restore to Recent", "› Archive draft"))
			return
		}
		x = max(2, (w-52)/2)
		y := max(2, (h-8)/2)
		for i := range 8 {
			r := c.strip(x, y+i, min(w-4, 52), p.SurfaceHi)
			switch i {
			case 1:
				r.title(x+3, y+i, p.Text, "Archive “Replay notes”?")
			case 3:
				r.line(x+3, y+i, p.TextDim, "Moves to Archive. Task 44 keeps its link.")
			case 6:
				for j, t := range []string{"Cancel", "Archive"} {
					col := x + 20 + j*14
					r.pick(col, y+i, 12, confirm == (j == 1)).line(col+2, y+i, p.Text, t)
				}
			}
		}
	}, func() (b bindings) {
		if !open {
			b.add("enter", choose(archived, "restore", "archive"), func() {
				if archived {
					archived = false
				} else {
					open = true
					confirm = false
				}
			})
			return
		}
		b.add("tab/left/right", "choose", toggle(&confirm))
		b.add("enter", "accept", func() { archived = confirm; open = false })
		b.add("esc", "cancel", func() { open = false })
		return
	}, nil}
}
func indexer() proto.Component {
	count, beat := 0, 0
	skipped, cancel := false, false
	failed := func() bool { return count == 4 && !skipped && !cancel }
	return view{proto.KindFeedback, "Rebuild index", "Resolve a missing document and inspect the indexing receipt.", func(c canvas, p palette, w, h int) {
		done := count == len(papers())
		state, hint := "Indexing", "Esc  stop"
		switch {
		case failed():
			state, hint = "Needs input", "r  retry    s  skip"
		case cancel:
			state, hint = "Stopped", "Enter  resume"
		case done:
			state, hint = "Complete", "Enter  rebuild"
		}
		x := folio(c, p, w, h, "Documents    /    Search", state, "Local index", hint)
		c.title(x, 5, p.Text, fmt.Sprintf("%02d   /   %02d documents processed", count, len(papers())))
		meter(c, x, 7, min(48, w-x-2), count, len(papers()), p.Accent, p.Muted)
		switch {
		case failed():
			c.line(x, 10, p.Rose, "× Pane lifecycle is unavailable.")
			c.line(x, 12, p.Focus, "› Retry or skip this document")
		case cancel:
			c.line(x, 10, p.Focus, "› Resume where you stopped")
		case done:
			c.line(x, 10, p.Emerald, choose(skipped, "✓ 11 indexed   ·   1 skipped", "✓ All documents indexed"))
			c.line(x, 12, p.Focus, "› Rebuild")
		default:
			c.line(x, 10, p.TextDim, papers()[count])
			c.line(x, 12, p.Focus, "› Stop indexing")
		}
	}, func() (b bindings) {
		switch {
		case cancel:
			b.add("enter", "resume", toggle(&cancel))
		case count == len(papers()):
			b.add("enter", "rebuild", func() { count = 0; skipped = false })
		default:
			if failed() {
				b.add("r", "retry", func() { count++ })
				b.add("s", "skip", func() { skipped = true; count++ })
			}
			b.add("esc", "stop", func() { cancel = true })
		}
		return
	}, func() bool {
		if cancel || failed() || count == len(papers()) {
			return false
		}
		beat++
		if beat%4 != 0 {
			return false
		}
		count++
		return true
	}}
}
