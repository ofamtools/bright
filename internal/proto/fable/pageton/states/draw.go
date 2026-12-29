package states

import (
	"strconv"

	"ofam.dev/mabuchii/internal/proto/fable/pageton/ui"
	"ofam.dev/mabuchii/internal/proto/kit"
)

var cols = []ui.Col{
	{Title: "", W: 1},
	{Title: "Document"},
	{Title: "Kind", W: 8, Drop: 50},
	{Title: "Task", W: 6, Drop: 66},
	{Title: "Lines", W: 6, Right: true, Drop: 58},
	{Title: "Synced", W: 12},
}

func (v *view) Draw(p kit.Pen) {
	body := ui.Shell(p, "Documents", "handoffs, designs, runbooks", v.status(), &v.toast)
	// The first two rows belong to the banner in every state, so the table never jumps.
	body = body.Sub(0, 0, min(body.W(), 96), body.H()) // a wider table only pulls its columns apart
	v.banner(body.Sub(0, 0, body.W(), 1))
	area := body.Sub(0, 2, body.W(), body.H()-2)
	switch {
	case v.phase == loading:
		v.skeleton(area)
	case len(v.docs) == 0 && v.gone != nil:
		ui.Empty(area, "No documents left", "You removed the last one.", "Press u to put it back, or s to load them again.")
	case len(v.docs) == 0:
		ui.Empty(area, "No documents here", "What agents write for you shows up in this list.", "Press s to load them again.")
	default:
		v.table(area)
	}
	v.help.Draw(p, "Documents", v.keys())
}

// banner is the one line that says what is going on, with the key that answers it.
func (v *view) banner(p kit.Pen) {
	c := p.Pal()
	n := len(v.docs)
	switch {
	case v.phase == waiting:
		x := p.Put(0, 0, "✗ Connection lost at ", c.Rose)
		x = p.Bold(x, 0, kit.Cut(v.docs[v.at].rec.Title, max(p.W()-x-34, 8)), c.Text)
		x = p.Put(x, 0, " · next try in "+strconv.Itoa((v.retry+9)/10)+"s", c.TextDim)
		p.Put(x, 0, " · r retries now", c.TextDim)
	case v.phase == syncing:
		x := p.Put(0, 0, "Syncing  ", c.Text)
		x = ui.Meter(p, x, 0, kit.Clamp(p.W()-40, 8, 28), float64(v.at)/float64(n), c.Cyan)
		p.Put(x, 0, "  "+strconv.Itoa(v.at*100/n)+"%  "+strconv.Itoa(v.at)+" of "+strconv.Itoa(n), c.TextDim)
	case v.phase == loading:
		p.Put(0, 0, "Loading the documents "+kit.Spinner(v.spin), c.Text)
	case v.gone != nil:
		x := p.Put(0, 0, "Removed ", c.Amber)
		x = p.Bold(x, 0, kit.Cut(v.gone.rec.Title, max(p.W()-x-24, 8)), c.Text)
		x = p.Put(x, 0, " · ", c.TextDim)
		x = p.Bold(x, 0, "u", c.Text)
		p.Put(x, 0, " undoes it for "+strconv.Itoa((v.undo+9)/10)+"s", c.TextDim)
	case v.stopped:
		p.Put(0, 0, "! The last sync did not finish. s starts it again.", c.Amber)
	default:
		p.Put(0, 0, "Everything here is on disk. s checks for newer versions.", c.TextDim)
	}
}

// skeleton shows where the rows will be while the first load runs.
func (v *view) skeleton(p kit.Pen) {
	slots := ui.Fit(cols, p.W()-2)
	grid := p.Sub(1, 0, p.W()-2, p.H())
	ui.Head(grid, 0, cols, slots, -1, "", false)
	for y := 1; y <= min(6, p.H()-1); y++ {
		for _, s := range slots[1:] {
			ui.Skeleton(grid, s.X, y, max(s.W-(y*3+s.Col)%5, 1))
		}
	}
}

func (v *view) table(p kit.Pen) {
	c := p.Pal()
	grid := p.Sub(1, 0, p.W()-2, p.H())
	slots := ui.Fit(cols, grid.W())
	ui.Head(grid, 0, cols, slots, -1, "", false)
	area := p.Sub(0, 1, p.W(), p.H()-1)
	from, to := v.cur.Window(len(v.docs), area.H())
	at := v.cur.At(len(v.docs))
	for i := from; i < to; i++ {
		d := v.docs[i]
		line, y := area, i-from
		if i == at {
			line, y = area.Select(y, true), 0
		}
		sign, when, ink := " ", ui.Span(d.rec.Mins)+" ago", c.TextDim
		switch {
		case d.state == queued && v.phase == syncing && i == v.at:
			sign, when, ink = kit.Spinner(v.spin), "syncing", c.Cyan
		case d.state == queued && v.phase == waiting && i == v.at:
			sign, when, ink = "✗", "no answer", c.Rose
		case d.state == queued:
			sign, when = "○", "waiting"
		case d.state == failed:
			sign, when, ink = "!", "NOT SYNCED", c.Amber
		case d.rec.Mins == 0:
			sign, when = "✓", "just now"
		}
		cells := line.Sub(1, 0, line.W()-2, line.H())
		for _, s := range slots {
			text, fg := "", c.TextDim
			switch cols[s.Col].Title {
			case "":
				text, fg = sign, ink
			case "Document":
				text, fg = d.rec.Title, c.Text
			case "Kind":
				text = d.rec.Kind
			case "Task":
				text = d.rec.Task
			case "Lines":
				text = ui.Count(d.rec.Lines)
			default:
				text, fg = when, ink
			}
			ui.Field(cells, y, cols, s, text, fg)
		}
	}
}
