package prs

import (
	"fmt"
	"strconv"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/readlog"
	"bright/internal/render"
	"bright/internal/vt"
)

const (
	headLines   = 3   // tabs, what was read, trouble
	detailFrom  = 136 // from this width the row in focus is shown once more at the right
	detailWidth = 40
)

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	pal, a := c.Palette, c.Area
	c.Screen.FillRect(a, ' ', pal.Text, pal.Bg, 0)
	if a.H < headLines+2 || a.W < 30 {
		return
	}
	st := p.log.State()
	p.drawHead(c, s)
	p.log.Summary(c, s)
	body := render.Rect{X: a.X, Y: a.Y + headLines, W: a.W, H: a.H - headLines}
	rows := p.rows(s)
	list := body
	if a.W >= detailFrom {
		list.W = a.W - detailWidth - 3
		for y := body.Y; y < body.Y+body.H; y++ {
			c.Screen.DrawText(list.X+list.W+1, y, 1, "│", pal.Border, pal.Bg, 0)
		}
		if r, ok := p.focused(s); ok && r.fold == "" {
			p.drawDetail(c, s, render.Rect{X: list.X + list.W + 3, Y: body.Y, W: detailWidth, H: body.H}, r, st)
		}
	}
	p.drawList(c, s, list, rows, st)
}

// drawHead names the page, counts it, and leads over to the reviews that others ask for.
func (p *Page) drawHead(c page.Canvas, s page.Snapshot) {
	pal, a := c.Palette, c.Area
	open, fresh := 0, 0
	for _, r := range p.pulls(s) {
		if r.away == "" {
			open++
			fresh += b2i(r.need.New)
		}
	}
	w := &readlog.Pen{Screen: c.Screen, X: a.X + 2, Y: a.Y, End: a.X + a.W - 1, Bg: pal.Bg}
	w.Text("Your pull requests  ", pal.Text, true).Text(strconv.Itoa(open)+" open", pal.TextDim, false)
	if fresh > 0 {
		w.Text("  ● "+strconv.Itoa(fresh)+" new", pal.Orange, true)
	}
	if n, news := reviews(s); n > 0 {
		w.Text("   ·   ", pal.Muted, false).Text(map[bool]string{true: "1 review waits for you", false: strconv.Itoa(n) + " reviews wait for you"}[n == 1], pal.Cyan, false)
		if news > 0 {
			w.Text(" ● "+strconv.Itoa(news)+" new", pal.Orange, true)
		}
		w.Text(" on "+noiseTitle(s)+" (tab)", pal.Muted, false)
	}
	for _, hint := range []string{
		"b by " + setting(s, domain.PullsGroupSetting, domain.PullsByAccount) + " · s S sort " + setting(s, domain.PullsSortSetting, "need") + " · d archive · z snooze · space mark · R read",
		"b group · s sort · d archive · z snooze",
	} {
		if w.End-w.X > len([]rune(hint))+4 {
			w.Text("   "+hint, pal.Muted, false)
			break
		}
	}
}

// noiseTitle is the name of the page for what others want, as the owner set it.
func noiseTitle(s page.Snapshot) string {
	rec, _ := s.Record(domain.Ref{Kind: "setting", ID: domain.NoiseTitleSetting})
	if t := strings.TrimSpace(rec.StringProp("value")); t != "" {
		return t
	}
	return domain.NoiseTitle
}

// columns are the widths of a list that is w wide. A width of 0 leaves the column out.
type columns struct{ repo, num, title, why, detail, account, age, size int }

