// Package noise is the page for what other people want from the owner: the noise goes in, and
// what matters stands out. A row is a domain.Want from any source; reviews of pull requests are
// the first. Its second tab shows every read that Bright made of those sources by itself. The
// title of the page is a setting. The page only reads.
package noise

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/prs"
	"bright/internal/page/readlog"
	"bright/internal/render"
	"bright/internal/vt"
)

const (
	tabWants = iota
	tabReading
	tabs
	headLines = 3
)

func Spec() page.Spec {
	key := func(name string, in page.Intent) page.Key {
		return page.Key{Name: name, Mode: "normal", EndsCount: true, Intent: in}
	}
	return page.Spec{New: func() page.Page { return &Page{} }, Keys: append([]page.Key{
		key("tab", page.Command{Name: "tab", N: 1}),
		key("backtab", page.Command{Name: "tab", N: -1}),
		key("enter", page.Command{Name: "open"}),
		key("R", page.Command{Name: "read"}),
	}, prs.AwayKeys()...)}
}

// Page keeps where the owner is: the tab, the row of each tab, and which folded groups are open.
type Page struct {
	tab      int
	at       [tabs]int
	open     prs.Folds
	archived []domain.Record
	log      readlog.Log
}

// Title is the name of the page as the owner set it.
func Title(s page.Snapshot) string {
	rec, _ := s.Record(domain.Ref{Kind: "setting", ID: domain.NoiseTitleSetting})
	return cmp.Or(strings.TrimSpace(rec.StringProp("value")), domain.NoiseTitle)
}

// line is one line of the list: the head of a group, a folded group, or a want.
type line struct {
	head, note string
	fold       string // the head of a group that enter opens and closes
	count      int
	want       domain.Want
}

// wants are what the sources have for the owner now. Only pull requests fill it yet.
func (p *Page) wants(s page.Snapshot) []domain.Want {
	var pulls []domain.Record
	for rec := range s.Records("pr") {
		if !rec.BoolProp("archived") {
			pulls = append(pulls, rec)
		}
	}
	pulls = append(pulls, p.archived...)
	size, _ := s.Record(domain.Ref{Kind: "setting", ID: domain.PullsSizesSetting})
	all := domain.PullWants(pulls, domain.PullSizes(size.StringProp("value")), s.Now())
	words := strings.Fields(strings.ToLower(s.Search()))
	return slices.DeleteFunc(all, func(w domain.Want) bool {
		text := strings.ToLower(w.Who + "\n" + w.What + "\n" + w.Where + "\n" + w.Wants)
		return slices.ContainsFunc(words, func(word string) bool { return !strings.Contains(text, word) })
	})
}

// lines are the groups that have something, each with its head.
func (p *Page) lines(s page.Snapshot) (out []line, picks []int) {
	all := p.wants(s)
	for _, g := range domain.WantGroups() {
		n := len(out)
		for _, w := range all {
			if w.Group == g[0] && w.Away == "" {
				out = append(out, line{want: w})
			}
		}
		if len(out) > n {
			out = slices.Insert(out, n, line{head: g[1], count: len(out) - n})
		}
	}
	for _, how := range []string{domain.PullSnoozed, domain.PullArchived} {
		var in []line
		var recs []domain.Record
		for _, w := range all {
			if w.Away == how {
				rec, _ := p.record(s, w.Opens)
				in, recs = append(in, line{want: w}), append(recs, rec)
			}
		}
		if len(in) == 0 {
			continue
		}
		out = append(out, line{head: strings.ToUpper(how), fold: how, count: len(in), note: prs.FoldNote(how, recs, p.open.Has(how), s.Now())})
		if p.open.Has(how) {
			out = append(out, in...)
		}
	}
	for i, l := range out {
		if l.head == "" || l.fold != "" {
			picks = append(picks, i)
		}
	}
	return out, picks
}

// record finds a record that a row opens, also when the owner archived it.
func (p *Page) record(s page.Snapshot, ref domain.Ref) (domain.Record, bool) {
	for _, rec := range p.archived {
		if rec.Ref() == ref {
			return rec, true
		}
	}
	return s.Record(ref)
}

func (p *Page) size(s page.Snapshot) int {
	if p.tab == tabReading {
		return p.log.Len()
	}
	_, picks := p.lines(s)
	return len(picks)
}

