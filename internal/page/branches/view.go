package branches

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/commitlist"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/filelist"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"

	"github.com/mattn/go-runewidth"
)

//go:embed view.json
var viewRaw []byte

const (
	bold                  = vt.AttrBold
	leastWidth            = 56
	leastHeight           = 18
	defaultScreenRightKey = "ctrl+f"
	defaultScreenLeftKey  = "ctrl+b"
)

// plan is where the parts of the page go. It has no methods: it is worked out for each frame.
type plan struct {
	x, w, top, names, lines, shown, rows, foot int
	tree, left, right                          render.Rect
	heads, small                               bool
}

func (p *Page) plan() plan { return p.planIn(render.Rect{W: p.w, H: p.h}) }

func (p *Page) planIn(r render.Rect) plan {
	at := plan{x: r.X + 2, w: r.W - 4, top: r.Y, small: r.W < leastWidth || r.H < leastHeight}
	if r.H >= 34 {
		at.top++
	}
	at.foot, at.tree = r.Y+r.H-2, render.Rect{X: at.x, Y: at.top + 3, W: at.w, H: max(4, r.H*55/100)}
	if at.lines = at.tree.H - 1; p.walk == nil {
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
	at.left, at.right = render.Rect{X: at.x, Y: y, W: half - 2, H: h}, render.Rect{X: at.x + half + 1, Y: y, W: at.w - half - 1, H: h}
	if at.heads, at.rows = h >= 9, h-2; at.heads {
		at.rows--
	}
	at.rows = max(0, at.rows)
	return at
}

type word = declarative.Word

func wd(text, tone string) word  { return word{Text: text, Tone: tone} }
func wdb(text, tone string) word { return word{Text: text, Tone: tone, Bold: true} }
func dimW(text string) word      { return wd(text, "muted") }
func softW(text string) word     { return wd(text, "dim") }
func loudW(text string) word     { return wdb(text, "text") }

func newPage() *Page {
	var parts map[string]json.RawMessage
	if err := json.Unmarshal(viewRaw, &parts); err != nil {
		panic("branches view.json: " + err.Error())
	}
	noop := func(page.Intent, page.Snapshot) ([]page.Effect, bool) { return nil, false }
	sub := func(name string, read func(page.Snapshot) declarative.Reading, painters map[string]declarative.Painter) *declarative.Host {
		return declarative.New(declarative.Spec{View: parts[name], Arrange: presenter.NewList, Read: read, Do: noop, Painters: painters})
	}
	p := &Page{walks: map[string]*Walker{}, search: searchbox.New()}
	p.host = declarative.New(declarative.Spec{
		View: parts["page"], Arrange: presenter.NewList, MinW: leastWidth, MinH: leastHeight,
		Read: p.readPage, Do: noop, Painters: map[string]declarative.Painter{"workspace": p.drawWorkspace},
	})
	p.commitsHost = sub("commits", p.readCommits, map[string]declarative.Painter{"commitHeads": p.drawCommitHeads, "commitRow": p.drawCommitRow})
	p.filesHost = sub("files", p.readFiles, map[string]declarative.Painter{"filelist": p.drawFileList})
	p.diffHost = sub("diff", func(page.Snapshot) declarative.Reading { return declarative.Reading{} }, map[string]declarative.Painter{"diffview": p.drawDiffView})
	return p
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	p.drawArea, p.drawLive = c.Area, c.Live
	p.host.Draw(c, s)
}

func (p *Page) readPage(s page.Snapshot) declarative.Reading {
	return declarative.Reading{Values: func() []value.Field { return p.pageValues(s) }}
}

func (p *Page) pageValues(s page.Snapshot) []value.Field {
	at := p.planIn(p.drawArea)
	head := []word{loudW("Compare"), dimW(" · " + p.in.Repo)}
	if p.in.Repos > 1 {
		head = append(head, dimW(fmt.Sprintf("   %d of %d repos, ", p.in.Place, p.in.Repos)), softW("tab"), dimW(" the next"))
	}
	if p.walk == nil {
		text := "Reading the commits…"
		if p.in.Problem != "" {
			text = "Could not read the commits: " + p.in.Problem
		} else if p.in.RepoID == "" {
			text = "Mabuchii knows no repo yet. The command mabu repo sync adds the one you are in."
		}
		return []value.Field{declarative.Flag("hasGraph", false), declarative.Words("head", head...), declarative.Text("emptyText", text)}
	}
	commits, branches := p.walk.Counts()
	info := count(commits, "commit") + " · " + count(branches, "branch")
	if p.in.Problem != "" {
		info = "could not read it again: " + p.in.Problem
	}
	state, pinHint := p.stateWords(s.Now())
	foot1, foot2 := p.footWords(at.w, s)
	return []value.Field{
		declarative.Flag("hasGraph", true), declarative.Flag("hasInfo", wordsWidth(head)+runewidth.StringWidth(info)+2 < at.w),
		declarative.Flag("pinHint", pinHint), declarative.Words("head", head...), declarative.Text("info", info),
		declarative.Words("state", state...), declarative.Words("foot1", foot1...), declarative.Words("foot2", foot2...),
	}
}

func (p *Page) stateWords(now time.Time) ([]word, bool) {
	if p.waiting {
		return []word{wdb("Jump to which one? ", "gold"), dimW("The letters stand on the dots. "), loudW("v"), dimW(" the range before this one")}, false
	}
	w, sel := p.walk, p.selection
	r := sel.Range
	if sel.One {
		c, name := w.Commit(r.To), w.Name(r.To)
		if sel.Fold > 0 {
			first := w.Commit(r.Commits[len(r.Commits)-1])
			return []word{dimW("On "), loudW(fmt.Sprintf("%d commits as one", sel.Fold)),
				dimW(", " + first.At.Local().Format("2 Jan 15:04") + " to " + c.At.Local().Format("2 Jan 15:04") + " · "), loudW("z"), dimW(" opens them")}, true
		}
		if f, ok := w.Unsaved(r.To); ok {
			return []word{dimW("On "), loudW(name), softW(" · changes that are in no commit, in " + domain.ShortCwd(f.Path))}, true
		}
		words := []word{dimW("On "), loudW(name)}
		if name != c.Short() {
			words = append(words, wd(" "+c.Short(), "gold"))
		}
		words = append(words, softW(" · "+domain.OthersText(c.Subject)), dimW(" · "+domain.OthersText(c.Author)+", "+domain.AgeSince(c.At, now)))
		if names := slices.DeleteFunc(slices.Clone(c.Names), func(n string) bool { return strings.HasPrefix(name, n) }); len(names) > 0 {
			words = append(words, wd(" · "+strings.Join(names[:min(3, len(names))], " "), "gold"))
			if more := len(names) - 3; more > 0 {
				words = append(words, dimW(fmt.Sprintf(" and %d more", more)))
			}
		}
		return words, true
	}
	words := []word{wdb("LIVE", "focus")}
	if w.Locked() {
		words[0] = wdb("LOCKED", "gold")
	}
	if text := w.ChosenText(); text != "" {
		words = append(words, wd(" "+text+" ·", "gold"))
	}
	words = append(words, dimW(" in "), loudW(w.EndName(r.To)), dimW(" and not in "), loudW(w.EndName(r.From)))
	if subj := w.RangeCommitSubject(r); subj != "" {
		words = append(words, softW(" · "+subj))
	}
	if note := w.about(r); note != "" {
		words = append(words, dimW(" · "), wd(note, "orange"))
	}
	if r.Other > 0 {
		words = append(words, dimW(fmt.Sprintf(" · the other side has %d, ", r.Other)), loudW("r"), dimW(" turns it"))
	}
	return words, false
}

func (p *Page) footWords(w int, s page.Snapshot) (row1, row2 []word) {
	if p.locked() {
		row1 = keyWords(w, "j k", "in the list", "tab", "other list", "enter", "diff", "%", "other pin", "space", "take this pin up", "esc", "back", "r", "turn", "c", "next comparison", "'v", "last range")
	} else {
		row1 = keyWords(w, "h l", "commit", "j k", "branch", "w b", "large dot", "'", "by letter", "0 $", "ends", "/", "find", "c", "compare", "space", "pin", "esc", "back")
	}
	if note := cmp.Or(p.note, p.walk.Note()); note != "" {
		row2 = []word{wd(note, "gold")}
	} else if len(p.walk.Pins()) > 0 {
		row2 = []word{wd("$ "+p.walk.Command(), "violet"), dimW("   y g copies it, y f the files")}
	} else {
		screenKeys := page.JoinKeys(" ",
			cmp.Or(page.OtherCommandKey(s, "branches", "screen right", 0, defaultScreenRightKey), defaultScreenRightKey),
			cmp.Or(page.OtherCommandKey(s, "branches", "screen left", 0, defaultScreenLeftKey), defaultScreenLeftKey),
		)
		row2 = keyWords(w, "%", "pin and cursor change places", "z", "open or close a fold", "~", "newest left or right", "Z", "all branches", screenKeys, "a screen", "y g", "copy as a git command")
	}
	return row1, row2
}

func keyWords(avail int, pairs ...string) []word {
	var out []word
	for k, x := 0, 0; k+1 < len(pairs); k += 2 {
		n := runewidth.StringWidth(pairs[k]+pairs[k+1]) + 1
		if k > 0 {
			n += 3
		}
		if x+n > avail {
			break
		}
		if k > 0 {
			out = append(out, wd(" · ", "border"))
		}
		out = append(out, loudW(pairs[k]), dimW(" "+pairs[k+1]))
		x += n
	}
	return out
}

func wordsWidth(words []word) int {
	w := 0
	for _, x := range words {
		w += runewidth.StringWidth(x.Text)
	}
	return w
}

func count(n int, name string) string {
	if n == 1 {
		return "1 " + name
	}
	if strings.HasSuffix(name, "ch") {
		name += "e"
	}
	return fmt.Sprintf("%d %ss", n, name)
}

func (p *Page) drawWorkspace(at declarative.Place) {
	if p.walk == nil {
		return
	}
	pl, letters := p.planIn(p.drawArea), map[int]string{}
	if p.waiting {
		for k, n := range p.walk.Letters() {
			letters[n] = k
		}
	}
	newPicture(at.Canvas, p.walk, p.in.AtWork, letters, pl).draw()
	if pl.left.H < 4 {
		return
	}
	drawSub := func(h *declarative.Host, rect render.Rect) {
		sub := at.Canvas
		sub.Area = rect
		h.Do(page.Settle{W: rect.W, H: rect.H}, at.Snapshot)
		h.Draw(sub, at.Snapshot)
	}
	switch {
	case p.open == (wanted{}):
		drawSub(p.commitsHost, pl.left)
		drawSub(p.filesHost, pl.right)
	case p.onFiles:
		drawSub(p.filesHost, pl.right)
		drawSub(p.diffHost, pl.left)
	default:
		drawSub(p.commitsHost, pl.left)
		drawSub(p.diffHost, pl.right)
	}
}

func (p *Page) readCommits(_ page.Snapshot) declarative.Reading {
	nodes, on, only, saved := p.selection.Range.Commits, p.locked() && !p.onFiles && p.drawLive, 0, 0
	for _, n := range nodes {
		if _, unsaved := p.walk.Unsaved(n); !unsaved {
			if saved++; p.walk.Commit(n).OnlyHere {
				only++
			}
		}
	}
	title, empty := fmt.Sprint(saved), "Walk on: what lies between the pin and the cursor comes here"
	if saved < len(nodes) {
		title += " and what is not saved"
	}
	if p.locked() {
		empty = "Nothing: the other point has all of it"
	}
	head := []word{wdb("COMMITS ", "cyan"), loudW(title)}
	if only > 0 {
		head = append(head, wd(fmt.Sprintf("  %d only on this Mac", only), "orange"))
	}
	pl, cur, top := p.planIn(p.drawArea), p.commits.At(len(nodes)), p.commits.Top()
	var lines []declarative.Line
	for k := top; k < min(len(nodes), top+max(0, pl.rows)); k++ {
		selected := on && k == cur
		lines = append(lines, declarative.Line{
			Key:    fmt.Sprintf("%d:%d", k, nodes[k]),
			Values: func() []value.Field { return []value.Field{declarative.Flag("selected", selected)} },
		})
	}
	return declarative.Reading{Lines: lines, Values: func() []value.Field {
		return []value.Field{declarative.Flag("active", on), declarative.Words("head", head...), declarative.Text("empty", empty)}
	}}
}

func (p *Page) drawCommitHeads(at declarative.Place) {
	if p.planIn(p.drawArea).heads {
		commitlist.Heads(commitlist.Pen{Screen: at.Canvas.Screen, Palette: at.Canvas.Palette, BG: at.Back, Y: at.Rect.Y}, commitlist.Columns(at.Rect.X+3, at.Rect.W-4))
	}
}

func (p *Page) drawCommitRow(at declarative.Place) {
	nodes, k := p.selection.Range.Commits, p.commits.Top()+at.Line
	if at.Line < 0 || k >= len(nodes) {
		return
	}
	pen := commitlist.Pen{Screen: at.Canvas.Screen, Palette: at.Canvas.Palette, BG: at.Back, Y: at.Rect.Y, Selected: p.locked() && !p.onFiles && p.drawLive && k == p.commits.At(len(nodes))}
	commitlist.Draw(pen, commitlist.Columns(at.Rect.X+3, at.Rect.W-4), p.walk.Commit(nodes[k]), at.Snapshot.Now())
}

func (p *Page) readFiles(_ page.Snapshot) declarative.Reading {
	on, fl := p.locked() && p.onFiles && p.drawLive, p.files
	words := []word{wdb("FILES ", "cyan"), loudW(fmt.Sprint(fl.Count))}
	if p.reading() {
		words[1] = dimW(fmt.Sprint(fl.Count) + "  reading…")
	} else {
		if fl.Added > 0 {
			words = append(words, wd(fmt.Sprintf("  +%d", fl.Added), "emerald"))
		}
		if fl.Removed > 0 {
			words = append(words, wd(fmt.Sprintf("  −%d", fl.Removed), "rose"))
		}
		if p.problem != "" {
			words = append(words, wd("  "+p.problem, "rose"))
		} else if len(fl.LeftOut) > 0 {
			words = append(words, dimW("  "+strings.Join(fl.LeftOut, " · ")))
		}
	}
	return declarative.Reading{Values: func() []value.Field {
		return []value.Field{declarative.Flag("active", on), declarative.Words("head", words...)}
	}}
}

func (p *Page) drawFileList(at declarative.Place) {
	c, pal := at.Canvas, at.Canvas.Palette
	if p.reading() {
		pal.Text, pal.TextDim, pal.Emerald, pal.Rose, pal.Amber = pal.Border, pal.Border, pal.Border, pal.Border, pal.Border
	}
	c.Live, c.Palette = p.locked() && p.onFiles && p.drawLive, pal
	p.fileRows.Draw(c, filelist.Place{X: at.Rect.X + 3, Y: at.Rect.Y, W: at.Rect.W - 4, H: p.planIn(p.drawArea).rows, Gutter: 3}, p.rows(), filelist.Columns(at.Rect.X+3, at.Rect.W-4, true), at.Snapshot.Now(), nil, nil)
}

func (p *Page) drawDiffView(at declarative.Place) {
	diff := p.diff.Diff()
	p.diff.Draw(at.Canvas, at.Rect, domain.ChangedFile{Path: p.open.Label, Added: diff.Added, Removed: diff.Removed}, "J K scroll")
}
