// Package prs is the Pull requests page: the owner's own pull requests, what needs them first.
// Those that wait for the owner's review are on the page for what others want. How it looks is in view.json.
package prs

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/cycles"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/page/readlog"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var view []byte

// OpenOne is the action that shows one pull request on its page. That page notes that the owner has seen it.
const OpenOne = "ui.page.pull"

// ReadNow is the action that asks the reader to read at once.
const ReadNow = "prs.read_now"

var text, toned, flag = declarative.Text, declarative.Toned, declarative.Flag

func pick[T any](b bool, t, f T) T {
	if b {
		return t
	}
	return f
}
func Spec() page.Spec {
	// Normal-mode page keys (enter/R/s/S/space/d/z) live in minor.page.prs; tab/backtab run via minor.trait.tabs.
	// b stays in Go because the shell intercepts b as word-motion before keymap lookup.
	return page.Spec{
		New:    func() page.Page { return newPage() },
		Cycles: cycles.All(cycles.Pair(cycles.Subtab, "", "others", "others")),
		Keys:   []page.Key{{Name: "b", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "group"}}},
	}
}

// AwayKeys are the keys that put pull requests away in Mabuchii and bring them back. The page for what others want has the same.
func AwayKeys() []page.Key {
	return []page.Key{
		{Name: "space", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "mark"}},
		{Name: "d", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "archive"}},
		{Name: "z", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "snooze"}},
	}
}

// Page keeps the host, archived pull requests and read log.
type Page struct {
	host     *declarative.Host
	archived []domain.Record
	log      readlog.Log
	rows     []row
	width    int
	ruler    *render.Screen
}

type row struct {
	key, fold, away string
	rec             domain.Record
	need            domain.PullNeed
	until           time.Time
}

func newPage() *Page {
	p := &Page{ruler: render.NewScreen(1, 1)}
	p.host = declarative.New(declarative.Spec{
		View: view, Arrange: presenter.NewOutline, Outline: presenter.OutlineRules{Closed: true},
		HeadingLines: 1, MinW: 30, MinH: 5, Chrome: 5, Read: p.read, Do: p.do,
		Painters: map[string]declarative.Painter{
			"readlog": func(at declarative.Place) { p.log.Summary(at.Canvas, at.Snapshot) },
			"dots": func(at declarative.Place) {
				page.DrawRightDots(at.Canvas.Screen, at.Rect.X+10, at.Rect.X+at.Rect.W, at.Rect.Y, p.host.Record(at.Line), at.Back, at.Canvas.Palette, at.Snapshot)
			},
			"detailDots": func(at declarative.Place) {
				dotstrip.DrawRecordIn(at.Canvas.Screen, at.Clip, p.host.Record(at.Line), at.Back, at.Canvas.Palette, at.Snapshot)
			},
		},
	})
	return p
}

func (p *Page) WakeAt() time.Time                                { return time.Now().Add(5 * time.Second) }
func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect { return p.host.Do(in, s) }
func (p *Page) Keep(s page.Snapshot) any                         { return p.host.Keep(s) }
func (p *Page) Resume(raw json.RawMessage, s page.Snapshot)      { p.host.Resume(raw, s) }
func (p *Page) Draw(c page.Canvas, s page.Snapshot)              { p.width = c.Area.W; p.host.Draw(c, s) }
func (p *Page) Facts(s page.Snapshot) page.Facts {
	f := p.host.Facts(s)
	f.Cursor.InHistory = false // the cursor stays on its pull request, wherever that stands when the owner comes back
	f.ModeFor, f.NewKind, f.Badge, f.Extra = "*", "pr", page.Badge{Text: "⑂ Pull requests", Color: "pink"}, map[string]string{}
	if p.log.Loaded() {
		f.Extra["loaded"] = "true"
	}
	return f
}
func (p *Page) do(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	if in, ok := in.(page.ShowReads); ok {
		p.log.Show(in)
		p.archived = in.Archived
		return nil, true
	}
	if cmd, ok := in.(page.Command); ok {
		return p.command(cmd, s), true
	}
	return nil, false
}

