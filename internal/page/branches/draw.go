package branches

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/commitlist"
	"bright/internal/page/filelist"
	"bright/internal/render"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

const bold = vt.AttrBold

const (
	leastWidth  = 56
	leastHeight = 18
)

// plan is where the parts of the page go. It has no methods: it is worked out for each frame.
type plan struct {
	x, w, top   int
	names       int         // the width of the names of the branches
	tree        render.Rect // the dates, and below them the dots
	lines       int         // so many rows there can be for the dots
	shown       int         // and so many have something in them
	left, right render.Rect // the two lists
	rows        int         // what fits in one of them
	heads       bool        // with the names of the columns
	foot        int
	small       bool
}

func (p *Page) plan() plan { return p.planIn(render.Rect{W: p.w, H: p.h}) }

func (p *Page) planIn(r render.Rect) plan {
	at := plan{x: r.X + 2, w: r.W - 4, top: r.Y, small: r.W < leastWidth || r.H < leastHeight}
	if r.H >= 34 {
		at.top++
	}
	at.foot = r.Y + r.H - 2
	at.tree = render.Rect{X: at.x, Y: at.top + 3, W: at.w, H: max(4, r.H*55/100)}
	at.lines = at.tree.H - 1
	if p.walk == nil {
		return at
	}
	lines := p.walk.Lines().Shown
	for _, l := range lines {
		at.names = max(at.names, runewidth.StringWidth(l.Name))
	}
	at.names = max(11, min(at.names, 30, at.w/4))
	rows := 2
	if len(lines)*2+1 > at.lines {
		rows = 1
	}
	at.shown = min(at.lines, len(lines)*rows+rows-1)
	y := at.tree.Y + at.shown + 3
	h, half := max(0, at.foot-1-y), at.w*53/100
	at.left = render.Rect{X: at.x, Y: y, W: half - 2, H: h}
	at.right = render.Rect{X: at.x + half + 1, Y: y, W: at.w - half - 1, H: h}
	at.heads = h >= 9
	if at.rows = h - 2; at.heads {
		at.rows--
	}
	at.rows = max(0, at.rows)
	return at
}

// word is a piece of text in one colour.
type word struct {
	text string
	fg   vt.Color
	attr vt.Attr
}

// ink writes pieces of text on the background of the page.
type ink struct {
	c   page.Canvas
	pal render.Palette
}

// write writes them one after the other and returns where the next may start.
func (i ink) write(x, y, end int, words ...word) int {
	for _, w := range words {
		if x >= end {
			break
		}
		x = i.c.Screen.DrawTruncated(x, y, end-x, w.text, w.fg, i.pal.Bg, w.attr)
	}
	return x
}

func (i ink) right(end, y int, w word) int {
	x := end - runewidth.StringWidth(w.text)
	i.write(x, y, end, w)
	return x
}

func (i ink) dim(text string) word    { return word{text: text, fg: i.pal.Muted} }
func (i ink) soft(text string) word   { return word{text: text, fg: i.pal.TextDim} }
func (i ink) loud(text string) word   { return word{text: text, fg: i.pal.Text, attr: bold} }
func (i ink) palette() render.Palette { return i.pal }

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	i := ink{c: c, pal: c.Palette}
	at := p.planIn(c.Area)
	if at.small {
		i.write(c.Area.X, c.Area.Y, c.Area.X+c.Area.W, i.dim("The commits need more room"))
		return
	}
	end := at.x + at.w
	x := i.write(at.x, at.top, end, i.loud("Branches"), i.dim(" · "+p.in.Repo))
	if p.in.Repos > 1 {
		x = i.write(x, at.top, end, i.dim(fmt.Sprintf("   %d of %d repos, ", p.in.Place, p.in.Repos)), i.soft("tab"), i.dim(" the next"))
	}
	if p.walk == nil {
		text := "Reading the commits…"
		switch {
		case p.in.Problem != "":
			text = "Could not read the commits: " + p.in.Problem
		case p.in.RepoID == "":
			text = "Bright knows no repo yet. The command bright repo sync adds the one you are in."
		}
		i.write(at.x, at.top+2, end, i.dim(text))
		return
	}
	commits, branches := p.walk.Counts()
	info := count(commits, "commit") + " · " + count(branches, "branch")
	if p.in.Problem != "" {
		info = "could not read it again: " + p.in.Problem
	}
	if x+runewidth.StringWidth(info)+2 < end {
		i.right(end, at.top, i.dim(info))
	}
	now := s.Now()
	p.state(i, at, now)
	letters := map[int]string{}
	if p.waiting {
		for k, n := range p.walk.Letters() {
			letters[n] = k
		}
	}
	newPicture(c, p.walk, p.in.AtWork, letters, at).draw()
	if at.left.H >= 4 {
		p.lists(i, at, now)
	}
	p.foot(i, at)
}