func (p *Page) focused(s page.Snapshot) (line, bool) {
	lines, picks := p.lines(s)
	if p.tab != tabWants || len(picks) == 0 {
		return line{}, false
	}
	return lines[picks[min(p.at[tabWants], len(picks)-1)]], true
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	f := page.Facts{
		Cursor: page.Cursor{At: p.at[p.tab], Size: p.size(s), Chrome: headLines + 2, RowHeight: 1},
		Badge:  page.Badge{Text: "◉ " + Title(s), Color: "orange"},
		Extra:  map[string]string{"tab": []string{"wants", "reading"}[p.tab]},
	}
	if p.log.Loaded() {
		f.Extra["loaded"] = "true"
	}
	if l, ok := p.focused(s); ok && l.fold == "" {
		if rec, found := p.record(s, l.want.Opens); found {
			f.Focused, f.HasFocused = rec, true
		}
	}
	return f
}

// WakeAt keeps "2 min ago" true, and takes in a read that ended meanwhile.
func (p *Page) WakeAt() time.Time { return time.Now().Add(5 * time.Second) }

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.ShowReads:
		p.log.Show(in)
		p.archived = in.Archived
	case page.Settle:
		p.at[p.tab] = max(0, min(p.at[p.tab], p.size(s)-1))
	case page.Select:
		p.at[p.tab] = max(0, min(in.Index, p.size(s)-1))
	case page.Command:
		return p.command(in, s)
	}
	return nil
}

func (p *Page) command(in page.Command, s page.Snapshot) []page.Effect {
	switch in.Name {
	case "tab":
		p.tab = ((p.tab+in.N)%tabs + tabs) % tabs
	case "read":
		return []page.Effect{page.Run{Action: "prs.read_now"}}
	case "open", "mark", "archive", "snooze":
		l, ok := p.focused(s)
		if !ok {
			return nil
		}
		if l.fold != "" {
			if in.Name == "open" {
				p.open.Toggle(l.fold)
			}
			return nil
		}
		if in.Name == "open" {
			return []page.Effect{page.Run{Action: prs.OpenOne, Args: map[string]any{"id": l.want.Opens.ID}}}
		}
		focus, found := p.record(s, l.want.Opens)
		if !found {
			return nil
		}
		var marked []domain.Record
		lines, _ := p.lines(s)
		for _, o := range lines {
			if rec, ok := p.record(s, o.want.Opens); ok && o.head == "" && o.want.Marked {
				marked = append(marked, rec)
			}
		}
		return prs.AwayEffects(in, focus, marked, s.Now())
	}
	return nil
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	pal, a := c.Palette, c.Area
	c.Screen.FillRect(a, ' ', pal.Text, pal.Bg, 0)
	if a.H < headLines+2 || a.W < 30 {
		return
	}
	lines, picks := p.lines(s)
	needs, fresh := 0, 0
	for _, l := range lines {
		if l.head == "" && l.want.Group == domain.WantNeedsYou && l.want.Away == "" {
			needs++
			if l.want.New {
				fresh++
			}
		}
	}
	w := &readlog.Pen{Screen: c.Screen, X: a.X + 2, Y: a.Y, End: a.X + a.W - 1, Bg: pal.Bg}
	w.Text(Title(s)+"   ", pal.Text, true)
	for i, label := range []string{"For you " + strconv.Itoa(needs), "Reading"} {
		if i == p.tab {
			w.X = c.Screen.DrawBadge(w.X, w.Y, w.End, label, pal.Bg, pal.Cyan, true) + 1
		} else {
			w.Text(" "+label+" ", pal.TextDim, false)
		}
		if i == 0 && fresh > 0 {
			w.Text("● "+strconv.Itoa(fresh)+" new", pal.Orange, true)
		}
		w.Text("  ", pal.Text, false)
	}
	if hint := "tab next · d archive · z snooze · space mark · R read"; w.End-w.X > len(hint)+2 {
		w.Text(hint, pal.Muted, false)
	}
	p.log.Summary(c, s)
	body := render.Rect{X: a.X, Y: a.Y + headLines, W: a.W, H: a.H - headLines}
	if p.tab == tabReading {
		p.log.Table(c, s, body, p.at[tabReading])
		return
	}
	p.drawWants(c, s, body, lines, picks)
}