func (p *Page) command(in page.Command, s page.Snapshot) []page.Effect {
	set := func(id, val, say string) []page.Effect {
		return []page.Effect{page.Patch{Ref: domain.Ref{Kind: "setting", ID: id}, Props: map[string]any{"value": val}}, page.Status{Text: say}}
	}
	col, back := strings.CutPrefix(setting(s, domain.PullsSortSetting, "need"), "-")
	switch in.Name {
	case "others":
		return []page.Effect{page.GoTo{Page: domain.NoisePage}}
	case "read":
		return []page.Effect{page.Run{Action: ReadNow}}
	case "group":
		all := domain.PullGroupings()
		next := all[(slices.Index(all, setting(s, domain.PullsGroupSetting, domain.PullsByAccount))+1)%len(all)]
		p.host.Reset()
		return set(domain.PullsGroupSetting, next, pick(next == domain.PullsByNone, "One list, without groups", "Grouped by "+next))
	case "sort":
		all := domain.PullSorts()
		next := all[(slices.Index(all, col)+1)%len(all)]
		return set(domain.PullsSortSetting, next, "Sorted by "+next)
	case "reverse":
		return set(domain.PullsSortSetting, pick(back, col, "-"+col), "Sorted by "+col+pick(back, "", ", turned round"))
	}
	i, ok := p.host.Current()
	if !ok || i >= len(p.rows) {
		return nil
	}
	r := p.rows[i]
	switch {
	case r.fold != "" && in.Name == "open":
		p.host.SetOpen(r.key, !p.host.Open(r.key))
	case r.fold == "" && in.Name == "open":
		return []page.Effect{page.Run{Action: OpenOne, Args: map[string]any{"id": r.rec.ID}}}
	case r.fold == "" && (in.Name == "mark" || in.Name == "archive" || in.Name == "snooze"):
		var marked []domain.Record
		for _, o := range p.rows {
			if o.fold == "" && o.rec.BoolProp("marked") {
				marked = append(marked, o.rec)
			}
		}
		return AwayEffects(in, r.rec, marked, s.Now())
	}
	return nil
}

