package whatsnew

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/here"
	pval "ofam.dev/mabuchii/internal/page/value"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/value"
)

// The sections of a release, in their order.
const (
	secChanges  = "What changed"
	secKeys     = "Keys"
	secSettings = "Settings"
	secActions  = "Actions"
	secPages    = "Pages"
	secNouns    = "Nouns"
	relHead     = 4
	relFoot     = 4
)

func releasesOn(s page.Snapshot) (page.ReleaseHistory, bool) {
	h, ok := s.(page.ReleaseHistory)
	return h, ok && s.Flag(domain.WhatsNewReleaseSetting, true)
}

func versions(s page.Snapshot) []string {
	var out []string
	for _, rec := range changesIn(s, "") {
		out = append(out, rec.StringProp("version"))
	}
	slices.SortFunc(out, func(a, b string) int {
		va, vb := here.Parts(a), here.Parts(b)
		return slices.Compare(vb[:], va[:])
	})
	return slices.Compact(out)
}

func ownRelease(s page.Snapshot) string {
	all, win := versions(s), windowOf(s)
	if i := slices.IndexFunc(all, win.runs); i >= 0 {
		return all[i]
	}
	if len(all) == 0 {
		return ""
	}
	return all[0]
}

func changesOf(s page.Snapshot, version string) []domain.Record {
	recs := slices.DeleteFunc(slices.Clone(changesIn(s, "")), func(r domain.Record) bool { return r.StringProp("version") != version })
	slices.SortFunc(recs, func(a, b domain.Record) int { return cmp.Compare(place(a), place(b)) })
	return recs
}

func (p *Page) relBeside(s page.Snapshot, step int) string {
	all := versions(s)
	if at := slices.Index(all, p.relVersion) + step; at >= 0 && at < len(all) && slices.Contains(all, p.relVersion) {
		return all[at]
	}
	return ""
}

func (p *Page) relFocused() (releaseRow, bool) {
	if i, ok := p.relHost.Current(); ok && i < len(p.relRows) {
		return p.relRows[i], true
	}
	return releaseRow{}, false
}

func (p *Page) relChange() (domain.Record, bool) {
	row, ok := p.relFocused()
	return row.rec, ok && row.section == secChanges
}

func (p *Page) relCols() Columns {
	w, _ := p.relHost.Size()
	return relColumnsFor(0, w)
}

// StillReading is true while the window has not read all changes yet: it counts more of them than
// it can list. They come with a later frame.
func StillReading(s page.Snapshot) bool { return len(changesIn(s, "")) < s.Count("change") }

// askRelease opens a release, or the own one without a version. While the changes are still being
// read it waits for them, so that it does not stay on the list.
func (p *Page) askRelease(version string, s page.Snapshot) {
	p.relWaits = false
	found := cmp.Or(version, ownRelease(s))
	if !slices.Contains(versions(s), found) && StillReading(s) {
		p.relWaits, p.relWanted = true, version
		return
	}
	p.openRelease(found, s)
}

// openWaiting opens the release that was asked for before its changes were read.
func (p *Page) openWaiting(s page.Snapshot) {
	if p.relWaits {
		p.askRelease(p.relWanted, s)
	}
}

func (p *Page) openRelease(version string, s page.Snapshot) {
	if _, ok := releasesOn(s); ok && slices.Contains(versions(s), version) {
		w, h := p.size()
		p.open = false
		p.relVersion, p.relShelf = version, NewShelf()
		p.relHost.Reset()
		p.relHost.Do(page.Settle{W: w, H: h}, s)
	}
}

func (p *Page) closeRelease(s page.Snapshot) {
	ver := p.relVersion
	p.relVersion = ""
	p.host.Refresh(s)
	if rec, ok := p.focused(); !ok || rec.StringProp("version") != ver {
		if i := slices.IndexFunc(p.recs, func(r domain.Record) bool { return r.StringProp("version") == ver }); i >= 0 {
			p.host.Focus(p.recs[i].ID)
		}
	}
}

func (p *Page) relFacts(s page.Snapshot) page.Facts {
	f := p.relHost.Facts(s)
	f.Badge = page.Badge{Text: "✦ " + p.relVersion, Color: "sky"}
	f.Extra = map[string]string{"drawer": "open", "release": "open"}
	f.Guards = map[string]string{"release": "open"}
	f.SetAcross(p.relShelf.Marked())
	if row, ok := p.relFocused(); ok && row.has {
		f.Focused, f.HasFocused = row.rec, true
	}
	return f
}

