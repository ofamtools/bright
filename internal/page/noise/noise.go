// Package noise is the page for what other people want from the owner: the noise goes in, and
// what matters stands out. A row is a domain.Want from any source; reviews of pull requests are
// the first. Its second tab shows every read that Bright made of those sources by itself. The
// title of the page is a setting. How it looks is in view.json.
package noise

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mattn/go-runewidth"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/cycles"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/prs"
	"ofam.dev/mabuchii/internal/page/readlog"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var view []byte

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
	return page.Spec{New: func() page.Page { return newPage() }, Cycles: cycles.All(cycles.Stepping(cycles.Subtab, "tab")), Keys: append([]page.Key{
		key("tab", page.Command{Name: "tab", N: 1}),
		key("backtab", page.Command{Name: "tab", N: -1}),
		key("enter", page.Command{Name: "open"}),
		key("R", page.Command{Name: "read"}),
	}, prs.AwayKeys()...)}
}

// Page keeps where the owner is: the tab, the row of each tab, and which folded groups are open.
type Page struct {
	host      *declarative.Host
	tab       int
	readingAt int
	open      prs.Folds
	archived  []domain.Record
	log       readlog.Log
	items     []item
	width     int
	ruler     *render.Screen
}

type item struct {
	fold string
	want domain.Want
}

func newPage() *Page {
	p := &Page{ruler: render.NewScreen(1, 1)}
	p.host = declarative.New(declarative.Spec{
		View: view, Arrange: presenter.NewList, HeadingLines: 1, MinW: 30, MinH: headLines + 2, Chrome: headLines + 2,
		Read: p.read, Do: p.do,
		Painters: map[string]declarative.Painter{
			"summary": func(at declarative.Place) { p.log.Summary(at.Canvas, at.Snapshot) },
			"reading": func(at declarative.Place) { p.log.Table(at.Canvas, at.Snapshot, at.Rect, p.readingAt) },
			"dots": func(at declarative.Place) {
				page.DrawRightDots(at.Canvas.Screen, at.Rect.X+10, at.Rect.X+at.Rect.W, at.Rect.Y, p.host.Record(at.Line), at.Back, at.Canvas.Palette, at.Snapshot)
			},
		},
	})
	return p
}

// Title is the name of the page as the owner set it.
func Title(s page.Snapshot) string {
	rec, _ := s.Record(domain.Ref{Kind: "setting", ID: domain.NoiseTitleSetting})
	return cmp.Or(strings.TrimSpace(rec.StringProp("value")), domain.NoiseTitle)
}

func (p *Page) wants(s page.Snapshot) []domain.Want {
	var pulls []domain.Record
	for rec := range s.Records("pr") {
		if !rec.BoolProp("archived") {
			pulls = append(pulls, rec)
		}
	}
	pulls = append(pulls, p.archived...)
	size, _ := s.Record(domain.Ref{Kind: "setting", ID: domain.PullsSizesSetting})
	return slices.DeleteFunc(domain.PullWants(pulls, domain.PullSizes(size.StringProp("value")), s.Now()), func(w domain.Want) bool {
		return !searchbox.Shared(s, w.What, w.Who, w.Where, w.Wants)
	})
}

func (p *Page) record(s page.Snapshot, ref domain.Ref) (domain.Record, bool) {
	if i := slices.IndexFunc(p.archived, func(rec domain.Record) bool { return rec.Ref() == ref }); i >= 0 {
		return p.archived[i], true
	}
	return s.Record(ref)
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	f := p.host.Facts(s)
	f.Badge = page.Badge{Text: "◉ " + Title(s), Color: "orange"}
	f.Extra = map[string]string{"tab": []string{"wants", "reading"}[p.tab]}
	if p.tab == tabWants {
		f.ModeFor = "*"
	} else {
		f.Cursor = page.Cursor{At: p.readingAt, Size: p.log.Len(), Chrome: headLines + 2, RowHeight: 1}
		f.Focused, f.HasFocused = domain.Record{}, false
	}
	if p.log.Loaded() {
		f.Extra["loaded"] = "true"
	}
	return f
}

// WakeAt keeps "2 min ago" true, and takes in a read that ended meanwhile.
func (p *Page) WakeAt() time.Time                                { return time.Now().Add(5 * time.Second) }
func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect { return p.host.Do(in, s) }
func (p *Page) Draw(c page.Canvas, s page.Snapshot)              { p.width = c.Area.W; p.host.Draw(c, s) }

