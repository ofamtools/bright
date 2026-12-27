package asks

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/refpill"
	"bright/internal/render"
	"bright/internal/vt"
)

// Mine is the My questions page. It only reads.
type Mine struct {
	side   side
	byPane bool
}

func mineKeys() []page.Key {
	return append(sharedKeys(), key("enter", "", page.Command{Name: "place"}))
}

// load lists what the owner asked, the newest first, by day or by pane.
func (p *Mine) load(s page.Snapshot) []entry {
	var out []entry
	newest := map[string]time.Time{}
	for rec := range page.Asks(s) {
		if domain.AskKind(rec) != domain.AskQuestion || !matches(rec, s.Search()) {
			continue
		}
		at := rec.CreatedAt.In(s.Now().Location())
		e := entry{rec: rec, at: at, group: at.Format(time.DateOnly), head: dayName(at, s.Now())}
		if p.byPane {
			e.group, e.head = rec.StringProp("paneId"), paneName(rec, s)
		}
		if at.After(newest[e.group]) {
			newest[e.group] = at
		}
		out = append(out, e)
	}
	slices.SortStableFunc(out, func(a, b entry) int {
		if a.group != b.group {
			if c := newest[b.group].Compare(newest[a.group]); c != 0 {
				return c
			}
			return strings.Compare(a.group, b.group)
		}
		if c := b.at.Compare(a.at); c != 0 {
			return c
		}
		return strings.Compare(a.rec.ID, b.rec.ID)
	})
	return out
}

func dayName(at, now time.Time) string {
	switch at.Format(time.DateOnly) {
	case now.Format(time.DateOnly):
		return "TODAY"
	case now.AddDate(0, 0, -1).Format(time.DateOnly):
		return "YESTERDAY"
	}
	if at.Year() != now.Year() {
		return at.Format("Mon 2 Jan 2006")
	}
	return at.Format("Mon 2 Jan")
}

func (p *Mine) Facts(s page.Snapshot) page.Facts {
	f := p.side.facts(p.load(s))
	f.Badge = page.Badge{Text: "? My questions", Color: "cyan"}
	return f
}

func (p *Mine) Do(in page.Intent, s page.Snapshot) []page.Effect {
	rows := p.load(s)
	var out []page.Effect
	switch in := in.(type) {
	case page.Settle:
		p.side.resize(in)
	case page.Select:
		p.side.choose(in.Index, rows)
	case page.Window:
		if !in.Vertical {
			p.side.read(in.Step > 0)
		}
	case page.Show:
		p.side.chooseRecord(in.Record, rows)
	case page.Reveal:
		p.side.chooseRecord(in.Record, rows)
	case page.Click:
		p.side.click(in, rows)
	case page.Wheel:
		p.side.wheel(in, rows)
	case page.Command:
		out = p.command(in, rows, s)
		rows = p.load(s)
	}
	p.side.settle(rows)
	if e, ok := p.side.current(rows); ok {
		p.side.fit(len(p.text(e.rec, s, p.side.layout().W, render.DefaultPalette())))
	}
	return out
}

func (p *Mine) command(in page.Command, rows []entry, s page.Snapshot) []page.Effect {
	switch in.Name {
	case "list":
		p.side.read(false)
	case "text":
		p.side.read(true)
	case "move":
		p.side.scrollBy(in.N * scrollStep)
	case "scroll":
		p.side.scrollPage(in.N)
	case "view":
		p.byPane = !p.byPane
		name := map[bool]string{false: "by day", true: "by pane"}[p.byPane]
		return []page.Effect{page.Status{Text: "My questions " + name}}
	}
	e, ok := p.side.current(rows)
	if !ok {
		return nil
	}
	switch in.Name {
	case "task":
		return openTask(e.rec)
	case "pane":
		return openPane(e.rec)
	case "place":
		if turn, found := askedIn(e.rec, s); found {
			return []page.Effect{page.Open{Ref: turn.Ref()}}
		}
		return openPane(e.rec)
	}
	return nil
}