func (p *Page) doRelease(in page.Intent, s page.Snapshot) []page.Effect {
	rec, onChange := p.relChange()
	switch in := in.(type) {
	case page.Wheel:
		p.scrollEntry(in.Delta, rec, s)
		return nil
	case page.Command:
		switch {
		case in.Name == "update":
			return Update(in.Arg)
		case in.Name == "release":
			p.openRelease(in.Arg, s)
			return nil
		case in.Name == "esc" && p.open:
			p.open = false
			return nil
		case in.Name == "esc":
			p.closeRelease(s)
			return nil
		case p.open && (in.Name == "down" || in.Name == "up"):
			p.scrollEntry(map[string]int{"down": 3, "up": -3}[in.Name], rec, s)
			return nil
		case onChange && slices.Contains([]string{"open", "try", "works", "broken", "new", "setting"}, in.Name):
			return p.entryCommand(in.Name, rec, s)
		}
	}
	out := p.relHost.Do(in, s)
	now, still := p.relChange()
	if !still {
		p.open = false
	} else if p.open && now.ID != rec.ID {
		out = append(out, p.seeEntry(now, s)...)
	}
	return out
}

func (p *Page) doReleaseHost(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	switch in := in.(type) {
	case page.Column:
		if row, ok := p.relFocused(); ok {
			p.relShelf.Mark(in.Step, thingOf(row), p.relCols())
		}
		return nil, true
	case page.Click:
		if in.Kind == "beside" {
			p.relVersion, p.relShelf = in.ID, NewShelf()
			p.relHost.Reset()
			return nil, true
		}
	case page.Finished:
		return p.relShelf.Finish(in.Err), true
	case page.Created:
		return p.relShelf.Finish(nil), true
	case page.Command:
		switch step := map[string]int{"down": 1, "up": -1}[in.Name]; {
		case step == 0:
			if row, ok := p.relFocused(); ok && row.section != secChanges {
				return p.relShelf.Command(in.Name, in.Arg, thingOf(row), p.relCols(), s), true
			}
			return nil, true
		case p.relBeside(s, step) != "":
			p.relVersion, p.relShelf = p.relBeside(s, step), NewShelf()
			p.relHost.Reset()
			return nil, true
		default:
			return []page.Effect{page.Status{Text: map[int]string{1: "This is the oldest release", -1: "This is the newest release"}[step]}}, true
		}
	}
	return nil, false
}

func (p *Page) drawRelease(c page.Canvas, s page.Snapshot) {
	p.relOpen = p.open
	under := c
	under.Live = c.Live && !p.open
	p.relHost.Draw(under, s)
	if _, ok := p.relChange(); !p.open || !ok || c.Area.W < 40 || c.Area.H < relHead+relFoot+3 {
		return
	}
	w, _, bodyH := entrySize(c.Area.W, c.Area.H)
	sub := c
	sub.Area = render.Rect{X: c.Area.X + c.Area.W - w, Y: c.Area.Y + headLines - 1, W: w, H: bodyH + 3}
	p.entryHost.Do(page.Settle{W: sub.Area.W, H: sub.Area.H}, s)
	p.entryHost.Draw(sub, s)
}

func (p *Page) readRelease(s page.Snapshot) declarative.Reading {
	var rows []releaseRow
	for _, rec := range changesOf(s, p.relVersion) {
		rows = append(rows, releaseRow{section: secChanges, rec: rec, has: true})
	}
	if h, ok := releasesOn(s); ok {
		rel, _ := h.Release(p.relVersion)
		rows = append(rows, thingRows(s, rel)...)
	}
	p.relRows = rows
	counts := map[string]int{}
	for _, r := range rows {
		counts[r.section]++
	}
	lines := make([]declarative.Line, len(rows))
	for i, r := range rows {
		lines[i] = declarative.Line{
			Key:     r.section + " " + idOf(r),
			Section: r.section,
			Heading: true,
			Record:  r.rec,
			Values: func() []value.Field {
				return []value.Field{
					declarative.Text("secTitle", strings.ToUpper(r.section)),
					declarative.Text("secCount", fmt.Sprint(counts[r.section])),
					declarative.Flag("hasRec", r.has),
					declarative.Flag("starred", r.has && s.Starred(r.rec)),
					declarative.Flag("isChange", r.section == secChanges),
				}
			},
		}
	}
	return declarative.Reading{
		Lines:  lines,
		Values: func() []value.Field { return p.relValues(s) },
	}
}

