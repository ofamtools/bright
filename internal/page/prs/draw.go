package prs

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
)

const (
	headLines   = 3   // tabs, what was read, trouble
	detailFrom  = 136 // from this width the row in focus is shown once more at the right
	detailWidth = 40
)

// pen draws texts one after the other on one line.
type pen struct {
	sc      *render.Screen
	x, y    int
	end     int
	bg      vt.Color
	palette render.Palette
}

func (p *pen) text(s string, fg vt.Color, bold bool) *pen {
	attr := vt.Attr(0)
	if bold {
		attr = vt.AttrBold
	}
	if p.x < p.end {
		p.x = p.sc.DrawTruncated(p.x, p.y, p.end-p.x, s, fg, p.bg, attr)
	}
	return p
}

// cell draws a text in a column of w cells, and stands after it whatever the text was.
func (p *pen) cell(s string, w int, fg vt.Color, bold bool) *pen {
	attr := vt.Attr(0)
	if bold {
		attr = vt.AttrBold
	}
	if room := min(w-1, p.end-p.x); room > 0 {
		p.sc.DrawTruncated(p.x, p.y, room, s, fg, p.bg, attr)
	}
	p.x += w
	return p
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	pal, a := c.Palette, c.Area
	c.Screen.FillRect(a, ' ', pal.Text, pal.Bg, 0)
	if a.H < headLines+2 || a.W < 30 {
		return
	}
	st := stateOf(p.reads)
	p.drawTabs(c, s)
	p.drawRead(c, s, st)
	body := render.Rect{X: a.X, Y: a.Y + headLines, W: a.W, H: a.H - headLines}
	if p.tab == tabReading {
		p.drawReads(c, s, body)
		return
	}
	rows := p.rows(s, p.tab == tabMine)
	list := body
	if a.W >= detailFrom {
		list.W = a.W - detailWidth - 3
		for y := body.Y; y < body.Y+body.H; y++ {
			c.Screen.DrawText(list.X+list.W+1, y, 1, "│", pal.Border, pal.Bg, 0)
		}
		if r, ok := p.focused(s); ok {
			p.drawDetail(c, s, render.Rect{X: list.X + list.W + 3, Y: body.Y, W: detailWidth, H: body.H}, r, st)
		}
	}
	p.drawList(c, s, list, rows, st)
}

func (p *Page) drawTabs(c page.Canvas, s page.Snapshot) {
	pal, a := c.Palette, c.Area
	n, fresh := p.counts(s)
	w := &pen{sc: c.Screen, x: a.X + 2, y: a.Y, end: a.X + a.W - 1, bg: pal.Bg, palette: pal}
	if a.W >= 70 {
		w.text("Pull requests   ", pal.Text, true)
	}
	labels := []string{"Mine " + strconv.Itoa(n[0]), "To review " + strconv.Itoa(n[1]), "Reading"}
	for i, label := range labels {
		if i == p.tab {
			w.x = c.Screen.DrawBadge(w.x, w.y, w.end, label, pal.Bg, pal.Cyan, true) + 1
		} else {
			w.text(" "+label+" ", pal.TextDim, false)
		}
		if i < 2 && fresh[i] > 0 {
			w.text("● "+strconv.Itoa(fresh[i])+" new", pal.Orange, true)
		}
		w.text("  ", pal.Text, false)
	}
	if p.account != "" {
		w.text("only "+p.account+"  ", pal.Violet, false)
	}
	if hint := "tab next · f account · R read now"; w.end-w.x > len(hint)+2 {
		w.text(hint, pal.Muted, false)
	}
}

