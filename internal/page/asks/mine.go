package asks

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/value"
)

// Mine is the My questions page. It only reads.
type Mine struct {
	side   side
	byPane bool
}

func openMine() *Mine {
	p := &Mine{}
	p.side.init("my_questions", "My questions needs more room", p.load, p.lookOf, p.pageFields, p.extraStamp, p.do, p.paintDetail)
	return p
}

func (p *Mine) extraStamp(_ page.Snapshot) string {
	if p.byPane {
		return "pane"
	}
	return "day"
}

func (p *Mine) load(s page.Snapshot) []entry {
	var out []entry
	newest := map[string]time.Time{}
	for rec := range page.Asks(s) {
		if domain.AskKind(rec) != domain.AskQuestion || !matches(rec, s) {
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
			return cmp.Or(newest[b.group].Compare(newest[a.group]), strings.Compare(a.group, b.group))
		}
		return cmp.Or(b.at.Compare(a.at), strings.Compare(a.rec.ID, b.rec.ID))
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
	f := p.side.facts(s)
	f.NewKind = domain.AskQuestion
	f.Badge = page.Badge{Text: "? My questions", Color: "cyan"}
	return f
}

func (p *Mine) Draw(c page.Canvas, s page.Snapshot) { p.side.draw(c, s) }

func (p *Mine) Do(in page.Intent, s page.Snapshot) []page.Effect {
	out := p.side.do(in, s)
	if e, ok := p.side.current(); ok {
		p.side.fit(len(p.text(e.rec, s, p.side.layout().W, render.DefaultPalette())))
	}
	return out
}

func (p *Mine) do(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	switch in := in.(type) {
	case page.Settle:
		p.side.resize(in)
		return nil, false
	case page.Select:
		return nil, false
	case page.Window:
		if !in.Vertical {
			p.side.readMode(in.Step > 0)
		}
	case page.Show:
		p.side.chooseRecord(in.Record, s)
	case page.Reveal:
		p.side.chooseRecord(in.Record, s)
	case page.Click:
		p.side.click(in)
	case page.Wheel:
		p.side.wheel(in)
	case page.Command:
		return p.command(in, s), true
	default:
		return nil, false
	}
	return nil, true
}

func (p *Mine) command(in page.Command, s page.Snapshot) []page.Effect {
	switch in.Name {
	case "list", "esc":
		p.side.readMode(false)
	case "text":
		p.side.readMode(true)
	case "move":
		p.side.scrollBy(in.N * scrollStep)
	case "scroll":
		p.side.scrollPage(in.N)
	case "view":
		p.byPane = !p.byPane
		return status("My questions " + map[bool]string{false: "by day", true: "by pane"}[p.byPane])
	}
	e, ok := p.side.current()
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

func (p *Mine) text(rec domain.Record, s page.Snapshot, w int, pal render.Palette) []line {
	out := append(append(wrapped(title(rec), w, pal.Text, vt.AttrBold), line{}), source(rec, s, w, pal)...)
	if more := strings.TrimSpace(rec.StringProp("details")); more != "" {
		out = append(out, line{}, line{text: "CONTEXT", fg: pal.Cyan, attr: vt.AttrBold})
		out = append(out, written(s, more, w, pal)...)
	}
	out = append(out, line{}, line{text: "ANSWER", fg: pal.Emerald, attr: vt.AttrBold})
	if answer := strings.TrimSpace(rec.StringProp("answer")); answer != "" {
		return append(out, written(s, answer, w, pal)...)
	}
	return append(out, wrapped("No answer is saved. Enter opens the place where you asked.", w, pal.Muted, 0)...)
}

func (p *Mine) lookOf(e entry, _ page.Snapshot) look {
	l := look{mark: "✓", tone: "emerald"}
	if strings.TrimSpace(e.rec.StringProp("answer")) == "" {
		l.mark, l.tone = "·", "muted"
	}
	if !p.byPane {
		l.note = e.at.Format("15:04")
	}
	return l
}

func (p *Mine) pageFields(s page.Snapshot) []value.Field {
	n, word := len(p.side.listed()), "question"
	if n != 1 {
		word += "s"
	}
	empty, footer := "", ""
	if _, ok := p.side.current(); !ok {
		empty = "Nothing here yet. When you ask an agent something, it saves your question with the answer."
		if s.Search() != "" {
			empty = "No question or answer has these words."
		}
	} else {
		cmdKey := func(cmd string, step int, fb string) string {
			return page.CommandKey(s, "my_questions", cmd, step, fb)
		}
		hint := page.JoinHints(
			page.Hint("question", page.MotionKey(s, "row", 1, "j"), page.MotionKey(s, "row", -1, "k")),
			page.Hint("read", cmdKey("text", 0, "l")),
		)
		if p.side.reading() {
			scrollKeys := page.JoinKeys(" ",
				page.JoinKeys("/", cmdKey("move", 1, "j"), cmdKey("move", -1, "k")),
				cmdKey("scroll", 1, defaultScrollDown),
				cmdKey("scroll", -1, defaultScrollUp),
			)
			hint = page.JoinHints(page.Hint("scroll", scrollKeys), page.Hint("list", "esc"))
		}
		footer = page.JoinHints(hint,
			page.Hint("where you asked it", cmdKey("place", 0, "enter")),
			page.Hint("pane", cmdKey("pane", 0, "v")),
			page.Hint("task", cmdKey("task", 0, "t k")),
			page.Hint("by day, by pane", cmdKey("view", 0, "f")),
			page.Hint("search", page.ActionKey(s, "ui.search.open", "/")),
		)
	}
	return []value.Field{
		flag("isDecisions", false), flag("byPane", p.byPane),
		text("mineCount", fmt.Sprintf("%d %s", n, word)), text("emptyText", empty), text("footer", footer),
	}
}

func (p *Mine) paintDetail(at declarative.Place) {
	if e, ok := p.side.current(); ok {
		p.side.drawText(at, p.text(e.rec, at.Snapshot, at.Rect.W, at.Canvas.Palette), "")
	}
}

func (p *Mine) Keep(s page.Snapshot) any {
	if p.byPane {
		return p.side.keep(s, flag("byPane", true))
	}
	return p.side.keep(s)
}

func (p *Mine) Resume(raw json.RawMessage, s page.Snapshot) {
	var k struct{ ByPane bool }
	if page.ReadKept(raw, &k) {
		p.byPane = k.ByPane
		p.side.resume(raw, s)
	}
}
