package whatsnew

import (
	"cmp"
	"slices"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
)

// The sections of a release, in their order.
const (
	secChanges  = "What changed"
	secKeys     = "Keys"
	secSettings = "Settings"
	secActions  = "Actions"
	secPages    = "Pages"
	secNouns    = "Nouns"
)

// releaseView is the page of one release: everything about it in sections, usable in place.
type releaseView struct {
	version string // "" while the list of all releases is shown
	cursor  list.List
	shelf   Shelf
	w, h    int
}

func releasesOn(s page.Snapshot) (page.ReleaseHistory, bool) {
	h, ok := s.(page.ReleaseHistory)
	return h, ok && s.Flag(domain.WhatsNewReleaseSetting, true)
}

func (v *releaseView) shown() bool  { return v.version != "" }
func (v *releaseView) name() string { return v.version }
func (v *releaseView) close()       { v.version = "" }

func (v *releaseView) show(version string) {
	v.version, v.shelf = version, NewShelf()
	v.cursor.Reset()
}

// versions are the releases with an entry, newest first.
func versions(s page.Snapshot) []string {
	var out []string
	for _, rec := range changesIn(s, "") {
		out = append(out, rec.StringProp("version"))
	}
	slices.SortFunc(out, func(a, b string) int {
		va, vb := versionParts(a), versionParts(b)
		return slices.Compare(vb[:], va[:])
	})
	return slices.Compact(out)
}

// beside is the next newer (-1) or older (1) release, or "".
func (v *releaseView) beside(s page.Snapshot, step int) string {
	all := versions(s)
	if at := slices.Index(all, v.version) + step; at >= 0 && at < len(all) && slices.Contains(all, v.version) {
		return all[at]
	}
	return ""
}

func changesOf(s page.Snapshot, version string) []domain.Record {
	recs := slices.DeleteFunc(slices.Clone(changesIn(s, "")), func(r domain.Record) bool { return r.StringProp("version") != version })
	slices.SortFunc(recs, func(a, b domain.Record) int { return cmp.Compare(place(a), place(b)) })
	return recs
}

func (v *releaseView) rows(s page.Snapshot) []releaseRow {
	var out []releaseRow
	for _, rec := range changesOf(s, v.version) {
		out = append(out, releaseRow{section: secChanges, rec: rec, has: true})
	}
	h, ok := releasesOn(s)
	if !ok {
		return out
	}
	rel, _ := h.Release(v.version)
	return append(out, thingRows(s, rel)...)
}

func (v *releaseView) focused(s page.Snapshot) (releaseRow, bool) {
	rows := v.rows(s)
	if len(rows) == 0 {
		return releaseRow{}, false
	}
	return rows[v.cursor.At(len(rows))], true
}

// change is the change under the cursor, if one is.
func (v *releaseView) change(s page.Snapshot) (domain.Record, bool) {
	row, ok := v.focused(s)
	return row.rec, ok && row.section == secChanges
}

func (v *releaseView) facts(s page.Snapshot) page.Facts {
	rows := v.rows(s)
	n := len(rows)
	top, bottom := v.cursor.ViewRange(n)
	f := page.Facts{
		Cursor: page.Cursor{
			At: v.cursor.At(n), Size: n, Chrome: relHead + relFoot, RowHeight: 1,
			ViewTop: top, ViewBottom: bottom, HasViewport: true, InHistory: true,
		},
		Badge: page.Badge{Text: "✦ " + v.version, Color: "sky"},
		Extra: map[string]string{"drawer": "open", "release": "open"},
	}
	if row, ok := v.focused(s); ok && row.has {
		f.Focused, f.HasFocused = row.rec, true
	}
	return f
}

func firstOfSection(rows []releaseRow, i int) bool {
	return i == 0 || i < len(rows) && rows[i].section != rows[i-1].section
}

func sectionHeight(rows []releaseRow, i int, first bool) int {
	switch {
	case first:
		return 2
	case firstOfSection(rows, i):
		return 3
	}
	return 1
}

func (v *releaseView) do(in page.Intent, s page.Snapshot) []page.Effect {
	rows := v.rows(s)
	n, before := len(rows), v.cursor.At(len(rows))
	var out []page.Effect
	switch in := in.(type) {
	case page.Select:
		v.cursor.Select(in.Index, n)
	case page.JumpRoot:
		v.cursor.Select(list.JumpRootIndex(before, n, in.Delta, func(i int) bool { return firstOfSection(rows, i) }), n)
	case page.Column:
		if row, ok := v.focused(s); ok {
			v.shelf.Mark(in.Step, thingOf(row), v.cols())
		}
	case page.Click:
		switch in.Kind {
		case "row":
			v.cursor.Select(in.Index, n)
			if in.Double {
				out = v.command("open", "", s)
			}
		case "beside":
			v.show(in.ID)
			return nil
		}
	case page.Settle:
		v.w, v.h = in.W, in.H
		v.cursor.SetScrolloff(in.Scrolloff)
	case page.Finished:
		out = v.shelf.Finish(in.Err)
	case page.Created:
		out = v.shelf.Finish(nil)
	case page.Command:
		switch step := map[string]int{"down": 1, "up": -1}[in.Name]; {
		case step == 0:
			out = v.command(in.Name, in.Arg, s)
		case v.beside(s, step) != "":
			v.show(v.beside(s, step))
			return nil
		default:
			return []page.Effect{page.Status{Text: map[int]string{1: "This is the oldest release", -1: "This is the newest release"}[step]}}
		}
	}
	if v.cursor.At(n) != before {
		v.shelf.Unmark()
	}
	if fits(v.w, v.h) {
		v.cursor.SettleHeightsWithScrolloff(n, v.h-relHead-relFoot, v.cursor.Scrolloff(), func(i int, first bool) int { return sectionHeight(rows, i, first) })
	}
	return out
}

func (v *releaseView) cols() Columns { return relColumnsFor(0, v.w) }

func (v *releaseView) command(name, arg string, s page.Snapshot) []page.Effect {
	row, ok := v.focused(s)
	if !ok || row.section == secChanges { // the page knows what to do with a change
		return nil
	}
	return v.shelf.Command(name, arg, thingOf(row), v.cols(), s)
}