// state says in one line what the lists show.
func (p *Page) state(i ink, at plan, now time.Time) {
	pal, y, end := i.palette(), at.top+1, at.x+at.w
	if p.waiting {
		i.write(at.x, y, end, word{"Jump to which one? ", pal.Gold, bold}, i.dim("The letters stand on the dots. "), i.loud("v"), i.dim(" the range before this one"))
		return
	}
	w, sel := p.walk, p.selection
	r := sel.Range
	if sel.One {
		room := i.right(end, y, i.dim("space drops a pin")) - 2
		c, name := w.Commit(r.To), w.Name(r.To)
		if sel.Fold > 0 {
			first := w.Commit(r.Commits[len(r.Commits)-1])
			i.write(at.x, y, room, i.dim("On "), i.loud(fmt.Sprintf("%d commits as one", sel.Fold)),
				i.dim(", "+first.At.Local().Format("2 Jan 15:04")+" to "+c.At.Local().Format("2 Jan 15:04")+" · "), i.loud("z"), i.dim(" opens them"))
			return
		}
		if f, ok := w.Unsaved(r.To); ok {
			i.write(at.x, y, room, i.dim("On "), i.loud(name), i.soft(" · changes that are in no commit, in "+domain.ShortCwd(f.Path)))
			return
		}
		words := []word{i.dim("On "), i.loud(name)}
		if name != c.Short() {
			words = append(words, word{" " + c.Short(), pal.Gold, 0})
		}
		words = append(words, i.soft(" · "+domain.OthersText(c.Subject)), i.dim(" · "+domain.OthersText(c.Author)+", "+domain.AgeSince(c.At, now)))
		if names := slices.DeleteFunc(slices.Clone(c.Names), func(n string) bool { return strings.HasPrefix(name, n) }); len(names) > 0 {
			words = append(words, word{" · " + strings.Join(names[:min(3, len(names))], " "), pal.Gold, 0})
			if more := len(names) - 3; more > 0 {
				words = append(words, i.dim(fmt.Sprintf(" and %d more", more)))
			}
		}
		i.write(at.x, y, room, words...)
		return
	}
	words := []word{{"LIVE", pal.Focus, bold}}
	if w.Locked() {
		words = []word{{"LOCKED", pal.Gold, bold}}
	}
	if text := w.ChosenText(); text != "" {
		words = append(words, word{" " + text + " ·", pal.Gold, 0})
	}
	words = append(words, i.dim(" in "), i.loud(w.EndName(r.To)), i.dim(" and not in "), i.loud(w.EndName(r.From)))
	if note := w.about(r); note != "" {
		words = append(words, i.dim(" · "), word{note, pal.Orange, 0})
	}
	if r.Other > 0 {
		words = append(words, i.dim(fmt.Sprintf(" · the other side has %d, ", r.Other)), i.loud("r"), i.dim(" turns it"))
	}
	i.write(at.x, y, end, words...)
}

