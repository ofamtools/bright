// Package readlog draws what Mabuchii read from outside by itself: one line that says when it read
// last and what went wrong, and the list of every read. Pages that show such data share it.
package readlog

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// Pen draws texts one after the other on one line.
type Pen struct {
	Screen *render.Screen
	X, Y   int
	End    int
	Bg     vt.Color
}

func (p *Pen) Text(s string, fg vt.Color, bold bool) *Pen {
	attr := vt.Attr(0)
	if bold {
		attr = vt.AttrBold
	}
	if p.X < p.End {
		p.X = p.Screen.DrawTruncated(p.X, p.Y, p.End-p.X, s, fg, p.Bg, attr)
	}
	return p
}

// Cell draws a text in a column of w cells, and stands after it whatever the text was.
func (p *Pen) Cell(s string, w int, fg vt.Color, bold bool) *Pen {
	attr := vt.Attr(0)
	if bold {
		attr = vt.AttrBold
	}
	if room := min(w-1, p.End-p.X); room > 0 {
		p.Screen.DrawTruncated(p.X, p.Y, room, s, fg, p.Bg, attr)
	}
	p.X += w
	return p
}

// Summary says when Mabuchii read last and when it reads next, and what went wrong if it did.
func (l Log) Summary(c page.Canvas, s page.Snapshot) {
	st := l.State()
	pal, a, now := c.Palette, c.Area, s.Now()
	w := &Pen{Screen: c.Screen, X: a.X + 2, Y: a.Y + 1, End: a.X + a.W - 1, Bg: pal.Bg}
	every := readEvery(s)
	switch {
	case !l.loaded:
		w.Text("Looking up what was read…", pal.Muted, false)
	case l.problem != "":
		w.Text("The list of reads could not be read: "+l.problem, pal.Crimson, false)
	case len(st.Last) == 0:
		w.Text("Nothing was read yet.", pal.Gold, false).Text(" The Mabuchii daemon reads; R asks it to read now.", pal.Muted, false)
	default:
		var newest domain.SourceRead
		for _, r := range st.Last {
			if r.At.After(newest.At) {
				newest = r
			}
		}
		if st.Good.IsZero() {
			w.Text("Never read with success", pal.Gold, false)
		} else {
			w.Text("Read "+Ago(st.Good, now), pal.Emerald, false)
		}
		switch {
		case st.Asked:
			w.Text(" · reading now", pal.Cyan, false)
		case every <= 0:
			w.Text(" · reads only when you press R", pal.Muted, false)
		default:
			next := newest.At.Add(every).Sub(now)
			w.Text(" · next in "+strings.TrimSuffix(Ago(now.Add(-max(next, 0)), now), " ago"), pal.Muted, false)
		}
		for _, name := range Accounts(l.reads, s) {
			r, ok := st.Last[name]
			if !ok {
				continue
			}
			w.Text(" · ", pal.Muted, false).Text(name, pal.Violet, true)
			if r.Error != "" {
				w.Text(" not read", pal.Crimson, false)
			} else {
				w.Text(fmt.Sprintf(" %d open", r.Items), pal.Muted, false)
			}
		}
		if newest.Max > 0 {
			w.Text(fmt.Sprintf(" · %d of %d calls left", newest.Left, newest.Max), pal.Muted, false)
		}
	}
	if st.Bad.At.IsZero() {
		return
	}
	t := &Pen{Screen: c.Screen, X: a.X + 2, Y: a.Y + 2, End: a.X + a.W - 1, Bg: pal.Bg}
	t.Text("Could not read at "+st.Bad.At.Local().Format("15:04")+": ", pal.Crimson, true).Text(st.Bad.Error+".", pal.Crimson, false)
	if !st.Good.IsZero() {
		t.Text(" Showing what was read "+Ago(st.Good, now)+".", pal.TextDim, false)
	}
}

func readEvery(s page.Snapshot) time.Duration {
	rec, ok := s.Record(domain.Ref{Kind: "setting", ID: domain.PullsReadEverySetting})
	if !ok {
		return 5 * time.Minute
	}
	return time.Duration(rec.IntProp("value")) * time.Minute
}

func Ago(at, now time.Time) string {
	if w := domain.Since(at, now); w != "now" {
		return w + " ago"
	}
	return "just now"
}

