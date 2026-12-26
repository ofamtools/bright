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
	return page.Spec{New: func() page.Page { return &Page{} }, Keys: []page.Key{
		key("tab", page.Command{Name: "tab", N: 1}),
		key("backtab", page.Command{Name: "tab", N: -1}),
		key("enter", page.Command{Name: "open"}),
		key("f", page.Command{Name: "account"}),
		key("R", page.Command{Name: "read"}),
		key("space", page.Command{Name: "seen"}),
	}}
}

// Page keeps where the owner is: the tab, the row of each tab, and the account to show.
type Page struct {
	tab     int
	at      [tabs]int
	account string
	log     readlog.Log
}

// Title is the name of the page as the owner set it.
func Title(s page.Snapshot) string {
	rec, _ := s.Record(domain.Ref{Kind: "setting", ID: domain.NoiseTitleSetting})
	return cmp.Or(strings.TrimSpace(rec.StringProp("value")), domain.NoiseTitle)
}

// line is one line of the list: the head of a group, or a want.
type line struct {
	head  string
	count int
	want  domain.Want
}

// wants are what the sources have for the owner now. Only pull requests fill it yet.
func (p *Page) wants(s page.Snapshot) []domain.Want {
	var pulls []domain.Record
	for rec := range s.Records("pr") {
		pulls = append(pulls, rec)
	}
	size, _ := s.Record(domain.Ref{Kind: "setting", ID: domain.PullsSizesSetting})
	all := domain.PullWants(pulls, domain.PullSizes(size.StringProp("value")))
	words := strings.Fields(strings.ToLower(s.Search()))
	return slices.DeleteFunc(all, func(w domain.Want) bool {
		text := strings.ToLower(w.Who + "\n" + w.What + "\n" + w.Where + "\n" + w.Wants)
		return p.account != "" && w.Account != p.account || slices.ContainsFunc(words, func(word string) bool { return !strings.Contains(text, word) })
	})
}

// lines are the groups that have something, each with its head.
func (p *Page) lines(s page.Snapshot) (out []line, picks []int) {
	all := p.wants(s)
	for _, g := range domain.WantGroups() {
		n := len(out)
		for _, w := range all {
			if w.Group == g[0] {
				out = append(out, line{want: w})
			}
		}
		if len(out) > n {
			out = slices.Insert(out, n, line{head: g[1], count: len(out) - n})
		}
	}
	for i, l := range out {
		if l.head == "" {
			picks = append(picks, i)
		}
	}
	return out, picks
}

func (p *Page) size(s page.Snapshot) int {
	if p.tab == tabReading {
		return p.log.Len()
	}
	_, picks := p.lines(s)
	return len(picks)
}

func (p *Page) focused(s page.Snapshot) (domain.Want, bool) {
	lines, picks := p.lines(s)
	if p.tab != tabWants || len(picks) == 0 {
		return domain.Want{}, false
	}
	return lines[picks[min(p.at[tabWants], len(picks)-1)]].want, true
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
	if w, ok := p.focused(s); ok {
		if rec, found := s.Record(w.Opens); found {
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
	case "account":
		names := readlog.Accounts(p.log.Reads(), s)
		if len(names) < 2 {
			return []page.Effect{page.Status{Text: "There is one account only"}}
		}
		p.account = append([]string{""}, names...)[(slices.Index(names, p.account)+2)%(len(names)+1)]
		p.at = [tabs]int{}
		return []page.Effect{page.Status{Text: "Showing " + cmp.Or(p.account, "all accounts")}}
	case "open", "seen":
		w, ok := p.focused(s)
		if !ok {
			return nil
		}
		seen := s.Now().UTC().Format(time.RFC3339)
		if in.Name == "seen" && !w.New {
			seen = "" // back to new
		}
		out := []page.Effect{page.Patch{Ref: w.Opens, Props: map[string]any{"seenAt": seen}}}
		if in.Name == "open" {
			out = append(out, page.Open{Ref: w.Opens})
		}
		return out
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
		if l.head == "" && l.want.Group == domain.WantNeedsYou {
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
	if p.account != "" {
		w.Text("only "+p.account+"  ", pal.Violet, false)
	}
	if hint := "tab next · f account · R read now"; w.End-w.X > len(hint)+2 {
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
	who, where, wants, since, size, why, from := 10, 22, 18, 6, 0, 0, 0
	if r.W < 70 {
		where, wants = 0, 16
	}
	if r.W >= 96 {
		size, from = 15, 8
	}
	if r.W >= 130 {
		why = 32
	}
	what := max(10, r.W-5-from-who-where-wants-since-size-why)
	head := &readlog.Pen{Screen: c.Screen, X: r.X + 5, Y: r.Y, End: r.X + r.W, Bg: pal.Bg}
	cell := func(w *readlog.Pen, text string, width int, fg vt.Color, bold bool) {
		if width > 0 {
			w.Cell(text, width, fg, bold)
		}
	}
	for _, col := range []struct {
		name string
		w    int
	}{{"FROM", from}, {"WHO", who}, {"WHERE", where}, {"WHAT", what}, {"WANTS", wants}, {"SINCE", since}, {"SIZE", size}, {"WHY IT IS HERE", why}} {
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
	cursor := picks[min(p.at[tabWants], len(picks)-1)]
	room, top := r.H-1, 0
	if cursor >= room {
		top = cursor - room + 1
	}
	for i := top; i < len(lines) && i-top < room; i++ {
		l, y := lines[i], r.Y+1+i-top
		if l.head != "" {
			tone := map[string]vt.Color{"NEEDS YOU": pal.Orange, "WORTH KNOWING": pal.Cyan}[l.head]
			if tone == 0 {
				tone = pal.TextDim
			}
			(&readlog.Pen{Screen: c.Screen, X: r.X + 2, Y: y, End: r.X + r.W, Bg: pal.Bg}).Text(l.head, tone, true).Text("  "+strconv.Itoa(l.count), pal.Muted, false)
			continue
		}
		bg, focus, want := pal.Bg, i == cursor, l.want
		if focus {
			bg = pal.FocusBg
			c.Screen.FillRect(render.Rect{X: r.X, Y: y, W: r.W, H: 1}, ' ', pal.Text, bg, 0)
			c.Screen.DrawText(r.X, y, 1, "▌", pal.Focus, bg, 0)
		}
		rec, _ := s.Record(want.Opens)
		c.Screen.DrawStarGutter(r.X+1, y, s.Starred(rec), bg, pal)
		w := &readlog.Pen{Screen: c.Screen, X: r.X + 3, Y: y, End: r.X + r.W, Bg: bg}
		tone := pal.SemanticColor(want.Tone)
		w.Cell(want.Mark, 2, tone, true)
		cell(w, map[string]string{domain.PullsSource: "GitHub"}[want.Source], from, pal.TextDim, false)
		cell(w, want.Who, who, pal.Text, false)
		cell(w, want.Where, where, pal.Cyan, false)
		cell(w, want.What, what, pal.Text, focus || want.New)
		cell(w, want.Wants, wants, tone, false)
		cell(w, domain.Ago(want.Since, now), since, pal.TextDim, false)
		cell(w, want.Size, size, pal.TextDim, false)
		cell(w, want.Reason, why, pal.TextDim, false)
	}
	if len(lines) > room {
		c.Screen.DrawScrollBadge(r.X+r.W-1, r.Y, top, min(room, len(lines)-top), len(lines), pal, pal.Bg)
	}
}