func (p *Page) read(s page.Snapshot) declarative.Reading {
	all := p.pulls(s)
	grouping, sort := setting(s, domain.PullsGroupSetting, domain.PullsByAccount), setting(s, domain.PullsSortSetting, "need")
	slices.SortStableFunc(all, func(a, b row) int { return domain.PullLess(sort, a.rec, b.rec, a.need, b.need) })
	groups, awayBy := map[string][]row{}, map[string][]row{}
	var names []string
	for _, r := range all {
		if r.away != "" {
			awayBy[r.away] = append(awayBy[r.away], r)
		} else {
			name := domain.PullGroupOf(r.rec, grouping)
			if len(groups[name]) == 0 {
				names = append(names, name)
			}
			groups[name] = append(groups[name], r)
		}
	}
	slices.Sort(names)
	var rows []row
	var lines []declarative.Line
	st, now := p.log.State(), s.Now()
	addPR := func(r row, section string, under, count int) {
		rows = append(rows, r)
		lines = append(lines, declarative.Line{Key: r.key, Section: section, Heading: section != "", Under: under, Record: r.rec,
			Values: func() []value.Field { return p.prValues(r, section, count, st, s, now) }})
	}
	for _, name := range names {
		for _, r := range groups[name] {
			addPR(r, name, 0, len(groups[name]))
		}
	}
	for _, how := range []string{domain.PullSnoozed, domain.PullArchived} {
		if in := awayBy[how]; len(in) > 0 {
			recs := make([]domain.Record, len(in))
			for i, r := range in {
				recs[i] = r.rec
			}
			k := "fold:" + how
			rows = append(rows, row{key: k, fold: how})
			under, open := len(rows), p.host.Open(k)
			note := FoldNote(how, recs, open, now)
			lines = append(lines, declarative.Line{Key: k, Values: func() []value.Field {
				return []value.Field{flag("fold", true), declarative.Words("foldHead",
					declarative.Word{Text: pick(open, "▾ ", "▸ ") + strings.ToUpper(how), Tone: "dim", Bold: true},
					declarative.Word{Text: "  " + strconv.Itoa(len(in)), Tone: "muted"}, declarative.Word{Text: "   " + note, Tone: "muted"})}
			}})
			for _, r := range in {
				addPR(r, "", under, 0)
			}
		}
	}
	p.rows = rows
	oneAccount := grouping == domain.PullsByAccount || len(readlog.Accounts(p.log.Reads(), s)) < 2
	emptyMsg := pick(len(st.Last) == 0, "Nothing was read yet, so there is nothing to show.", "No open pull requests of yours.")
	return declarative.Reading{Lines: lines, Values: func() []value.Field {
		return []value.Field{declarative.Words("head", p.headWords(all, s)...), flag("oneAccount", oneAccount), text("emptyMsg", emptyMsg)}
	}}
}
func (p *Page) headWords(all []row, s page.Snapshot) []declarative.Word {
	open, fresh := 0, 0
	for _, r := range all {
		if r.away == "" {
			open++
			fresh += pick(r.need.New, 1, 0)
		}
	}
	out := []declarative.Word{{Text: "Your pull requests  ", Tone: "text", Bold: true}, {Text: strconv.Itoa(open) + " open", Tone: "dim"}}
	if fresh > 0 {
		out = append(out, declarative.Word{Text: "  ● " + strconv.Itoa(fresh) + " new", Tone: "orange", Bold: true})
	}
	if n, news := reviews(s); n > 0 {
		out = append(out, declarative.Word{Text: "   ·   ", Tone: "muted"},
			declarative.Word{Text: pick(n == 1, "1 review waits for you", strconv.Itoa(n)+" reviews wait for you"), Tone: "cyan"},
			declarative.Word{Text: pick(news > 0, " ● "+strconv.Itoa(news)+" new", ""), Tone: "orange", Bold: true},
			declarative.Word{Text: " on " + setting(s, domain.NoiseTitleSetting, domain.NoiseTitle) + " (tab)", Tone: "muted"})
	}
	used := 0
	for _, w := range out {
		used += len([]rune(w.Text))
	}
	pk := func(cmd, fb string) string { return page.CommandKey(s, "prs", cmd, 0, fb) }
	groupKey, sortKey, revKey := pk("group", "b"), pk("sort", "s"), pk("reverse", "S")
	archKey, snoozeKey, markKey, readKey := pk("archive", "d"), pk("snooze", "z"), pk("mark", "space"), pk("read", "R")
	longHint := page.JoinHints(
		page.Hint("by "+setting(s, domain.PullsGroupSetting, domain.PullsByAccount), groupKey),
		page.HintWith(" ", "sort "+setting(s, domain.PullsSortSetting, "need"), sortKey, revKey),
		page.Hint("archive", archKey),
		page.Hint("snooze", snoozeKey),
		page.Hint("mark", markKey),
		page.Hint("read", readKey),
	)
	shortHint := page.JoinHints(
		page.Hint("group", groupKey),
		page.Hint("sort", sortKey),
		page.Hint("archive", archKey),
		page.Hint("snooze", snoozeKey),
	)
	for _, hint := range []string{longHint, shortHint} {
		if p.width-3-used > len([]rune(hint))+4 {
			return append(out, declarative.Word{Text: "   " + hint, Tone: "muted"})
		}
	}
	return out
}
func (p *Page) prValues(r row, section string, count int, st readlog.State, s page.Snapshot, now time.Time) []value.Field {
	rec, tone, mark, markTone := r.rec, r.need.Tone, r.need.Mark, r.need.Tone
	if rec.BoolProp("marked") {
		mark, markTone = "☑", "focus"
	} else if r.away != "" {
		tone, markTone, mark = "dim", "orange", pick(domain.PullNewsAway(rec), "●", " ")
	}
	checks, checksTone := "none", "dim"
	if f, pend, tot := rec.IntProp("checksFailed"), rec.IntProp("checksPending"), rec.IntProp("checksTotal"); f > 0 {
		checks, checksTone = fmt.Sprintf("%d of %d fail", f, tot), "crimson"
	} else if pend > 0 {
		checks, checksTone = fmt.Sprintf("%d of %d still run", pend, tot), "cyan"
	} else if tot > 0 {
		checks, checksTone = fmt.Sprintf("%d of %d pass", tot, tot), "emerald"
	}
	rd, hasRd := st.Last[rec.StringProp("account")]
	_, short, hasSlash := strings.Cut(rec.StringProp("repo"), "/")
	dotRows := dotstrip.RecordRows(rec, s)
	return []value.Field{
		flag("fold", false), flag("starred", s.Starred(rec)), flag("isNew", r.need.New), flag("detailDots", dotRows > 0), text("dotsPad", dotstrip.PadLines(dotRows)),
		declarative.Words("sectionHead", declarative.Word{Text: section, Tone: "violet", Bold: true}, declarative.Word{Text: "  " + strconv.Itoa(count), Tone: "muted"}),
		toned("mark", mark, markTone), text("repo", domain.OthersText(pick(hasSlash, short, rec.StringProp("repo")))), text("num", "#"+rec.StringProp("number")),
		text("title", domain.OthersText(rec.Title())), {Name: "dotsW", Value: value.IntOf(60 - page.DrawRightDots(p.ruler, 10, 60, -1, rec, 0, render.Palette{}, s))},
		toned("why", r.need.Why, tone), text("detail", domain.OthersText(r.need.Detail)), text("account", rec.StringProp("account")),
		text("age", pick(r.away == domain.PullSnoozed, "z "+r.until.Local().Format("Mon"), domain.Since(r.need.Waits, now))), text("size", r.need.Size),
		text("dRepo", domain.OthersText(rec.StringProp("repo"))+" #"+rec.StringProp("number")),
		text("dNeedHead", pick(r.need.Group == domain.PullWaiting || r.need.Group == domain.PullDraft || r.need.Group == domain.PullAskedTeam, "WHERE IT STANDS", "WHY IT NEEDS YOU")),
		toned("dNeedLine", r.need.Mark+" "+r.need.Why, r.need.Tone), text("dDetail", "  "+domain.OthersText(r.need.Detail)),
		text("dAuthor", pick(!r.need.Mine, domain.OthersText(rec.StringProp("author")), "")), text("dBranch", domain.OthersText(rec.StringProp("branch")+" → "+rec.StringProp("base"))),
		text("dSize", fmt.Sprintf("%s  %s in %d files", r.need.SizeTag, r.need.Size, rec.IntProp("files"))), toned("dChecks", checks, checksTone),
		text("dReview", strings.ReplaceAll(rec.StringProp("reviewDecision"), "_", " ")), text("dComments", pick(rec.IntProp("openComments") > 0, strconv.Itoa(rec.IntProp("openComments"))+" open", "")),
		text("dTask", s.TaskTitle(rec.StringProp("taskId"))), text("dRead", pick(hasRd, readlog.Ago(rd.At, now), "")), text("dChanged", readlog.Ago(domain.PullTime(rec, "changedAt"), now)),
	}
}

