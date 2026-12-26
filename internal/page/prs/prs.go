// Package prs is the Pull requests page: the owner's own, those that wait for their review, and
// what Bright read by itself. What needs the owner comes first. The page only reads; texts of
// pull requests are other people's words and are drawn as data.
package prs

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
)

const (
	tabMine = iota
	tabReview
	tabReading
	tabs
)

// ReadNow is the action that asks the reader to read at once.
const ReadNow = "prs.read_now"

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
	reads   []domain.SourceRead
	problem string
	loaded  bool
	h       int
}

// row is one line of a list: the head of a group, or a pull request.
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

// pulls are the open pull requests of a list, of the account that is shown.
func (p *Page) pulls(s page.Snapshot, mine bool) (out []row) {
	limits := sizes(s)
	for rec := range s.Records("pr") {
		need := domain.PullNeedOf(rec, limits)
		if need.Group == "" || need.Mine != mine || p.account != "" && rec.StringProp("account") != p.account {
			continue
		}
		if q := strings.TrimSpace(s.Search()); q != "" && !matches(q, rec) {
			continue
		}
		out = append(out, row{rec: rec, need: need})
	}
	return out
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

// rows are the lines of a list: each group with its head, what is new first, then what waits
// longest.
func (p *Page) rows(s page.Snapshot, mine bool) []row {
	all := p.pulls(s, mine)
	var out []row
	for _, g := range domain.PullGroups(mine) {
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

func (p *Page) size(s page.Snapshot) int {
	if p.tab == tabReading {
		return len(p.reads)
	}
	return len(picks(p.rows(s, p.tab == tabMine)))
}

func (p *Page) focused(s page.Snapshot) (row, bool) {
	if p.tab == tabReading {
		return row{}, false
	}
	rows := p.rows(s, p.tab == tabMine)
	at := picks(rows)
	if len(at) == 0 {
		return row{}, false
	}
	return rows[at[min(p.at[p.tab], len(at)-1)]], true
}

// counts are how many pull requests each list has, and how many of them are new.
func (p *Page) counts(s page.Snapshot) (n, fresh [2]int) {
	for i, mine := range []bool{true, false} {
		for _, r := range p.pulls(s, mine) {
			n[i]++
			if r.need.New {
				fresh[i]++
			}
		}
	}
	return n, fresh
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	f := page.Facts{
		Cursor: page.Cursor{At: p.at[p.tab], Size: p.size(s), Chrome: headLines + 2, RowHeight: 1},
		Badge:  page.Badge{Text: "⑂ Pull requests", Color: "pink"},
		Extra:  map[string]string{"tab": []string{"mine", "review", "reading"}[p.tab]},
	}
	if p.loaded {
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
	switch in := in.(type) {
	case page.ShowReads:
		p.loaded, p.problem = true, ""
		if in.Err != nil {
			p.problem = in.Err.Error()
		} else {
			p.reads = in.Reads
		}
	case page.Settle:
		p.h = in.H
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
		return []page.Effect{page.Run{Action: ReadNow}}
	case "account":
		names := accounts(p.reads, s)
		if len(names) < 2 {
			return []page.Effect{page.Status{Text: "There is one account only"}}
		}
		p.account = append([]string{""}, names...)[(slices.Index(names, p.account)+2)%(len(names)+1)]
		p.at = [tabs]int{}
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

// accounts are the logins that the reads or the records name.
func accounts(reads []domain.SourceRead, s page.Snapshot) (out []string) {
	add := func(name string) {
		if name != "" && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	for _, r := range reads {
		add(r.Account)
	}
	for rec := range s.Records("pr") {
		add(rec.StringProp("account"))
	}
	slices.Sort(out)
	return out
}

// state is what the last reads say: the newest read of each account, and the newest error.
type state struct {
	last  map[string]domain.SourceRead // by account; "" is a read that found no account
	good  time.Time                    // the last read that worked
	bad   domain.SourceRead            // the newest read, when it failed
	asked bool
}

func stateOf(reads []domain.SourceRead) state {
	st := state{last: map[string]domain.SourceRead{}}
	for i, r := range reads {
		if r.Asked {
			st.asked = true
			continue
		}
		if _, known := st.last[r.Account]; !known {
			st.last[r.Account] = r
		}
		if r.Error == "" && r.At.After(st.good) {
			st.good = r.At
		}
		if r.Error != "" && st.bad.At.IsZero() && (i == 0 || reads[0].Asked && i == 1 || !slices.ContainsFunc(reads[:i], func(o domain.SourceRead) bool { return !o.Asked && o.Account == r.Account })) {
			st.bad = r
		}
	}
	return st
}