func (p *Page) do(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	switch in := in.(type) {
	case page.ShowReads:
		p.log.Show(in)
		p.archived = in.Archived
		return nil, true
	case page.Settle:
		p.readingAt = max(0, min(p.readingAt, p.log.Len()-1))
	case page.Select:
		if p.tab == tabReading {
			p.readingAt = max(0, min(in.Index, p.log.Len()-1))
			return nil, true
		}
	case page.Click, page.Wheel:
		return nil, true
	case page.Command:
		return p.command(in, s), true
	}
	return nil, false
}

func (p *Page) command(in page.Command, s page.Snapshot) []page.Effect {
	switch in.Name {
	case "tab":
		p.tab = ((p.tab+in.N)%tabs + tabs) % tabs
	case "read":
		return []page.Effect{page.Run{Action: "prs.read_now"}}
	case "open", "mark", "archive", "snooze":
		i, ok := p.host.Current()
		if p.tab != tabWants || !ok || i >= len(p.items) {
			return nil
		}
		it := p.items[i]
		if it.fold != "" {
			if in.Name == "open" {
				p.open.Toggle(it.fold)
			}
			return nil
		}
		if in.Name == "open" {
			return []page.Effect{page.Run{Action: prs.OpenOne, Args: map[string]any{"id": it.want.Opens.ID}}}
		}
		focus, found := p.record(s, it.want.Opens)
		if !found {
			return nil
		}
		var marked []domain.Record
		for _, o := range p.items {
			if rec, ok := p.record(s, o.want.Opens); ok && o.fold == "" && o.want.Marked {
				marked = append(marked, rec)
			}
		}
		return prs.AwayEffects(in, focus, marked, s.Now())
	}
	return nil
}

func (p *Page) read(s page.Snapshot) declarative.Reading {
	all, needs, fresh := p.wants(s), 0, 0
	for _, w := range all {
		if w.Group == domain.WantNeedsYou && w.Away == "" {
			needs++
			if w.New {
				fresh++
			}
		}
	}
	multi := len(readlog.Accounts(p.log.Reads(), s)) > 1
	p.items = nil
	var lines []declarative.Line
	addWant := func(w domain.Want, sec string, heading bool, groupHead []declarative.Word) {
		rec, _ := p.record(s, w.Opens)
		p.items = append(p.items, item{want: w})
		lines = append(lines, declarative.Line{
			Key: w.Opens.String(), Section: sec, Heading: heading, Record: rec,
			Values: func() []value.Field { return p.wantFields(w, rec, groupHead, multi, s) },
		})
	}
	for _, g := range domain.WantGroups() {
		var in []domain.Want
		for _, w := range all {
			if w.Group == g[0] && w.Away == "" {
				in = append(in, w)
			}
		}
		if len(in) == 0 {
			continue
		}
		tone := map[string]string{"NEEDS YOU": "orange", "WORTH KNOWING": "cyan"}[g[1]]
		head := []declarative.Word{{Text: g[1], Tone: tone, Bold: true}, {Text: "  " + strconv.Itoa(len(in)), Tone: "muted"}}
		for _, w := range in {
			addWant(w, g[1], true, head)
		}
	}
	for _, how := range []string{domain.PullSnoozed, domain.PullArchived} {
		var in []domain.Want
		var recs []domain.Record
		for _, w := range all {
			if w.Away == how {
				rec, _ := p.record(s, w.Opens)
				in, recs = append(in, w), append(recs, rec)
			}
		}
		if len(in) == 0 {
			continue
		}
		head := []declarative.Word{
			{Text: map[bool]string{true: "▾ ", false: "▸ "}[p.open.Has(how)] + strings.ToUpper(how), Tone: "dim", Bold: true},
			{Text: "  " + strconv.Itoa(len(in)), Tone: "muted"},
			{Text: "   " + prs.FoldNote(how, recs, p.open.Has(how), s.Now()), Tone: "muted"},
		}
		p.items = append(p.items, item{fold: how})
		lines = append(lines, declarative.Line{
			Key: "fold:" + how, Section: "fold:" + how,
			Values: func() []value.Field {
				return []value.Field{declarative.Flag("isFold", true), declarative.Words("foldHead", head...)}
			},
		})
		if p.open.Has(how) {
			for _, w := range in {
				addWant(w, "fold:"+how, false, nil)
			}
		}
	}
	return declarative.Reading{Lines: lines, Values: func() []value.Field { return p.pageValues(s, needs, fresh, multi) }}
}

