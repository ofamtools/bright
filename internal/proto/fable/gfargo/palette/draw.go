package palette

import (
	"strconv"

	"ofam.dev/mabuchii/internal/proto/fable/gfargo/keys"
	"ofam.dev/mabuchii/internal/proto/fable/gfargo/sheet"
	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/o-term/vt"
)

var docColumns = []sheet.Col{
	{Title: "TITLE", Min: 24},
	{Title: "KIND", W: 8},
	{Title: "TASK", W: 5, Drop: 2},
	{Title: "LINES", W: 5, Right: true, Drop: 3},
	{Title: "AGE", W: 4, Right: true, Drop: 1},
}

var sortedColumn = [sortCount]int{-1, 0, 4}

func (v *view) Draw(p kit.Pen) {
	c := p.Pal()
	docs := v.ordered()
	at := v.cur.At(len(docs))
	note := ""
	if len(docs) > 0 {
		note = strconv.Itoa(at+1) + "/" + strconv.Itoa(len(docs))
	}
	sheet.Address(p, sheet.Cell{Text: note, FG: c.TextDim}, "bright", "docs")

	body := p.Sub(0, 2, p.W(), p.H()-3)
	if len(docs) == 0 {
		body.Put(1, 1, "No docs left in this project.", c.Text)
		if len(v.undo) > 0 {
			body.Put(1, 2, "u  bring back the last archived doc", c.TextDim)
		} else {
			body.Put(1, 2, "Deleted docs are gone; nothing is left to bring back.", c.TextDim)
		}
	} else {
		lay := sheet.Fit(docColumns, body.W())
		lay.Head(body, 0, sortedColumn[v.sort], false)
		rows := body.Sub(0, 1, body.W(), body.H()-1)
		from, to := v.cur.Window(len(docs), rows.H())
		for i := from; i < to; i++ {
			d := docs[i].rec
			// Behind a dialog the rows go quiet and the selection is a plain band.
			ink := c.Text
			if v.dialog != none {
				ink = c.TextDim
			}
			row := rows.Sub(0, i-from, rows.W(), 1)
			if i == at {
				row = rows.Select(i-from, v.dialog == none)
			}
			lay.Row(row, 0, []sheet.Cell{
				{Text: d.Title, FG: ink}, {Text: d.Kind, FG: c.TextDim}, {Text: d.Task, FG: c.TextDim},
				{Text: strconv.Itoa(d.Lines), FG: c.TextDim}, {Text: sheet.Ago(d.Mins), FG: c.TextDim},
			})
		}
	}
	v.toast.Draw(p.Sub(1, p.H()-1, p.W()-2, 1), 0, 0, p.W()-2)

	// A dialog takes 70% of the width, between 30 and 64 columns, never all of it.
	w := kit.Clamp(p.W()*7/10, 30, 64)
	switch v.dialog {
	case commands:
		v.drawCommands(p, w)
	case archiveAsk:
		in, y := say(p, w, "Archive", 2, text{"Archive \"" + v.doc().rec.Title + "\"?", c.Text}, text{"u brings it back.", c.TextDim})
		in.Bold(0, y+1, "[y/N]", c.Text)
	case deleteAsk:
		in, y := say(p, w, "Delete for good", v.fieldRows(w, notNamed(v.doc().rec)),
			text{"\"" + v.doc().rec.Title + "\" will be gone. This has no undo.", c.Text})
		v.field(in, y+1, "Type "+slug(v.doc().rec)+" to delete it:")
	case renameAsk:
		in, y := say(p, w, "Rename", v.fieldRows(w, noTitle))
		v.field(in, y, "New title:")
	}
	if v.board.HelpOpen() {
		v.board.DrawHelp(p)
	}
}

type text struct {
	s  string
	fg vt.Color
}

// say opens a dialog just tall enough for its wrapped text plus extra rows,
// and returns the inside and the first free row.
func say(p kit.Pen, w int, title string, extra int, texts ...text) (kit.Pen, int) {
	var lines []text
	for _, t := range texts {
		for _, l := range sheet.Wrap(t.s, w-4) {
			lines = append(lines, text{l, t.fg})
		}
	}
	in := p.Modal(w, len(lines)+extra+2, title)
	for y, l := range lines {
		in.Put(0, y, l.s, l.fg)
	}
	return in, len(lines)
}

// fieldRows is the height of a dialog's field: a blank row, the question, the
// input, and room for its error, so the dialog does not grow when one shows.
func (v *view) fieldRows(w int, worst string) int {
	return 3 + len(sheet.Wrap("✗ "+worst, w-4))
}

// field is the text field of a dialog, with its error under it.
func (v *view) field(p kit.Pen, y int, ask string) {
	c := p.Pal()
	p.Put(0, y, ask, c.TextDim)
	p.Put(0, y+1, ">", p.Focus())
	v.entry.Draw(p, 2, y+1, p.W()-2, true, "")
	if v.wrong != "" {
		for i, l := range sheet.Wrap("✗ "+v.wrong, p.W()) {
			p.Put(0, y+2+i, l, c.Rose)
		}
	}
}

func (v *view) drawCommands(p kit.Pen, w int) {
	c := p.Pal()
	found := v.found()
	at := v.pick.At(len(found))
	// Room for the two lines of the empty state, also when few commands work.
	all := len(v.all())
	in := p.Modal(w, min(max(all, 2)+4, p.H()-1), "Commands")
	in.Bold(0, 0, ":", in.Focus())
	tally := strconv.Itoa(len(found)) + " found"
	v.query.Draw(in, 2, 0, in.W()-kit.Width(tally)-3, true, "type to find a command")
	in.Right(0, 0, in.W(), tally, c.TextDim)
	list := in.Sub(0, 2, in.W(), in.H()-2)
	if all == 0 {
		list.Put(0, 0, "No commands available here.", c.Text)
		list.Put(0, 1, "esc  back to the list", c.TextDim)
		return
	}
	if len(found) == 0 {
		list.Put(0, 0, "No command matches \""+v.query.Text()+"\".", c.Text)
		list.Put(0, 1, "backspace  widen the search", c.TextDim)
		return
	}
	keyW := 1
	for _, b := range found {
		keyW = max(keyW, kit.Width(b.Keys))
	}
	lay := sheet.Fit([]sheet.Col{{Min: 12}, {W: keyW, Right: true}}, list.W())
	from, to := v.pick.Window(len(found), list.H())
	for i := from; i < to; i++ {
		row := list.Sub(0, i-from, list.W(), 1)
		if i == at {
			row = list.Select(i-from, true)
		}
		name := sheet.Cell{Text: keys.Name(found[i]), FG: c.Text}
		if a, b, ok := sheet.Match(v.query.Text(), name.Text); ok {
			name.Mark = [2]int{a, b}
		}
		lay.Row(row, 0, []sheet.Cell{name, {Text: found[i].Keys, FG: c.TextDim}})
	}
}