// askedIn is the place in the conversation of its pane where the owner asked: the text with
// the question in it, or else the last one before the question was saved.
func askedIn(q domain.Record, s page.Snapshot) (domain.Record, bool) {
	pane := q.StringProp("paneId")
	if pane == "" {
		return domain.Record{}, false
	}
	var said, before domain.Record
	want := strings.ToLower(oneLine(title(q)))
	for turn := range s.Records("turn") {
		if turn.StringProp("paneId") != pane || turn.CreatedAt.After(q.CreatedAt.Add(time.Minute)) {
			continue
		}
		if turn.CreatedAt.After(before.CreatedAt) {
			before = turn
		}
		if turn.CreatedAt.After(said.CreatedAt) && strings.Contains(strings.ToLower(oneLine(turn.StringProp("prompt"))), want) {
			said = turn
		}
	}
	if said.ID == "" {
		said = before
	}
	return said, said.ID != ""
}

// text is everything on the right side: the question, where it was asked, and the answer.
func (p *Mine) text(rec domain.Record, s page.Snapshot, w int, pal render.Palette) []line {
	out := wrapped(title(rec), w, pal.Text, vt.AttrBold)
	out = append(out, line{})
	out = append(out, source(rec, s, w, pal)...)
	if more := strings.TrimSpace(rec.StringProp("details")); more != "" {
		out = append(out, line{}, line{text: "CONTEXT", fg: pal.Cyan, attr: vt.AttrBold})
		out = append(out, markdown(refpill.For(s).Show(more), w, pal)...)
	}
	out = append(out, line{}, line{text: "ANSWER", fg: pal.Emerald, attr: vt.AttrBold})
	if answer := strings.TrimSpace(rec.StringProp("answer")); answer != "" {
		return append(out, markdown(refpill.For(s).Show(answer), w, pal)...)
	}
	return append(out, wrapped("No answer is saved. Enter opens the place where you asked.", w, pal.Muted, 0)...)
}

func (p *Mine) Draw(c page.Canvas, s page.Snapshot) {
	r, pal, lay := c.Area, c.Palette, p.side.layout()
	if !lay.OK {
		c.Screen.DrawTruncated(r.X, r.Y, r.W, "My questions needs more room", pal.Muted, pal.Bg, 0)
		return
	}
	rows := p.load(s)
	x := c.Screen.DrawText(r.X+3, r.Y+lay.HeadY, r.W-4, "My questions", pal.Text, pal.Bg, vt.AttrBold) + 2
	x = c.Screen.DrawFilterChip(x, r.Y+lay.HeadY, r.X+r.W, "By day", !p.byPane, pal)
	x = c.Screen.DrawFilterChip(x, r.Y+lay.HeadY, r.X+r.W, "By pane", p.byPane, pal)
	headEnd := c.Screen.DrawTruncated(x+1, r.Y+lay.HeadY, r.X+r.W-x-2, count(len(rows), "question"), pal.Muted, pal.Bg, 0)
	e, ok := p.side.current(rows)
	if !ok {
		text := "Nothing here yet. When you ask an agent something, it saves your question with the answer."
		if s.Search() != "" {
			text = "No question or answer has these words."
		}
		c.Screen.DrawTruncated(r.X+3, r.Y+lay.Top, r.W-5, text, pal.Muted, pal.Bg, 0)
		return
	}
	if !lay.Single || !p.side.reading() {
		p.side.drawList(c, s, rows, s.Now(), func(e entry) look {
			l := look{mark: "✓", color: pal.Emerald}
			if strings.TrimSpace(e.rec.StringProp("answer")) == "" {
				l.mark, l.color = "·", pal.Muted
			}
			if !p.byPane {
				l.note = e.at.Format("15:04")
			}
			return l
		})
	}
	if !lay.Single || p.side.reading() {
		if !lay.Single {
			page.DrawRightDots(c.Screen, headEnd+2, r.X+r.W-2, r.Y+lay.HeadY, e.rec, pal.Bg, pal, s)
		}
		p.side.drawText(c, p.text(e.rec, s, lay.W, pal), "")
	}
	hint := "j/k question · l read"
	if p.side.reading() {
		hint = "j/k ctrl+f ctrl+b scroll · esc list"
	}
	c.Screen.DrawTruncated(r.X+3, r.Y+lay.FootY, r.W-5, hint+" · enter where you asked it · v pane · t task · f by day, by pane · / search", pal.Muted, pal.Bg, 0)
}

func count(n int, word string) string {
	if n != 1 {
		word += "s"
	}
	return fmt.Sprintf("%d %s", n, word)
}