func count(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	if strings.HasSuffix(word, "ch") {
		word += "e"
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// ---- the lists

func (p *Page) lists(i ink, at plan, now time.Time) {
	if p.open == (wanted{}) {
		p.drawCommits(i, at, now)
		p.drawFiles(i, at, now)
		return
	}
	other := at.right // the diff takes the place of the list without the keys
	if p.onFiles {
		other = at.left
		p.drawFiles(i, at, now)
	} else {
		p.drawCommits(i, at, now)
	}
	i.border(other, false)
	diff := p.diff.Diff()
	p.diff.Draw(i.canvas(), render.Rect{X: other.X, Y: other.Y + 1, W: other.W, H: other.H - 1}, domain.ChangedFile{Path: p.open.Label, Added: diff.Added, Removed: diff.Removed}, "J K scroll")
}

func (i ink) canvas() page.Canvas { return i.c }

// border is the line above a list. The one with the keys has the colour of the focus.
func (i ink) border(r render.Rect, on bool) {
	fg := i.pal.Border
	if on {
		fg = i.pal.Focus
	}
	for x := range r.W {
		i.c.Screen.SetCell(r.X+x, r.Y, vt.Cell{Rune: '━', FG: fg, BG: i.pal.Bg, Width: 1})
	}
}

func (p *Page) drawCommits(i ink, at plan, now time.Time) {
	r, pal, c := at.left, i.palette(), i.canvas()
	on := p.locked() && !p.onFiles && c.Live
	i.border(r, on)
	nodes, only, saved := p.selection.Range.Commits, 0, 0
	for _, n := range nodes {
		if _, unsaved := p.walk.Unsaved(n); unsaved {
			continue
		}
		if saved++; p.walk.Commit(n).OnlyHere {
			only++
		}
	}
	title := fmt.Sprint(saved)
	if saved < len(nodes) {
		title += " and what is not saved"
	}
	x, y := i.write(r.X, r.Y+1, r.X+r.W, word{"COMMITS ", pal.Cyan, bold}, i.loud(title)), r.Y+2
	if only > 0 {
		i.write(x+2, r.Y+1, r.X+r.W, word{fmt.Sprintf("%d only on this Mac", only), pal.Orange, 0})
	}
	cols := commitlist.Columns(r.X+3, r.W-4)
	if len(nodes) == 0 {
		hint := "Walk on: what lies between the pin and the cursor comes here"
		if p.locked() {
			hint = "Nothing: the other point has all of it"
		}
		i.write(r.X+1, y, r.X+r.W, i.dim(hint))
		return
	}
	if at.heads {
		commitlist.Heads(commitlist.Pen{Screen: c.Screen, Palette: pal, BG: pal.Bg, Y: y}, cols)
		y++
	}
	for k := p.commits.Top(); k < len(nodes) && k < p.commits.Top()+at.rows; k++ {
		pen := commitlist.Pen{Screen: c.Screen, Palette: pal, BG: pal.Bg, Y: y, Selected: on && k == p.commits.At(len(nodes))}
		row := render.Rect{X: r.X, Y: y, W: r.W, H: 1}
		if pen.Selected {
			pen.BG = pal.FocusBg
			c.Screen.FillRect(row, ' ', pal.Text, pal.FocusBg, 0)
			c.Screen.SetCell(r.X, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: pal.FocusBg, Width: 1})
		}
		c.Screen.AddHit(render.HitZone{Rect: row, Scope: "page", Kind: "commit", Index: k, Sub: nodes[k]})
		commitlist.Draw(pen, cols, p.walk.Commit(nodes[k]), now)
		y++
	}
}

func (p *Page) drawFiles(i ink, at plan, now time.Time) {
	r, pal, c := at.right, i.palette(), i.canvas()
	on := p.locked() && p.onFiles && c.Live
	i.border(r, on)
	list, end := p.files, r.X+r.W
	words := []word{{"FILES ", pal.Cyan, bold}, i.loud(fmt.Sprint(list.Count))}
	if list.Added > 0 {
		words = append(words, word{fmt.Sprintf("  +%d", list.Added), pal.Emerald, 0})
	}
	if list.Removed > 0 {
		words = append(words, word{fmt.Sprintf("  −%d", list.Removed), pal.Rose, 0})
	}
	switch {
	case p.reading(): // the ones of before stay in sight, but quiet
		words = []word{{"FILES ", pal.Cyan, bold}, i.dim(fmt.Sprint(list.Count) + "  reading…")}
		pal.Text, pal.TextDim, pal.Emerald, pal.Rose, pal.Amber = pal.Border, pal.Border, pal.Border, pal.Border, pal.Border
	case p.problem != "":
		words = append(words, word{"  " + p.problem, pal.Rose, 0})
	case len(list.LeftOut) > 0:
		words = append(words, i.dim("  "+strings.Join(list.LeftOut, " · ")))
	}
	i.write(r.X, r.Y+1, end, words...)
	c.Live, c.Palette = on, pal
	cols := filelist.Columns(r.X+3, r.W-4, true)
	p.fileRows.Draw(c, filelist.Place{X: r.X + 3, Y: r.Y + 2, W: r.W - 4, H: at.rows, Gutter: 3}, p.rows(), cols, now, nil, nil)
}

// ---- the keys

func (p *Page) foot(i ink, at plan) {
	end := at.x + at.w
	keys := func(y int, pairs ...string) {
		x := at.x
		for k := 0; k+1 < len(pairs); k += 2 {
			n := runewidth.StringWidth(pairs[k]+pairs[k+1]) + 1
			if k > 0 {
				n += 3
			}
			if x+n > end { // no half words
				return
			}
			if k > 0 {
				x = i.write(x, y, end, word{" · ", i.palette().Border, 0})
			}
			x = i.write(x, y, end, i.loud(pairs[k]), i.dim(" "+pairs[k+1]))
		}
	}
	if p.locked() {
		keys(at.foot, "j k", "in the list", "tab", "other list", "enter", "diff", "%", "other pin", "space", "take this pin up", "esc", "back", "r", "turn", "c", "next comparison", "'v", "last range")
	} else {
		keys(at.foot, "h l", "commit", "j k", "branch", "w b", "large dot", "'", "by letter", "0 $", "ends", "/", "find", "c", "compare", "space", "pin", "esc", "back")
	}
	if note := cmp.Or(p.note, p.walk.Note()); note != "" {
		i.write(at.x, at.foot+1, end, word{note, i.palette().Gold, 0})
	} else if len(p.walk.Pins()) > 0 {
		i.write(at.x, at.foot+1, end, word{"$ " + p.walk.Command(), i.palette().Violet, 0}, i.dim("   y g copies it, y f the files"))
	} else {
		keys(at.foot+1, "%", "pin and cursor change places", "z", "open or close a fold", "~", "newest left or right", "Z", "all branches", "ctrl+f ctrl+b", "a screen", "y g", "copy as a git command")
	}
}
