package checkouts

import (
	"fmt"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/filelist"
	"bright/internal/render"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

const (
	oneHead      = 3  // the worktree, a blank line, the heading of the files
	sideBySide   = 88 // from this width on the diff is beside the files
	commitsShown = 5
	factLines    = 6 // THIS FILE with its four facts, and the blank line above it
)

// places are the parts of the view of one worktree, from the corner of the page on.
type places struct {
	leftW   int
	list    int // lines for files
	commits int // lines below the files, with the blank line and the heading
	facts   bool
	also    int
	diff    render.Rect
}

func (p *Unsaved) placesFor(w, h, files int) places {
	inner, room := w-6, h-1-oneHead-2 // the hint and a blank line below
	if inner < sideBySide {
		at := places{leftW: inner, list: max(3, min(files, room*2/5))}
		at.diff = render.Rect{X: 3, Y: 1 + oneHead + at.list + 1, W: inner, H: max(1, room-at.list-1)}
		return at
	}
	at := places{leftW: min(72, inner*42/100)}
	at.diff = render.Rect{X: 3 + at.leftW + 3, Y: 1 + oneHead - 1, W: inner - at.leftW - 3, H: room + 1}
	need := min(files, 6)
	if room-need >= factLines {
		at.facts = true
		room -= factLines
	}
	if n := min(len(p.commits), commitsShown); n > 0 && room-need >= n+2 {
		at.commits = n + 2
		room -= at.commits
	}
	if room-need >= 5 {
		at.also = 5
		room -= at.also
	}
	at.list = max(1, room)
	return at
}

// drawTree draws one worktree: its files, what is saved but not merged, and the diff.
func (p *Unsaved) drawTree(c page.Canvas, s page.Snapshot) {
	r, pal, now := c.Area, c.Palette, s.Now()
	t, known := p.tree()
	x, y, w := r.X+3, r.Y+1, r.W-6
	rec, _ := s.Record(domain.Ref{Kind: "worktree", ID: p.one.ID})
	p.treeHead(c, s, t, rec, x, y, w)
	hint := "j/k file · J/K scroll the diff · a agent · y p copy path · esc back"
	c.Screen.DrawTruncated(x, r.Y+r.H-1, w, hint, pal.Muted, pal.Bg, 0)
	rows := p.rows(s)
	say := func(text string) { c.Screen.DrawTruncated(x, y+2, w, text, pal.Muted, pal.Bg, 0) }
	switch {
	case p.trouble() != "":
		say(p.trouble())
		return
	case !known || t.List.Count == 0 && t.Problem == "":
		say("Everything in this worktree is saved.")
	case t.Problem != "":
		say("Could not be read: " + t.Problem)
		return
	case len(rows) == 0:
		say("Nothing matches the search. esc clears it.")
		return
	}
	at := p.placesFor(r.W, r.H, len(rows))
	head := func(y int, name string, col vt.Color, more string) {
		x := c.Screen.DrawText(x, y, at.leftW, name, col, pal.Bg, bold) + 2
		c.Screen.DrawTruncated(x, y, r.X+3+at.leftW-x, more, pal.Muted, pal.Bg, 0)
	}
	below := y + oneHead
	cur, _ := p.inOne.Current(rows)
	file, isFile := cur.File()
	if isFile {
		head(y+2, "NOT SAVED", pal.Orange, strings.Join(append([]string{count(t.List.Count, "file")}, t.List.LeftOut...), " · "))
		cols := filelist.Columns(x+2, at.leftW-2, true)
		drawn := p.inOne.Draw(c, filelist.Place{X: x + 2, Y: y + oneHead, W: at.leftW - 2, H: at.list, Gutter: 3}, rows, cols, now, nil, nil)
		c.Screen.DrawScrollBadge(x+at.leftW, y+2, p.inOne.Top(), drawn, len(rows), pal, pal.Bg)
		below += drawn + 1
		diff := at.diff
		diff.X, diff.Y = diff.X+r.X, diff.Y+r.Y
		if w >= sideBySide {
			c.Screen.DrawVLine(diff.X-2, diff.Y, diff.H, pal.Border, pal.Bg)
		}
		p.diff.Draw(c, diff, file, "since the last commit")
	} else {
		below++
	}
	if w < sideBySide {
		return
	}
	if at.commits > 0 {
		head(below, "SAVED HERE, NOT MERGED", pal.Cyan, count(len(p.commits), "commit"))
		for i, commit := range p.commits[:at.commits-2] {
			p.commitLine(c, x+2, below+1+i, at.leftW-2, commit, s)
		}
		below += at.commits
	}
	if !isFile {
		return
	}
	if at.facts {
		head(below, "THIS FILE", pal.Cyan, "")
		fact := func(i int, label, text string) {
			c.Screen.DrawText(x+2, below+i, 12, label, pal.Muted, pal.Bg, 0)
			c.Screen.DrawTruncated(x+15, below+i, at.leftW-15, text, pal.TextDim, pal.Bg, 0)
		}
		fact(1, "Changed by", file.By.Text())
		changed, commit := "not known", "not read yet"
		if !file.ChangedAt.IsZero() {
			changed = domain.Ago(file.ChangedAt, now)
		}
		if d := p.diff.Diff(); d.Path == file.Path {
			if commit = "never"; !d.CommitAt.IsZero() {
				commit = "last one " + domain.Ago(d.CommitAt, now)
			}
		}
		fact(2, "Last change", changed)
		fact(3, "In a commit", commit)
		fact(4, "Only here", file.OnlyHere())
		below += factLines
	}
	if at.also > 0 && len(file.Also) > 0 {
		head(below, "⚠ SAME FILE IN TWO WORKTREES", pal.Orange, "")
		for i, a := range file.Also[:min(3, len(file.Also))] {
			c.Screen.DrawTruncated(x+2, below+1+i, at.leftW-2, "also "+a.Branch+", "+a.By.Text(), pal.TextDim, pal.Bg, 0)
		}
	}
}

func (p *Unsaved) treeHead(c page.Canvas, s page.Snapshot, t domain.UnsavedTree, rec domain.Record, x, y, w int) {
	pal, end := c.Palette, x+w
	mark, strip := s.ProjectMark(rec), pal.Border
	if mark.Assigned {
		strip = mark.Color
	}
	c.Screen.DrawText(x, y, 1, "▎", strip, pal.Bg, 0)
	name := t.Branch
	if name == "" {
		name = rec.StringProp("branch")
	}
	at := c.Screen.DrawTruncated(x+2, y, min(w-2, max(20, w/3)), name, pal.Text, pal.Bg, bold) + 2
	add := func(text string, col vt.Color) {
		if at+runewidth.StringWidth(text) <= end {
			at = c.Screen.DrawText(at, y, end-at, text, col, pal.Bg, 0) + 3
		}
	}
	if t.WorktreeID != "" {
		text, col := t.AgentText(s.Now()), pal.TextDim
		if len(t.AtWork) > 0 {
			text, col = "● "+text, pal.Cyan
		}
		add(text, col)
	}
	if t.Temporary {
		add("macOS may empty this folder", pal.Orange)
	}
	if t.TaskID != "" {
		add("task "+s.TaskTitle(t.TaskID), pal.TextDim)
	}
	if n := len(p.commits); n > 0 {
		add(fmt.Sprintf("%s not merged", count(n, "commit")), pal.TextDim)
	}
}

func (p *Unsaved) commitLine(c page.Canvas, x, y, w int, commit domain.SavedCommit, s page.Snapshot) {
	pal := c.Palette
	age := domain.AgeSince(commit.At, s.Now())
	at := c.Screen.DrawText(x, y, 10, commit.Hash, pal.Muted, pal.Bg, 0) + 2
	c.Screen.DrawTruncated(at, y, x+w-at-6, commit.Subject, pal.TextDim, pal.Bg, 0)
	c.Screen.DrawText(x+w-len(age), y, len(age), age, pal.Muted, pal.Bg, 0)
}
