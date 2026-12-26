// Package prs is the Pull requests page: the owner's own pull requests, what needs them first.
// Those that wait for the owner's review are on the page for what others want. The page only
// reads; texts of pull requests are other people's words and are drawn as data.
package prs

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/readlog"
)

// OpenOne is the action that shows one pull request on its page. That page notes that the owner
// has seen it.
const OpenOne = "ui.page.pull"

// ReadNow is the action that asks the reader to read at once.
const ReadNow = "prs.read_now"

func Spec() page.Spec {
	key := func(name string, in page.Intent) page.Key {
		return page.Key{Name: name, Mode: "normal", EndsCount: true, Intent: in}
	}
	return page.Spec{New: func() page.Page { return &Page{} }, Keys: append([]page.Key{
		key("enter", page.Command{Name: "open"}),
		key("R", page.Command{Name: "read"}),
		key("tab", page.Command{Name: "others"}),
		key("b", page.Command{Name: "group"}),
		key("s", page.Command{Name: "sort"}),
		key("S", page.Command{Name: "reverse"}),
	}, AwayKeys()...)}
}

// AwayKeys are the keys that put pull requests away in Bright and bring them back. The page for
// what others want has the same.
func AwayKeys() []page.Key {
	key := func(name string, in page.Intent) page.Key {
		return page.Key{Name: name, Mode: "normal", EndsCount: true, Intent: in}
	}
	return []page.Key{
		key("space", page.Command{Name: "mark"}),
		key("d", page.Command{Name: "archive"}),
		key("z", page.Command{Name: "snooze"}),
	}
}

// Page keeps where the owner is: the row, and which of the folded groups are open.
type Page struct {
	at       int
	opened   string // the pull request that enter opened: the cursor stays on it
	open     Folds
	archived []domain.Record
	log      readlog.Log
}

// row is one line of the list: the head of a group, a folded group, or a pull request.
type row struct {
	head, note string
	fold       string // the head of a group that enter opens and closes
	count      int
	rec        domain.Record
	need       domain.PullNeed
	away       string
	until      time.Time
}

func sizes(s page.Snapshot) [3]int {
	return domain.PullSizes(setting(s, domain.PullsSizesSetting, ""))
}

func setting(s page.Snapshot, id, or string) string {
	rec, _ := s.Record(domain.Ref{Kind: "setting", ID: id})
	return cmp.Or(strings.TrimSpace(rec.StringProp("value")), or)
}

// pulls are the owner's open pull requests, also those that the owner put away.
func (p *Page) pulls(s page.Snapshot) (out []row) {
	limits, now := sizes(s), s.Now()
	add := func(rec domain.Record) {
		need := domain.PullNeedOf(rec, limits)
		if need.Group == "" || !need.Mine {
			return
		}
		if q := strings.TrimSpace(s.Search()); q != "" && !matches(q, rec) {
			return
		}
		r := row{rec: rec, need: need}
		r.away, r.until = domain.PullAway(rec, now)
		out = append(out, r)
	}
	for rec := range s.Records("pr") {
		if !rec.BoolProp("archived") {
			add(rec)
		}
	}
	for _, rec := range p.archived {
		add(rec)
	}
	return out
}

// reviews are how many reviews need the owner, as the list of pages counts them, and how many
// of them are new.
func reviews(s page.Snapshot) (n, fresh int) {
	var recs []domain.Record
	for rec := range s.Records("pr") {
		recs = append(recs, rec)
	}
	for _, w := range domain.PullWants(recs, sizes(s), s.Now()) {
		if w.Group != domain.WantNeedsYou || w.Away != "" {
			continue
		}
		n++
		if w.New {
			fresh++
		}
	}
	return n, fresh
}