func (p *Page) drawWants(c page.Canvas, s page.Snapshot, r render.Rect, lines []line, picks []int) {
	pal, now := c.Palette, s.Now()
	who, where, wants, since, size, why, from, as := 10, 22, 18, 7, 0, 0, 0, 0
	if r.W < 70 {
		where, wants = 0, 16
	}
	if r.W >= 96 {
		size, from = 15, 8
	}
	if r.W >= 108 && len(readlog.Accounts(p.log.Reads(), s)) > 1 {
		as = 10
	}
	if r.W >= 130 {
		why = 32
	}
	what := max(10, r.W-5-from-who-where-wants-since-size-why-as)
	head := &readlog.Pen{Screen: c.Screen, X: r.X + 5, Y: r.Y, End: r.X + r.W, Bg: pal.Bg}
	cell := func(w *readlog.Pen, text string, width int, fg vt.Color, bold bool) {
		if width > 0 {
			w.Cell(text, width, fg, bold)
		}
	}
	for _, col := range []struct {
		name string
		w    int
	}{{"FROM", from}, {"WHO", who}, {"WHERE", where}, {"WHAT", what}, {"WANTS", wants}, {"AS", as}, {"SINCE", since}, {"SIZE", size}, {"WHY IT IS HERE", why}} {
		cell(head, col.name, col.w, pal.Muted, false)
	}
	if len(lines) == 0 {
		msg := "Nobody wants anything from you just now."
		if p.log.Len() == 0 {
			msg = "Nothing was read yet, so there is nothing to show."
		}
		c.Screen.DrawTruncated(r.X+2, r.Y+2, r.W-3, msg, pal.TextDim, pal.Bg, 0)
		return
	}
	cursor := -1
	if len(picks) > 0 {
		cursor = picks[min(p.at[tabWants], len(picks)-1)]
	}
	room, top := r.H-1, 0
	if cursor >= room {
		top = cursor - room + 1
	}
	for i := top; i < len(lines) && i-top < room; i++ {
		l, y := lines[i], r.Y+1+i-top
		bg, focus, want := pal.Bg, i == cursor, l.want
		if focus {
			bg = pal.FocusBg
			c.Screen.FillRect(render.Rect{X: r.X, Y: y, W: r.W, H: 1}, ' ', pal.Text, bg, 0)
			c.Screen.DrawText(r.X, y, 1, "▌", pal.Focus, bg, 0)
		}
		if l.head != "" {
			tone, sign := map[string]vt.Color{"NEEDS YOU": pal.Orange, "WORTH KNOWING": pal.Cyan}[l.head], ""
			if l.fold != "" {
				tone, sign = pal.TextDim, map[bool]string{true: "▾ ", false: "▸ "}[p.open.Has(l.fold)]
			}
			(&readlog.Pen{Screen: c.Screen, X: r.X + 2, Y: y, End: r.X + r.W, Bg: bg}).Text(sign+l.head, tone, true).Text("  "+strconv.Itoa(l.count), pal.Muted, false).Text("   "+l.note, pal.Muted, false)
			continue
		}
		rec, _ := p.record(s, want.Opens)
		c.Screen.MarkRecord(rec, render.Rect{X: r.X, Y: y, W: r.W, H: 1})
		c.Screen.DrawStarGutter(r.X+1, y, s.Starred(rec), bg, pal)
		w := &readlog.Pen{Screen: c.Screen, X: r.X + 3, Y: y, End: r.X + r.W, Bg: bg}
		tone := pal.SemanticColor(want.Tone)
		switch {
		case want.Marked:
			w.Cell("☑", 2, pal.Focus, true)
		case want.Away != "":
			tone = pal.TextDim
			w.Cell(map[bool]string{true: "●", false: " "}[want.News], 2, pal.Orange, true)
		default:
			w.Cell(want.Mark, 2, tone, true)
		}
		cell(w, map[string]string{domain.PullsSource: "GitHub"}[want.Source], from, pal.TextDim, false)
		cell(w, want.Who, who, pal.Text, false)
		cell(w, want.Where, where, pal.Cyan, false)
		whatX := w.X
		whatEnd := page.DrawRightDots(c.Screen, whatX+10, whatX+what-1, y, rec, bg, pal, s)
		cell(w, want.What, max(4, whatEnd-whatX), pal.Text, focus || want.New)
		w.X = whatX + what
		cell(w, want.Wants, wants, tone, false)
		cell(w, want.Account, as, pal.Violet, false)
		if want.Away == domain.PullSnoozed {
			cell(w, "z "+want.Until.Local().Format("Mon"), since, pal.TextDim, false)
		} else {
			cell(w, domain.Since(want.Since, now), since, pal.TextDim, false)
		}
		cell(w, want.Size, size, pal.TextDim, false)
		cell(w, want.Reason, why, pal.TextDim, false)
	}
	if len(lines) > room {
		c.Screen.DrawScrollBadge(r.X+r.W-1, r.Y, top, min(room, len(lines)-top), len(lines), pal, pal.Bg)
	}
}