// drawRead says when Bright read last and when it reads next, and what went wrong if it did.
func (p *Page) drawRead(c page.Canvas, s page.Snapshot, st state) {
	pal, a, now := c.Palette, c.Area, s.Now()
	w := &pen{sc: c.Screen, x: a.X + 2, y: a.Y + 1, end: a.X + a.W - 1, bg: pal.Bg, palette: pal}
	every := readEvery(s)
	switch {
	case !p.loaded:
		w.text("Looking up what was read…", pal.Muted, false)
	case p.problem != "":
		w.text("The list of reads could not be read: "+p.problem, pal.Crimson, false)
	case len(st.last) == 0:
		w.text("Nothing was read yet.", pal.Gold, false).text(" The Bright daemon reads; R asks it to read now.", pal.Muted, false)
	default:
		var newest domain.SourceRead
		for _, r := range st.last {
			if r.At.After(newest.At) {
				newest = r
			}
		}
		if st.good.IsZero() {
			w.text("Never read with success", pal.Gold, false)
		} else {
			w.text("Read "+ago(st.good, now), pal.Emerald, false)
		}
		switch {
		case st.asked:
			w.text(" · reading now", pal.Cyan, false)
		case every <= 0:
			w.text(" · reads only when you press R", pal.Muted, false)
		default:
			next := newest.At.Add(every).Sub(now)
			w.text(" · next in "+strings.TrimSuffix(ago(now.Add(-max(next, 0)), now), " ago"), pal.Muted, false)
		}
		for _, name := range accounts(p.reads, s) {
			r, ok := st.last[name]
			if !ok {
				continue
			}
			w.text(" · ", pal.Muted, false).text(name, pal.Violet, true)
			if r.Error != "" {
				w.text(" not read", pal.Crimson, false)
			} else {
				w.text(fmt.Sprintf(" %d open", r.Items), pal.Muted, false)
			}
		}
		if newest.Max > 0 {
			w.text(fmt.Sprintf(" · %d of %d calls left", newest.Left, newest.Max), pal.Muted, false)
		}
	}
	if st.bad.At.IsZero() {
		return
	}
	t := &pen{sc: c.Screen, x: a.X + 2, y: a.Y + 2, end: a.X + a.W - 1, bg: pal.Bg, palette: pal}
	t.text("Could not read at "+st.bad.At.Local().Format("15:04")+": ", pal.Crimson, true).text(st.bad.Error+".", pal.Crimson, false)
	if !st.good.IsZero() {
		t.text(" Showing what was read "+ago(st.good, now)+".", pal.TextDim, false)
	}
}

func readEvery(s page.Snapshot) time.Duration {
	rec, ok := s.Record(domain.Ref{Kind: "setting", ID: domain.PullsReadEverySetting})
	if !ok {
		return 5 * time.Minute
	}
	return time.Duration(rec.IntProp("value")) * time.Minute
}

func ago(at, now time.Time) string {
	if w := domain.Ago(at, now); w != "now" {
		return w + " ago"
	}
	return "just now"
}

// columns are the widths of a list that is w wide. A width of 0 leaves the column out.
type columns struct{ repo, num, title, why, detail, account, age, size int }

func columnsFor(w int, review, oneAccount bool) columns {
	c := columns{repo: 14, num: 6, why: 18, age: 5}
	if w >= 76 {
		c.size = 13
	}
	if w >= 100 && !oneAccount {
		c.account = 10
	}
	if w >= 112 {
		c.detail = 22
	}
	if w < 64 {
		c.repo, c.why = 11, 16
	}
	if review && c.why < 18 && w >= 60 {
		c.why = 16
	}
	c.title = max(10, w-5-c.repo-c.num-c.why-c.detail-c.account-c.age-c.size)
	return c
}

