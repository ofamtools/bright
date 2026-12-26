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

// ReadNow is the action that asks the reader to read at once.
const ReadNow = "prs.read_now"

func Spec() page.Spec {
	key := func(name string, in page.Intent) page.Key {
		return page.Key{Name: name, Mode: "normal", EndsCount: true, Intent: in}
	}
	return page.Spec{New: func() page.Page { return &Page{} }, Keys: []page.Key{
		key("enter", page.Command{Name: "open"}),
		key("f", page.Command{Name: "account"}),
		key("R", page.Command{Name: "read"}),
		key("space", page.Command{Name: "seen"}),
		key("tab", page.Command{Name: "others"}),
	}}
}

// Page keeps where the owner is: the row, and the account to show.
type Page struct {
	at      int
	account string
	log     readlog.Log
}

// row is one line of the list: the head of a group, or a pull request.
type row struct {
	head  string
	count int
	rec   domain.Record
	need  domain.PullNeed
}

func sizes(s page.Snapshot) [3]int {
	rec, _ := s.Record(domain.Ref{Kind: "setting", ID: domain.PullsSizesSetting})
	return domain.PullSizes(rec.StringProp("value"))
}

// pulls are the owner's open pull requests, of the account that is shown.
func (p *Page) pulls(s page.Snapshot) (out []row) {
	limits := sizes(s)
	for rec := range s.Records("pr") {
		need := domain.PullNeedOf(rec, limits)
		if need.Group == "" || !need.Mine || p.account != "" && rec.StringProp("account") != p.account {
			continue
		}
		if q := strings.TrimSpace(s.Search()); q != "" && !matches(q, rec) {
			continue
		}
		out = append(out, row{rec: rec, need: need})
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
	for _, w := range domain.PullWants(recs, sizes(s)) {
		if w.Group != domain.WantNeedsYou {
			continue
		}
		n++
		if w.New {
			fresh++
		}
	}
	return n, fresh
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

// rows are the lines of the list: each group with its head, what is new first, then what waits
// longest.
func (p *Page) rows(s page.Snapshot) []row {
	all := p.pulls(s)
	var out []row
	for _, g := range domain.PullGroups(true) {
		var in []row
		for _, r := range all {
			if r.need.Group == g[0] {
				in = append(in, r)
			}
		}
		if len(in) == 0 {
			continue
		}
		slices.SortStableFunc(in, func(a, b row) int {
			return cmp.Or(cmp.Compare(b2i(b.need.New), b2i(a.need.New)), a.need.Waits.Compare(b.need.Waits), cmp.Compare(a.rec.ID, b.rec.ID))
		})
		out = append(out, row{head: g[1], count: len(in)})
		out = append(out, in...)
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
		if r.head == "" {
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
	if r, ok := p.focused(s); ok {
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
	case page.Settle:
		p.at = max(0, min(p.at, size-1))
	case page.Select:
		p.at = max(0, min(in.Index, size-1))
	case page.Command:
		return p.command(in, s)
	}
	return nil
}

func (p *Page) command(in page.Command, s page.Snapshot) []page.Effect {
	switch in.Name {
	case "others":
		return []page.Effect{page.GoTo{Page: domain.NoisePage}}
	case "read":
		return []page.Effect{page.Run{Action: ReadNow}}
	case "account":
		names := readlog.Accounts(p.log.Reads(), s)
		if len(names) < 2 {
			return []page.Effect{page.Status{Text: "There is one account only"}}
		}
		p.account = append([]string{""}, names...)[(slices.Index(names, p.account)+2)%(len(names)+1)]
		p.at = 0
		return []page.Effect{page.Status{Text: "Showing " + cmp.Or(p.account, "all accounts")}}
	case "open", "seen":
		r, ok := p.focused(s)
		if !ok {
			return nil
		}
		seen := s.Now().UTC().Format(time.RFC3339)
		if in.Name == "seen" && !r.need.New {
			seen = "" // back to new
		}
		out := []page.Effect{page.Patch{Ref: r.rec.Ref(), Props: map[string]any{"seenAt": seen}}}
		if in.Name == "open" {
			out = append(out, page.Open{Ref: r.rec.Ref()})
		}
		return out
	}
	return nil
}