func (p *Page) relValues(s page.Snapshot) []value.Field {
	win := windowOf(s)
	date, summary := "", ""
	if len(p.relRows) > 0 && p.relRows[0].section == secChanges {
		date, summary = p.relRows[0].rec.StringProp("releasedAt"), p.relRows[0].rec.StringProp("release")
	}
	w, _ := p.relHost.Size()
	inBadge, verHead := win.versionHeader(p.relVersion, w-6)
	var rest []declarative.Word
	rest = append(rest, declarative.Word{Text: date + "  ", Tone: "muted", Cut: true})
	rest = append(rest, richToWords(s, summary, "text")...)

	sinceLine, notCompared := "", ""
	if h, ok := releasesOn(s); ok {
		if rel, known := h.Release(p.relVersion); known {
			sinceLine = "since " + rel.Since
			if rel.Size() == 0 {
				sinceLine += ": no new or changed keys, settings, actions, pages or nouns"
			} else {
				sinceLine += " · + new  ~ changed  − gone · ≠ not default  " + pval.DefaultSign + " default"
			}
		} else if win.newer(p.relVersion) {
			notCompared = "Its keys, settings and actions show here once Mabuchii is updated"
		} else {
			notCompared = "Keys, settings and actions were not compared for this release"
		}
	}
	olderID, newerID := p.relBeside(s, 1), p.relBeside(s, -1)
	olderText, newerText := "", ""
	if olderID != "" {
		olderText = "J " + olderID
	}
	if newerID != "" {
		newerText = "K " + newerID
	}
	keys, leave := "", page.Hint("all releases", "esc")
	if p.relOpen {
		keys = page.JoinHints(
			page.HintWith(" ", "next and previous", page.MotionKey(s, "row", 1, "j"), page.MotionKey(s, "row", -1, "k")),
			page.Hint("works", whatsNewKey(s, "works", "w")),
			page.Hint("broken", whatsNewKey(s, "broken", "b")),
			page.Hint("new again", whatsNewKey(s, "new", "u")),
			page.Hint("its setting", whatsNewKey(s, "setting", "S")),
		)
		leave = page.Hint("release", "esc")
	} else if row, ok := p.relFocused(); ok {
		if row.section == secChanges {
			_, keys = AboutChange(s, row.rec)
		} else {
			_, keys = p.relShelf.About(s, thingOf(row), p.relCols())
		}
	}
	return []value.Field{
		declarative.Text("inBadge", inBadge),
		declarative.Words("verHead", verHead...),
		declarative.Flag("isHere", win.runs(p.relVersion)),
		declarative.Words("verRest", rest...),
		declarative.Text("olderID", olderID),
		declarative.Text("olderText", olderText),
		declarative.Text("newerID", newerID),
		declarative.Text("newerText", newerText),
		declarative.Text("sinceLine", sinceLine),
		declarative.Text("notCompared", notCompared),
		declarative.Text("keysLine", page.JoinHints(keys, leave)),
	}
}

func relColsFromPlace(at declarative.Place) Columns {
	w := at.Rect.W + 5 + render.StarGutterWidth
	c := relColumnsFor(at.Rect.X-3-render.StarGutterWidth, w)
	c.Mark = at.Rect.X
	c.Title = c.Mark + 2
	c.Sign = c.Title + c.TitleW + 1
	c.Value = c.Sign + 2
	c.Detail = c.Value + c.ValueW + 2
	return c
}

func (p *Page) paintRelChange(at declarative.Place) {
	if at.Line >= 0 && at.Line < len(p.relRows) {
		DrawChange(at.Canvas, at.Snapshot, relColsFromPlace(at), p.relRows[at.Line].rec, at.Rect.Y, at.Back)
	}
}

func (p *Page) paintRelThing(at declarative.Place) {
	if at.Line >= 0 && at.Line < len(p.relRows) {
		p.relShelf.Draw(at.Canvas, at.Snapshot, relColsFromPlace(at), thingOf(p.relRows[at.Line]), at.Rect.Y, at.Back, at.Focused)
	}
}

func (p *Page) paintRelAbout(at declarative.Place) {
	if p.relOpen {
		return
	}
	row, ok := p.relFocused()
	if !ok {
		return
	}
	var about string
	if row.section == secChanges {
		about, _ = AboutChange(at.Snapshot, row.rec)
	} else {
		about, _ = p.relShelf.About(at.Snapshot, thingOf(row), p.relCols())
	}
	DrawAbout(at.Canvas, at.Snapshot, at.Rect.X, at.Rect.Y, at.Rect.W, at.Rect.H, about)
}