func (p *Page) drawList(c page.Canvas, s page.Snapshot, r render.Rect, rows []row, st state) {
	pal := c.Palette
	review := p.tab == tabReview
	cols := columnsFor(r.W, review, p.account != "" || len(accounts(p.reads, s)) < 2)
	head := &pen{sc: c.Screen, x: r.X + 5, y: r.Y, end: r.X + r.W, bg: pal.Bg, palette: pal}
	dim := pal.Muted
	head.cell("REPO", cols.repo, dim, false).cell("PR", cols.num, dim, false).cell("TITLE", cols.title, dim, false)
	head.cell(map[bool]string{true: "ASKED", false: "WHY"}[review], cols.why, dim, false)
	if cols.detail > 0 {
		head.cell("DETAIL", cols.detail, dim, false)
	}
	if cols.account > 0 {
		head.cell("AS", cols.account, dim, false)
	}
	head.cell(map[bool]string{true: "WAITS", false: "AGE"}[review], cols.age, dim, false)
	if cols.size > 0 {
		head.cell("SIZE", cols.size, dim, false)
	}
	if len(rows) == 0 {
		msg := "No open pull requests of yours."
		if review {
			msg = "Nothing waits for your review."
		}
		if len(st.last) == 0 {
			msg = "Nothing was read yet, so there is nothing to show."
		}
		c.Screen.DrawTruncated(r.X+2, r.Y+2, r.W-3, msg, pal.TextDim, pal.Bg, 0)
		return
	}
	at := picks(rows)
	cursor := at[min(p.at[p.tab], len(at)-1)]
	room := r.H - 1
	top := 0
	if cursor >= room {
		top = cursor - room + 1
	}
	now := s.Now()
	for i := top; i < len(rows) && i-top < room; i++ {
		row, y := rows[i], r.Y+1+i-top
		if row.head != "" {
			tone := map[string]vt.Color{"NEEDS YOU": pal.Orange, "READY": pal.Emerald, "ASKED OF YOU": pal.Orange, "NEW COMMITS SINCE YOUR REVIEW": pal.Gold, "DRAFT": pal.TextDim}[row.head]
			if tone == 0 {
				tone = pal.Cyan
			}
			(&pen{sc: c.Screen, x: r.X + 2, y: y, end: r.X + r.W, bg: pal.Bg}).text(row.head, tone, true).text("  "+strconv.Itoa(row.count), pal.Muted, false)
			continue
		}
		bg, focus := pal.Bg, i == cursor
		if focus {
			bg = pal.FocusBg
			c.Screen.FillRect(render.Rect{X: r.X, Y: y, W: r.W, H: 1}, ' ', pal.Text, bg, 0)
			c.Screen.DrawText(r.X, y, 1, "▌", pal.Focus, bg, 0)
		}
		c.Screen.DrawStarGutter(r.X+1, y, s.Starred(row.rec), bg, pal)
		w := &pen{sc: c.Screen, x: r.X + 3, y: y, end: r.X + r.W, bg: bg, palette: pal}
		tone := pal.SemanticColor(row.need.Tone)
		w.cell(row.need.Mark, 2, tone, true)
		rec := row.rec
		w.cell(shortRepo(rec.StringProp("repo")), cols.repo, pal.Text, focus)
		w.cell("#"+rec.StringProp("number"), cols.num, pal.Cyan, false)
		w.cell(domain.OthersText(rec.Title()), cols.title, pal.Text, focus || row.need.New)
		w.cell(row.need.Why, cols.why, tone, false)
		if cols.detail > 0 {
			w.cell(domain.OthersText(row.need.Detail), cols.detail, pal.TextDim, false)
		}
		if cols.account > 0 {
			w.cell(rec.StringProp("account"), cols.account, pal.Violet, false)
		}
		w.cell(domain.Ago(row.need.Waits, now), cols.age, pal.TextDim, false)
		if cols.size > 0 {
			size := row.need.Size
			if review {
				size = fmt.Sprintf("%-2s %s", row.need.SizeTag, size)
			}
			w.cell(size, cols.size, pal.TextDim, false)
		}
	}
	if len(rows) > room {
		c.Screen.DrawScrollBadge(r.X+r.W-1, r.Y, top, min(room, len(rows)-top), len(rows), pal, pal.Bg)
	}
}

// shortRepo is the name of a repo without its owner, which the detail shows.
func shortRepo(repo string) string {
	if _, name, ok := strings.Cut(repo, "/"); ok {
		return domain.OthersText(name)
	}
	return domain.OthersText(repo)
}

func (p *Page) drawDetail(c page.Canvas, s page.Snapshot, r render.Rect, row row, st state) {
	pal, rec, now := c.Palette, row.rec, s.Now()
	y := r.Y
	line := func() *pen {
		w := &pen{sc: c.Screen, x: r.X, y: y, end: r.X + r.W, bg: pal.Bg, palette: pal}
		y++
		return w
	}
	fact := func(name, value string, fg vt.Color) {
		if value != "" && y < r.Y+r.H {
			line().cell(name, 10, pal.TextDim, false).text(domain.OthersText(value), fg, false)
		}
	}
	line().text(domain.OthersText(rec.StringProp("repo"))+" #"+rec.StringProp("number"), pal.Cyan, true)
	line().text(domain.OthersText(rec.Title()), pal.Text, true)
	y++
	head := "WHY IT NEEDS YOU"
	if row.need.Group == domain.PullWaiting || row.need.Group == domain.PullDraft || row.need.Group == domain.PullAskedTeam {
		head = "WHERE IT STANDS"
	}
	line().text(head, pal.Orange, true)
	line().text(row.need.Mark+" "+row.need.Why, pal.SemanticColor(row.need.Tone), false)
	if row.need.Detail != "" {
		line().text("  "+domain.OthersText(row.need.Detail), pal.TextDim, false)
	}
	y++
	line().text("FACTS", pal.TextDim, true)
	if !row.need.Mine {
		fact("By", rec.StringProp("author"), pal.Text)
	}
	fact("As", rec.StringProp("account"), pal.Violet)
	fact("Branch", rec.StringProp("branch")+" → "+rec.StringProp("base"), pal.Text)
	fact("Size", fmt.Sprintf("%s  %s in %d files", row.need.SizeTag, row.need.Size, rec.IntProp("files")), pal.Text)
	failed, pending, total := rec.IntProp("checksFailed"), rec.IntProp("checksPending"), rec.IntProp("checksTotal")
	switch {
	case total == 0:
		fact("Checks", "none", pal.TextDim)
	case failed > 0:
		fact("Checks", fmt.Sprintf("%d of %d fail", failed, total), pal.Crimson)
	case pending > 0:
		fact("Checks", fmt.Sprintf("%d of %d still run", pending, total), pal.Cyan)
	default:
		fact("Checks", fmt.Sprintf("%d of %d pass", total, total), pal.Emerald)
	}
	fact("Review", strings.ReplaceAll(rec.StringProp("reviewDecision"), "_", " "), pal.Text)
	fact("Comments", map[bool]string{true: strconv.Itoa(rec.IntProp("openComments")) + " open"}[rec.IntProp("openComments") > 0], pal.Gold)
	fact("Task", s.TaskTitle(rec.StringProp("taskId")), pal.Cyan)
	y++
	line().text("READ BY BRIGHT", pal.TextDim, true)
	if read, ok := st.last[rec.StringProp("account")]; ok {
		fact("Read", ago(read.At, now), pal.Text)
	}
	fact("Changed", ago(domain.PullTime(rec, "changedAt"), now), pal.Text)
	y++
	if y+2 < r.Y+r.H {
		line().text("enter open · o browser · D diff", pal.Muted, false)
		line().text("space seen or new · a approve (asks)", pal.Muted, false)
	}
}