func (p *Page) pulls(s page.Snapshot) (out []row) {
	limits, now := domain.PullSizes(setting(s, domain.PullsSizesSetting, "")), s.Now()
	all := slices.DeleteFunc(slices.Collect(s.Records("pr")), func(r domain.Record) bool { return r.BoolProp("archived") })
	for _, rec := range append(all, p.archived...) {
		need := domain.PullNeedOf(rec, limits)
		if need.Group != "" && need.Mine && searchbox.Shared(s, rec.Title(), rec.StringProp("repo"), rec.StringProp("number"), rec.StringProp("author"), rec.StringProp("branch")) {
			away, until := domain.PullAway(rec, now)
			out = append(out, row{key: rec.ID, rec: rec, need: need, away: away, until: until})
		}
	}
	return out
}
func reviews(s page.Snapshot) (n, fresh int) {
	for _, w := range domain.PullWants(slices.Collect(s.Records("pr")), domain.PullSizes(setting(s, domain.PullsSizesSetting, "")), s.Now()) {
		if w.Group == domain.WantNeedsYou && w.Away == "" {
			n++
			fresh += pick(w.New, 1, 0)
		}
	}
	return n, fresh
}
func setting(s page.Snapshot, id, or string) string {
	rec, _ := s.Record(domain.Ref{Kind: "setting", ID: id})
	return cmp.Or(strings.TrimSpace(rec.StringProp("value")), or)
}
