package releases

import (
	"slices"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/here"
	"ofam.dev/o-tui/value"
)

// divider is the line between what this window has, from the release that it runs down, and what it
// gets only with its next update. It is part of a row's height and can not be selected.
type divider struct {
	win    here.Window // none when the shown repo is not Mabuchii's own
	on     bool
	at     int  // the row that it stands by
	below  bool // all that shows is above it, so it follows the last row
	midway bool // the row does not begin its section
}

// place finds where the line stands in the rows.
func (p *Page) place(l rows, s page.Snapshot) (d divider) {
	if !p.mabuchiis(s) {
		return d
	}
	if d.win = here.Of(s); !d.win.Known() {
		return d
	}
	// A release that is still at work can be installed already.
	d.at = slices.IndexFunc(l.all, func(r row) bool {
		return r.rel != nil && r.part == nil && !d.win.Newer(r.rel.Version()) && (r.rel.Out() || d.win.Runs(r.rel.Version()))
	})
	if d.at < 0 { // the one that runs is not listed, and nothing older is
		for d.at = len(l.all) - 1; d.at >= 0 && !p.shows(l, d.at); d.at-- {
		}
		d.on, d.below = d.at >= 0, true
		return d
	}
	if l.all[d.at].in == earlier {
		// above the row that opens them, when it is their first one or they are closed
		top := slices.IndexFunc(l.all, func(r row) bool { return r.in == earlier })
		if d.at == top+1 || !p.shows(l, d.at) {
			d.at = top
		}
	}
	d.on = d.at > 0 // nothing stands above the first row
	d.midway = d.on && l.all[d.at-1].in == l.all[d.at].in
	return d
}

// mabuchiis is true when the shown repo is Mabuchii's own: only its versions say something about the window.
func (p *Page) mabuchiis(s page.Snapshot) bool {
	w, ok := s.(page.RunningWindow)
	if !ok {
		return false
	}
	for rec := range s.Records("repo") {
		if rec.ID == p.repo {
			return w.OwnRepo(rec)
		}
	}
	return false
}

// shows is true for a row that no closed row hides.
func (p *Page) shows(l rows, i int) bool {
	r := l.all[i]
	return r.under == 0 || p.shows(l, r.under-1) && (r.pinned || p.host.Open(idOf(l.all[r.under-1])))
}

// text is what the line says.
func (p *Page) text(d divider, width int) string {
	newer, coming := 0, 0
	for _, h := range p.book.NotOut() {
		if p.book.RepoOf(h.Record()) == p.repo {
			coming++
		}
	}
	for _, rel := range p.book.Releases() {
		switch {
		case rel.RepoID() != p.repo || d.win.Runs(rel.Version()):
		case rel.Out() && d.win.Newer(rel.Version()):
			newer++
		case rel.State() == domain.ReleaseAtWork:
			coming += len(rel.In())
		}
	}
	if newer > 0 {
		return d.win.Line(width, "", plural(newer, "newer release", "newer releases")+" above", true)
	}
	more := ""
	if coming > 0 {
		more = plural(coming, "branch is", "branches are") + " coming"
	}
	return d.win.Line(width, ", the newest", more, false)
}

// mark gives the row that the line stands by the room and the values for it.
func (p *Page) mark(out []declarative.Line, d divider) {
	if !d.on {
		return
	}
	line, values := &out[d.at], out[d.at].Values
	line.Height = max(1, line.Height) + 2 // the line and the empty line under or over it
	if d.midway {
		line.Height++
	}
	line.Values = func() []value.Field {
		w, _ := p.host.Size()
		name := "lineAbove"
		if d.below {
			name = "lineBelow"
		}
		return append(values(), flag(name, true), flag("lineMidway", d.midway), text("lineText", p.text(d, w-4)))
	}
}