func (p *Page) drawReads(c page.Canvas, s page.Snapshot, r render.Rect) {
	pal, now := c.Palette, s.Now()
	head := &pen{sc: c.Screen, x: r.X + 2, y: r.Y, end: r.X + r.W, bg: pal.Bg, palette: pal}
	wide := r.W >= 90
	head.cell("WHEN", 16, pal.Muted, false).cell("ACCOUNT", 12, pal.Muted, false)
	if wide {
		head.cell("TOOK", 7, pal.Muted, false)
	}
	head.cell("OPEN", 6, pal.Muted, false).cell("CHANGED", 9, pal.Muted, false)
	if wide {
		head.cell("CALLS", 7, pal.Muted, false).cell("LEFT", 7, pal.Muted, false)
	}
	head.cell("RESULT", 40, pal.Muted, false)
	if len(p.reads) == 0 {
		c.Screen.DrawTruncated(r.X+2, r.Y+2, r.W-3, "Nothing was read yet. The Bright daemon reads your pull requests; R asks it to read now.", pal.TextDim, pal.Bg, 0)
		return
	}
	room, top := r.H-1, 0
	if p.at[tabReading] >= room {
		top = p.at[tabReading] - room + 1
	}
	for i := top; i < len(p.reads) && i-top < room; i++ {
		read, y := p.reads[i], r.Y+1+i-top
		bg := pal.Bg
		if i == p.at[tabReading] {
			bg = pal.FocusBg
			c.Screen.FillRect(render.Rect{X: r.X, Y: y, W: r.W, H: 1}, ' ', pal.Text, bg, 0)
			c.Screen.DrawText(r.X, y, 1, "▌", pal.Focus, bg, 0)
		}
		w := &pen{sc: c.Screen, x: r.X + 2, y: y, end: r.X + r.W, bg: bg, palette: pal}
		if read.Asked {
			w.cell(ago(read.At, now), 16, pal.Cyan, false).cell("", 12, pal.Text, false).text("asked for; the reader takes it in a moment", pal.Cyan, false)
			continue
		}
		w.cell(read.At.Local().Format("15:04")+"  "+domain.Ago(read.At, now), 16, pal.Text, false)
		w.cell(read.Account, 12, pal.Violet, false)
		if wide {
			w.cell(fmt.Sprintf("%.1fs", read.Took.Seconds()), 7, pal.TextDim, false)
		}
		if read.Error != "" {
			w.cell("", 6, pal.Text, false).cell("", 9, pal.Text, false)
		} else {
			w.cell(strconv.Itoa(read.Items), 6, pal.Text, false)
			w.cell(map[bool]string{true: strconv.Itoa(read.Changed), false: "nothing"}[read.Changed > 0], 9, map[bool]vt.Color{true: pal.Gold, false: pal.TextDim}[read.Changed > 0], false)
		}
		if wide {
			w.cell(strconv.Itoa(read.Used), 7, pal.TextDim, false).cell(map[bool]string{true: strconv.Itoa(read.Left)}[read.Max > 0], 7, pal.TextDim, false)
		}
		switch {
		case read.Error != "":
			w.text(read.Error, pal.Crimson, false)
		case read.Note != "":
			w.text("read · "+read.Note, pal.Gold, false)
		case read.Changed == 0:
			w.text("read · nothing written", pal.TextDim, false)
		default:
			w.text("read · "+map[bool]string{true: "1 record", false: strconv.Itoa(read.Changed) + " records"}[read.Changed == 1]+" written", pal.Emerald, false)
		}
	}
}