// Table lists every read, the row at in focus.
func (l Log) Table(c page.Canvas, s page.Snapshot, r render.Rect, at int) {
	pal, now := c.Palette, s.Now()
	head := &Pen{Screen: c.Screen, X: r.X + 2, Y: r.Y, End: r.X + r.W, Bg: pal.Bg}
	wide := r.W >= 90
	head.Cell("WHEN", 16, pal.Muted, false).Cell("ACCOUNT", 12, pal.Muted, false)
	if wide {
		head.Cell("TOOK", 7, pal.Muted, false)
	}
	head.Cell("OPEN", 6, pal.Muted, false).Cell("CHANGED", 9, pal.Muted, false)
	if wide {
		head.Cell("CALLS", 7, pal.Muted, false).Cell("LEFT", 7, pal.Muted, false)
	}
	head.Cell("RESULT", 40, pal.Muted, false)
	if len(l.reads) == 0 {
		c.Screen.DrawTruncated(r.X+2, r.Y+2, r.W-3, "Nothing was read yet. The Mabuchii daemon reads your pull requests; R asks it to read now.", pal.TextDim, pal.Bg, 0)
		return
	}
	room, top := r.H-1, 0
	if at >= room {
		top = at - room + 1
	}
	for i := top; i < len(l.reads) && i-top < room; i++ {
		read, y := l.reads[i], r.Y+1+i-top
		bg := pal.Bg
		if i == at {
			bg = pal.FocusBg
			c.Screen.FillRect(render.Rect{X: r.X, Y: y, W: r.W, H: 1}, ' ', pal.Text, bg, 0)
			c.Screen.DrawText(r.X, y, 1, "▌", pal.Focus, bg, 0)
		}
		w := &Pen{Screen: c.Screen, X: r.X + 2, Y: y, End: r.X + r.W, Bg: bg}
		if read.Asked {
			w.Cell(Ago(read.At, now), 16, pal.Cyan, false).Cell("", 12, pal.Text, false).Text("asked for; the reader takes it in a moment", pal.Cyan, false)
			continue
		}
		w.Cell(read.At.Local().Format("15:04")+"  "+domain.Since(read.At, now), 16, pal.Text, false)
		w.Cell(read.Account, 12, pal.Violet, false)
		if wide {
			w.Cell(fmt.Sprintf("%.1fs", read.Took.Seconds()), 7, pal.TextDim, false)
		}
		if read.Error != "" {
			w.Cell("", 6, pal.Text, false).Cell("", 9, pal.Text, false)
		} else {
			w.Cell(strconv.Itoa(read.Items), 6, pal.Text, false)
			w.Cell(map[bool]string{true: strconv.Itoa(read.Changed), false: "nothing"}[read.Changed > 0], 9, map[bool]vt.Color{true: pal.Gold, false: pal.TextDim}[read.Changed > 0], false)
		}
		if wide {
			w.Cell(strconv.Itoa(read.Used), 7, pal.TextDim, false).Cell(map[bool]string{true: strconv.Itoa(read.Left)}[read.Max > 0], 7, pal.TextDim, false)
		}
		switch {
		case read.Error != "":
			w.Text(read.Error, pal.Crimson, false)
		case read.Note != "":
			w.Text("read · "+read.Note, pal.Gold, false)
		case read.Changed == 0:
			w.Text("read · nothing written", pal.TextDim, false)
		default:
			w.Text("read · "+map[bool]string{true: "1 record", false: strconv.Itoa(read.Changed) + " records"}[read.Changed == 1]+" written", pal.Emerald, false)
		}
	}
}

// Accounts are the logins that the reads or the records name.
func Accounts(reads []domain.SourceRead, s page.Snapshot) (out []string) {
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

// State is what the last reads say: the newest read of each account, and the newest error.
type State struct {
	Last  map[string]domain.SourceRead // by account; "" is a read that found no account
	Good  time.Time                    // the last read that worked
	Bad   domain.SourceRead            // the newest read, when it failed
	Asked bool
}

func stateOf(reads []domain.SourceRead) State {
	st := State{Last: map[string]domain.SourceRead{}}
	for i, r := range reads {
		if r.Asked {
			st.Asked = true
			continue
		}
		if r.Note == domain.PullOneNote {
			continue // a read of one pull request says nothing about the lists
		}
		if _, known := st.Last[r.Account]; !known {
			st.Last[r.Account] = r
		}
		if r.Error == "" && r.At.After(st.Good) {
			st.Good = r.At
		}
		if r.Error != "" && st.Bad.At.IsZero() && (i == 0 || reads[0].Asked && i == 1 || !slices.ContainsFunc(reads[:i], func(o domain.SourceRead) bool { return !o.Asked && o.Account == r.Account })) {
			st.Bad = r
		}
	}
	return st
}

// Log is what a page keeps of the reads that the shell handed over.
type Log struct {
	reads   []domain.SourceRead
	problem string
	loaded  bool
}

// Show takes a new list, or why there is none.
func (l *Log) Show(in page.ShowReads) {
	l.loaded, l.problem = true, ""
	if in.Err != nil {
		l.problem = in.Err.Error()
		return
	}
	l.reads = in.Reads
}

func (l Log) Len() int                   { return len(l.reads) }
func (l Log) Loaded() bool               { return l.loaded }
func (l Log) Reads() []domain.SourceRead { return l.reads }
func (l Log) State() State               { return stateOf(l.reads) }

// RecordAt projects the focused SourceRead row into a virtual `source_read`
// domain.Record matching the store's `source_read` virtual noun schema.
func (l Log) RecordAt(at int) (domain.Record, bool) {
	if len(l.reads) == 0 {
		return domain.Record{}, false
	}
	idx := max(0, min(at, len(l.reads)-1))
	return sourceReadRecord(l.reads[idx], idx), true
}

func sourceReadRecord(r domain.SourceRead, idx int) domain.Record {
	id := strconv.FormatInt(r.ID, 10)
	if r.ID <= 0 {
		id = fmt.Sprintf("%s-%d", cmp.Or(r.Source, "read"), idx)
	}
	status := "ok"
	switch {
	case r.Asked:
		status = "asked"
	case r.Error != "":
		status = "error"
	}
	props := map[string]any{
		"title":   cmp.Or(r.Source, "source") + " read",
		"status":  status,
		"items":   r.Items,
		"changed": r.Changed,
		"asked":   r.Asked,
	}
	if r.Source != "" {
		props["source"] = r.Source
	}
	if r.Account != "" {
		props["account"] = r.Account
	}
	if !r.At.IsZero() {
		props["at"] = r.At.UTC().Format(time.RFC3339)
	}
	if r.Took > 0 {
		props["tookMs"] = r.Took.Milliseconds()
	}
	if r.Used > 0 {
		props["used"] = r.Used
	}
	if r.Max > 0 || r.Left > 0 {
		props["left"] = r.Left
	}
	if r.Max > 0 {
		props["most"] = r.Max
	}
	if r.Error != "" {
		props["error"] = r.Error
	}
	if r.Note != "" {
		props["note"] = r.Note
	}
	return domain.Record{
		Kind:      "source_read",
		ID:        id,
		Props:     props,
		CreatedAt: r.At,
		UpdatedAt: r.At,
	}
}