func (p *Page) pageValues(s page.Snapshot, needs, fresh int, multi bool) []value.Field {
	title, wantsTab, freshText := Title(s)+"   ", " For you "+strconv.Itoa(needs)+" ", ""
	if fresh > 0 {
		freshText = "● " + strconv.Itoa(fresh) + " new"
	}
	hint := "tab next · d archive · z snooze · space mark · R read"
	used := runewidth.StringWidth(title) + runewidth.StringWidth(wantsTab) + 1 + runewidth.StringWidth(freshText) + 2 + len(" Reading ") + 2
	if p.width-3-used <= len(hint)+2 {
		hint = ""
	}
	empty := "Nobody wants anything from you just now."
	if p.log.Len() == 0 {
		empty = "Nothing was read yet, so there is nothing to show."
	}
	return []value.Field{
		declarative.Text("title", title), declarative.Text("wantsTab", wantsTab), declarative.Text("fresh", freshText),
		declarative.Text("hint", hint), declarative.Text("tab", []string{"wants", "reading"}[p.tab]),
		declarative.Flag("multiAccount", multi), declarative.Text("empty", empty),
	}
}

func (p *Page) wantFields(w domain.Want, rec domain.Record, groupHead []declarative.Word, multi bool, s page.Snapshot) []value.Field {
	tone, mark, markTone := w.Tone, w.Mark, w.Tone
	switch {
	case w.Marked:
		mark, markTone = "☑", "focus"
	case w.Away != "":
		tone, mark, markTone = "dim", map[bool]string{true: "●", false: " "}[w.News], "orange"
	}
	since := domain.Since(w.Since, s.Now())
	if w.Away == domain.PullSnoozed {
		since = "z " + w.Until.Local().Format("Mon")
	}
	whatW := p.whatWidth(multi)
	end := page.DrawRightDots(p.ruler, 10, whatW-1, -1, rec, 0, render.Palette{}, s)
	return []value.Field{
		declarative.Words("groupHead", groupHead...), declarative.Flag("starred", s.Starred(rec)), declarative.Flag("isNew", w.New),
		declarative.Toned("mark", mark, cmp.Or(markTone, "text")), declarative.Text("from", map[string]string{domain.PullsSource: "GitHub"}[w.Source]),
		declarative.Text("who", w.Who), declarative.Text("where", w.Where), declarative.Text("what", w.What),
		{Name: "dotsW", Value: value.IntOf(max(0, whatW-1-end))}, declarative.Toned("wants", w.Wants, cmp.Or(tone, "text")),
		declarative.Text("account", w.Account), declarative.Text("since", since), declarative.Text("size", w.Size), declarative.Text("reason", w.Reason),
	}
}

func (p *Page) whatWidth(multi bool) int {
	w, who, where, wants, since, size, why, from, as := p.width, 10, 22, 18, 7, 0, 0, 0, 0
	if w < 70 {
		where, wants = 0, 16
	}
	if w >= 96 {
		size, from = 15, 8
	}
	if w >= 108 && multi {
		as = 10
	}
	if w >= 130 {
		why = 32
	}
	return max(10, w-5-from-who-where-wants-since-size-why-as)
}

func (p *Page) Keep(s page.Snapshot) any {
	return p.host.Keep(s,
		value.Field{Name: "tab", Value: value.IntOf(p.tab)},
		value.Field{Name: "reading", Value: value.IntOf(p.readingAt)},
		value.Field{Name: "folds", Value: value.TextOf(strings.Join(p.open.Names(), ","))},
	)
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k struct {
		Tab, Reading int
		Folds        string
	}
	if page.ReadKept(raw, &k) {
		p.tab, p.readingAt = max(0, min(k.Tab, tabs-1)), max(0, k.Reading)
		if k.Folds != "" {
			p.open.OpenOnly(strings.Split(k.Folds, ","))
		} else {
			p.open.OpenOnly(nil)
		}
	}
	p.host.Resume(raw, s)
}
