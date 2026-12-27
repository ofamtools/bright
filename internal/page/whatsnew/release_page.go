package whatsnew

import (
	"slices"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
)

// ownRelease is the release that this window runs, or else the newest one.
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

// Update does what was chosen in the dialog that says that a version is not in this window yet.
func Update(answer string) []page.Effect {
	switch answer {
	case "update":
		return []page.Effect{page.Run{Action: updateAction}}
	case "see":
		return []page.Effect{page.Run{Action: "app.about"}}
	}
	return nil
}

func (p *Page) openRelease(version string, s page.Snapshot) {
	if _, ok := releasesOn(s); ok && slices.Contains(versions(s), version) {
		p.open = false
		p.release.show(version)
		p.release.do(page.Settle{W: p.lastW, H: p.lastH, Scrolloff: p.cursor.Scrolloff()}, s)
	}
}

// closeRelease goes back to the list, to the release that was shown.
func (p *Page) closeRelease(s page.Snapshot) {
	recs := p.entries(s)
	at := p.cursor.At(len(recs))
	if i := slices.IndexFunc(recs, func(r domain.Record) bool { return r.StringProp("version") == p.release.name() }); i >= 0 && recs[at].StringProp("version") != p.release.name() {
		p.cursor.Select(i, len(recs))
	}
	p.release.close()
	p.settle(len(recs), recs, windowOf(s))
}

// doRelease is Do while the page of a release is shown. Its changes open, scroll and are
// marked as in the list; the rest is up to the release.
func (p *Page) doRelease(in page.Intent, s page.Snapshot) []page.Effect {
	rec, onChange := p.release.change(s)
	switch in := in.(type) {
	case page.Settle:
		p.lastW, p.lastH = in.W, in.H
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
	out := p.release.do(in, s)
	now, still := p.release.change(s)
	if !still {
		p.open = false
	} else if p.open && now.ID != rec.ID {
		out = append(out, p.seeEntry(now, s)...)
	}
	return out
}

func (p *Page) drawRelease(c page.Canvas, s page.Snapshot) {
	under := c
	under.Live = c.Live && !p.open
	p.release.draw(under, s, p.open)
	rec, ok := p.release.change(s)
	if !p.open || !ok || !fits(c.Area.W, c.Area.H) {
		return
	}
	r := c.Area
	w, _, bodyH := entrySize(r.W, r.H)
	p.drawEntry(c, s, render.Rect{X: r.X + r.W - w, Y: r.Y + headLines - 1, W: w, H: bodyH + 3}, rec, windowOf(s))
}