// rows are the lines of the list: the groups one under the other, each sorted as the setting
// says, then what the owner put away, folded.
func (p *Page) rows(s page.Snapshot) []row {
	all := p.pulls(s)
	grouping, sort := setting(s, domain.PullsGroupSetting, domain.PullsByAccount), setting(s, domain.PullsSortSetting, "need")
	slices.SortStableFunc(all, func(a, b row) int { return domain.PullLess(sort, a.rec, b.rec, a.need, b.need) })
	var names []string
	for _, r := range all {
		if name := domain.PullGroupOf(r.rec, grouping); r.away == "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	var out []row
	for _, name := range names {
		var in []row
		for _, r := range all {
			if r.away == "" && domain.PullGroupOf(r.rec, grouping) == name {
				in = append(in, r)
			}
		}
		if name != "" {
			out = append(out, row{head: name, count: len(in)})
		}
		out = append(out, in...)
	}
	for _, how := range []string{domain.PullSnoozed, domain.PullArchived} {
		var in []row
		var recs []domain.Record
		for _, r := range all {
			if r.away == how {
				in, recs = append(in, r), append(recs, r.rec)
			}
		}
		if len(in) == 0 {
			continue
		}
		out = append(out, row{head: strings.ToUpper(how), fold: how, count: len(in), note: FoldNote(how, recs, p.open.Has(how), s.Now())})
		if p.open.Has(how) {
			out = append(out, in...)
		}
	}
	return out
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// picks are the lines that the cursor can stand on.
func picks(rows []row) (out []int) {
	for i, r := range rows {
		if r.head == "" || r.fold != "" {
			out = append(out, i)
		}
	}
	return out
}

func (p *Page) focused(s page.Snapshot) (row, bool) {
	rows := p.rows(s)
	at := picks(rows)
	if len(at) == 0 {
		return row{}, false
	}
	return rows[at[min(p.at, len(at)-1)]], true
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	f := page.Facts{
		Cursor: page.Cursor{At: p.at, Size: len(picks(p.rows(s))), Chrome: headLines + 2, RowHeight: 1},
		Badge:  page.Badge{Text: "⑂ Pull requests", Color: "pink"},
		Extra:  map[string]string{},
	}
	if p.log.Loaded() {
		f.Extra["loaded"] = "true"
	}
	if r, ok := p.focused(s); ok && r.fold == "" {
		f.Focused, f.HasFocused = r.rec, true
	}
	return f
}

// WakeAt keeps "2 min ago" true, and takes in a read that ended meanwhile.
func (p *Page) WakeAt() time.Time { return time.Now().Add(5 * time.Second) }

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	size := len(picks(p.rows(s)))
	switch in := in.(type) {
	case page.ShowReads:
		p.log.Show(in)
		p.archived = in.Archived
	case page.Settle:
		p.at = max(0, min(p.at, size-1))
		p.toOpened(s)
	case page.Select:
		p.at, p.opened = max(0, min(in.Index, size-1)), ""
	case page.Command:
		if in.Name != "open" {
			p.opened = ""
		}
		return p.command(in, s)
	}
	return nil
}

func (p *Page) command(in page.Command, s page.Snapshot) []page.Effect {
	set := func(id, value, say string) []page.Effect {
		return []page.Effect{page.Patch{Ref: domain.Ref{Kind: "setting", ID: id}, Props: map[string]any{"value": value}}, page.Status{Text: say}}
	}
	sort := setting(s, domain.PullsSortSetting, "need")
	col, back := strings.CutPrefix(sort, "-")
	switch in.Name {
	case "others":
		return []page.Effect{page.GoTo{Page: domain.NoisePage}}
	case "read":
		return []page.Effect{page.Run{Action: ReadNow}}
	case "group":
		all := domain.PullGroupings()
		next := all[(slices.Index(all, setting(s, domain.PullsGroupSetting, domain.PullsByAccount))+1)%len(all)]
		p.at = 0
		return set(domain.PullsGroupSetting, next, map[string]string{domain.PullsByNone: "One list, without groups"}[next]+map[bool]string{true: "Grouped by " + next}[next != domain.PullsByNone])
	case "sort":
		all := domain.PullSorts()
		next := all[(slices.Index(all, col)+1)%len(all)]
		return set(domain.PullsSortSetting, next, "Sorted by "+next)
	case "reverse":
		if back {
			return set(domain.PullsSortSetting, col, "Sorted by "+col)
		}
		return set(domain.PullsSortSetting, "-"+col, "Sorted by "+col+", turned round")
	}
	r, ok := p.focused(s)
	if !ok {
		return nil
	}
	if r.fold != "" {
		if in.Name == "open" {
			p.open.Toggle(r.fold)
		}
		return nil
	}
	var marked []domain.Record
	for _, o := range p.rows(s) {
		if o.head == "" && o.rec.BoolProp("marked") {
			marked = append(marked, o.rec)
		}
	}
	switch in.Name {
	case "open":
		p.opened = r.rec.ID
		return []page.Effect{page.Run{Action: OpenOne, Args: map[string]any{"id": r.rec.ID}}}
	case "mark", "archive", "snooze":
		return AwayEffects(in, r.rec, marked, s.Now())
	}
	return nil
}

// toOpened puts the cursor on the pull request that the owner opened last, wherever it stands
// in the list now, until they move.
func (p *Page) toOpened(s page.Snapshot) {
	if p.opened == "" {
		return
	}
	rows := p.rows(s)
	for n, i := range picks(rows) {
		if rows[i].fold == "" && rows[i].rec.ID == p.opened {
			p.at = n
			return
		}
	}
}

func matches(search string, rec domain.Record) bool {
	all := strings.ToLower(strings.Join([]string{rec.Title(), rec.StringProp("repo"), rec.StringProp("number"), rec.StringProp("author"), rec.StringProp("branch")}, "\n"))
	for _, word := range strings.Fields(strings.ToLower(search)) {
		if !strings.Contains(all, word) {
			return false
		}
	}
	return true
}