func columnsFor(w int, review, oneAccount bool) columns {
	c := columns{repo: 14, num: 6, why: 18, age: 6}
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

func (p *Page) drawList(c page.Canvas, s page.Snapshot, r render.Rect, rows []row, st readlog.State) {
	pal := c.Palette
	const review = false
	cols := columnsFor(r.W, review, setting(s, domain.PullsGroupSetting, domain.PullsByAccount) == domain.PullsByAccount || len(readlog.Accounts(p.log.Reads(), s)) < 2)
	head := &readlog.Pen{Screen: c.Screen, X: r.X + 5, Y: r.Y, End: r.X + r.W, Bg: pal.Bg}
	dim := pal.Muted
	head.Cell("REPO", cols.repo, dim, false).Cell("PR", cols.num, dim, false).Cell("TITLE", cols.title, dim, false)
	head.Cell(map[bool]string{true: "ASKED", false: "WHY"}[review], cols.why, dim, false)
	if cols.detail > 0 {
		head.Cell("DETAIL", cols.detail, dim, false)
	}
	if cols.account > 0 {
		head.Cell("AS", cols.account, dim, false)
	}
	head.Cell(map[bool]string{true: "WAITS", false: "AGE"}[review], cols.age, dim, false)
	if cols.size > 0 {
		head.Cell("SIZE", cols.size, dim, false)
	}
	if len(rows) == 0 {
		msg := "No open pull requests of yours."
		if review {
			msg = "Nothing waits for your review."
		}
		if len(st.Last) == 0 {
			msg = "Nothing was read yet, so there is nothing to show."
		}
		c.Screen.DrawTruncated(r.X+2, r.Y+2, r.W-3, msg, pal.TextDim, pal.Bg, 0)
		return
	}
	at := picks(rows)
	cursor := -1
	if len(at) > 0 {
		cursor = at[min(p.at, len(at)-1)]
	}
	room := r.H - 1
	top := 0
	if cursor >= room {
		top = cursor - room + 1
	}
	now := s.Now()
	for i := top; i < len(rows) && i-top < room; i++ {
		row, y := rows[i], r.Y+1+i-top
		bg, focus := pal.Bg, i == cursor
		if focus {
			bg = pal.FocusBg
			c.Screen.FillRect(render.Rect{X: r.X, Y: y, W: r.W, H: 1}, ' ', pal.Text, bg, 0)
			c.Screen.DrawText(r.X, y, 1, "▌", pal.Focus, bg, 0)
		}
		if row.head != "" {
			tone, sign := pal.Violet, ""
			if row.fold != "" {
				tone, sign = pal.TextDim, map[bool]string{true: "▾ ", false: "▸ "}[p.open.Has(row.fold)]
			}
			(&readlog.Pen{Screen: c.Screen, X: r.X + 2, Y: y, End: r.X + r.W, Bg: bg}).Text(sign+row.head, tone, true).Text("  "+strconv.Itoa(row.count), pal.Muted, false).Text("   "+row.note, pal.Muted, false)
			continue
		}
		c.Screen.MarkRecord(row.rec, render.Rect{X: r.X, Y: y, W: r.W, H: 1})
		c.Screen.DrawStarGutter(r.X+1, y, s.Starred(row.rec), bg, pal)
		w := &readlog.Pen{Screen: c.Screen, X: r.X + 3, Y: y, End: r.X + r.W, Bg: bg}
		tone := pal.SemanticColor(row.need.Tone)
		switch {
		case row.rec.BoolProp("marked"):
			w.Cell("☑", 2, pal.Focus, true)
		case row.away != "":
			tone = pal.TextDim
			w.Cell(map[bool]string{true: "●", false: " "}[domain.PullNewsAway(row.rec)], 2, pal.Orange, true)
		default:
			w.Cell(row.need.Mark, 2, tone, true)
		}
		rec := row.rec
		w.Cell(shortRepo(rec.StringProp("repo")), cols.repo, pal.Text, focus)
		w.Cell("#"+rec.StringProp("number"), cols.num, pal.Cyan, false)
		titleX := w.X
		titleEnd := page.DrawRightDots(c.Screen, titleX+10, titleX+cols.title-1, y, rec, bg, pal, s)
		w.Cell(domain.OthersText(rec.Title()), max(4, titleEnd-titleX), pal.Text, focus || row.need.New)
		w.X = titleX + cols.title
		w.Cell(row.need.Why, cols.why, tone, false)
		if cols.detail > 0 {
			w.Cell(domain.OthersText(row.need.Detail), cols.detail, pal.TextDim, false)
		}
		if cols.account > 0 {
			w.Cell(rec.StringProp("account"), cols.account, pal.Violet, false)
		}
		if row.away == domain.PullSnoozed {
			w.Cell("z "+row.until.Local().Format("Mon"), cols.age, pal.TextDim, false)
		} else {
			w.Cell(domain.Since(row.need.Waits, now), cols.age, pal.TextDim, false)
		}
		if cols.size > 0 {
			size := row.need.Size
			if review {
				size = fmt.Sprintf("%-2s %s", row.need.SizeTag, size)
			}
			w.Cell(size, cols.size, pal.TextDim, false)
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

func (p *Page) drawDetail(c page.Canvas, s page.Snapshot, r render.Rect, row row, st readlog.State) {
	pal, rec, now := c.Palette, row.rec, s.Now()
	y := r.Y
	line := func() *readlog.Pen {
		w := &readlog.Pen{Screen: c.Screen, X: r.X, Y: y, End: r.X + r.W, Bg: pal.Bg}
		y++
		return w
	}
	fact := func(name, value string, fg vt.Color) {
		if value != "" && y < r.Y+r.H {
			line().Cell(name, 10, pal.TextDim, false).Text(domain.OthersText(value), fg, false)
		}
	}
	line().Text(domain.OthersText(rec.StringProp("repo"))+" #"+rec.StringProp("number"), pal.Cyan, true)
	line().Text(domain.OthersText(rec.Title()), pal.Text, true)
	if n := page.DrawDetailDots(c.Screen, r.X, y, r.W, rec, pal.Bg, pal, s); n > 0 {
		y += n
	}
	y++
	head := "WHY IT NEEDS YOU"
	if row.need.Group == domain.PullWaiting || row.need.Group == domain.PullDraft || row.need.Group == domain.PullAskedTeam {
		head = "WHERE IT STANDS"
	}
	line().Text(head, pal.Orange, true)
	line().Text(row.need.Mark+" "+row.need.Why, pal.SemanticColor(row.need.Tone), false)
	if row.need.Detail != "" {
		line().Text("  "+domain.OthersText(row.need.Detail), pal.TextDim, false)
	}
	y++
	line().Text("FACTS", pal.TextDim, true)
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
	line().Text("READ BY BRIGHT", pal.TextDim, true)
	if read, ok := st.Last[rec.StringProp("account")]; ok {
		fact("Read", readlog.Ago(read.At, now), pal.Text)
	}
	fact("Changed", readlog.Ago(domain.PullTime(rec, "changedAt"), now), pal.Text)
	y++
	if y+2 < r.Y+r.H {
		line().Text("enter open · o browser · D diff", pal.Muted, false)
		line().Text("d archive · z snooze · u undo", pal.Muted, false)
	}
}
