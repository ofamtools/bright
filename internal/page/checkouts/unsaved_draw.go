package checkouts

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/filelist"
	"bright/internal/page/list"
	"bright/internal/render"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

func (p *Unsaved) Draw(c page.Canvas, s page.Snapshot) {
	r, pal := c.Area, c.Palette
	lay, ok := layoutFor(r.W, r.H)
	if !ok {
		c.Screen.DrawTruncated(r.X, r.Y, r.W, "Unsaved needs more room", pal.Muted, pal.Bg, 0)
		return
	}
	if p.alone() {
		p.drawTree(c, s)
		return
	}
	f := frameFor(c, lay)
	x := f.title(c, "Unsaved")
	if p.trouble() == "" {
		n := p.board.Counts()
		if text := n.NobodyText(); text != "" {
			x = f.text(c, x, text, pal.Orange, bold)
			if n.RestText() != "" {
				x = f.text(c, x, " · ", pal.Muted, 0)
			}
		}
		f.text(c, x, n.RestText(), pal.TextDim, 0)
	}
	x = f.left()
	for i, v := range unsavedViews {
		x = f.below().chip(c, x, fmt.Sprintf("%s %d", v.label, p.count(s, i)), i, i == p.view)
	}
	rows := p.rows(s)
	if len(rows) == 0 {
		f.empty(c, s, p.trouble(), p.nothing())
		return
	}
	cols := f.fileHeads(c)
	drawn := p.files.Draw(c, f.place(lay.rows), rows, cols, s.Now(),
		func(r filelist.Row, y int, first bool) {
			if line, ok := r.Line().(treeLine); ok {
				p.heading(c, f, line.group, s, y, r.Lead() > 1, first)
			}
		},
		func(r filelist.Row, pen filelist.Pen) {
			if line, ok := r.Line().(treeLine); ok {
				line.draw(pen, f, cols, s)
			}
		})
	f.scroll(c, p.files.Top(), drawn, len(rows))
	if lay.detail > 0 {
		cur, _ := p.files.Current(rows)
		p.detail(c, f, cur, s)
	}
}

// trouble is why there is nothing to show, or nothing when all is well.
func (p *Unsaved) trouble() string {
	switch {
	case p.problem != "":
		return "Could not read the worktrees: " + p.problem
	case !p.loaded:
		return "Reading the worktrees…"
	}
	return ""
}

func (p *Unsaved) nothing() string {
	if p.view > 0 {
		return "No file here. tab shows the next view."
	}
	return "Everything is saved in " + count(p.board.Looked, "worktree") + "."
}

// heading names a group on the last line above its first row. The first one has no blank line.
func (p *Unsaved) heading(c page.Canvas, f frame, g group, s page.Snapshot, y int, blank, first bool) {
	n := p.board.Counts()
	pal := c.Palette
	name, col, number, more := "NOBODY IS WORKING ON IT", pal.Orange, n.Nobody, ""
	switch g {
	case workedOn:
		name, col, number = "BEING WORKED ON", pal.Cyan, n.Worked
	case onlyThisMac:
		name, col, number, more = "SAVED, BUT ONLY ON THIS MAC", pal.SemanticColor("yellow"), 0, "no copy on a server"
		for _, r := range p.rows(s) {
			if line, ok := r.Line().(treeLine); ok && line.group == g {
				number++
			}
		}
	}
	if blank && !first {
		y++
	}
	x := f.textAt(c, f.left(), y, name, col, bold) + 2
	if p.view == 0 && strings.TrimSpace(s.Search()) == "" {
		x = f.textAt(c, x, y, fmt.Sprint(number), pal.Muted, 0) + 2
	}
	f.textAt(c, x, y, more, pal.Muted, 0)
}

// draw draws a line about a whole worktree.
func (l treeLine) draw(pen filelist.Pen, f frame, cols list.Columns, s page.Snapshot) {
	pal, t, now := pen.Palette, l.tree, s.Now()
	rec, _ := s.Record(domain.Ref{Kind: "worktree", ID: t.WorktreeID})
	mark, strip := s.ProjectMark(rec), pal.Border
	if mark.Assigned {
		strip = mark.Color
	}
	f.gutter(pen, rec.ID != "" && s.Starred(rec), strip)
	text := func(x, end int, text string, fg vt.Color, attr vt.Attr) int {
		return pen.Screen.DrawTruncated(x, pen.Y, max(0, end-x), text, fg, pen.BG, attr)
	}
	left, end := f.names()
	right, col := t.List.LinesText(), pal.TextDim
	right = strings.TrimSpace(count(t.List.Count, "file") + " " + right)
	switch {
	case l.aside > 0:
		right = domain.AgeSince(t.Aside[l.aside-1].At, now)
	case l.group == onlyThisMac:
		right = domain.AgeSince(t.Commits[0].At, now)
	case t.Problem != "":
		right = ""
	}
	limit := end - runewidth.StringWidth(right) - 2
	text(end-runewidth.StringWidth(right), end, right, col, 0)

	// What the worktree is starts where the numbers of its files are, if there is room.
	middle := left + max(22, cols.Of("file").W*3/5)
	x := text(left, middle-2, t.Branch, pal.Text, bold)
	if t.Repo != t.Branch && x+4 < middle {
		text(x+2, middle-2, t.Repo, pal.Muted, 0)
	}
	yellow := pal.SemanticColor("yellow")
	switch {
	case l.aside > 0:
		a := t.Aside[l.aside-1]
		x = text(middle, limit, "1 bundle set aside (git: stash) · "+count(a.Files, "file"), yellow, 0)
		if a.ByGit {
			text(x+2, limit, "made by a git pull or rebase", pal.Muted, 0)
		}
	case l.group == onlyThisMac:
		x = text(middle, limit, count(t.CommitsN, "commit")+" (git: not pushed)", yellow, 0)
		if t.NoRemote {
			x = text(x+2, limit, "this repo has no other place", pal.Muted, 0)
		}
		if !t.WorkedOn() {
			text(x+2, limit, "no agent", pal.Muted, 0)
		}
	case t.Problem != "":
		text(middle, limit, "could not be read: "+t.Problem, pal.Rose, 0)
	default:
		x = middle
		if t.Main {
			x = text(x, limit, "main checkout · ", pal.TextDim, 0)
		}
		fg := pal.TextDim
		if len(t.AtWork) > 0 {
			fg = pal.Cyan
			x = text(x, limit, "● ", fg, 0)
		}
		x = text(x, limit, t.AgentText(now), fg, 0)
		if t.Temporary {
			text(x, limit, " · macOS may empty this folder", pal.Orange, 0)
		}
	}
}

// detail tells all about the line with the cursor.
func (p *Unsaved) detail(c page.Canvas, f frame, r filelist.Row, s page.Snapshot) {
	pal, now := c.Palette, s.Now()
	f.rule(c)
	t, ok := p.here(s)
	if !ok {
		return
	}
	d := f.detail(c)
	rec, _ := s.Record(domain.Ref{Kind: "worktree", ID: t.WorktreeID})
	mark := s.ProjectMark(rec)
	file, isFile := r.File()
	if !isFile {
		p.treeDetail(d, r, t, mark, pal, s)
		return
	}
	strip := pal.Border
	if mark.Assigned {
		strip = mark.Color
	}
	d.file(file, strip)
	where := []string{t.Repo, t.Branch, domain.ShortCwd(t.Path)}
	if t.Main {
		where[1] += " (main checkout)"
	}
	if t.Temporary {
		where = append(where, "macOS may empty this folder")
	}
	d.line("Where", strings.Join(where, " · "), pal.TextDim)
	d.line("Who", whoText(file, now), pal.TextDim)
	if len(file.Also) > 0 {
		d.line("Also", "⚠ not saved in "+alsoText(file), pal.Orange)
	}
	d.line("Lost if", lostText(file), pal.TextDim)
	d.hint("enter diff · a agent · t task · v lane · y p copy path · tab view · / search · r reread · " + p.readText(now))
}

// file is the path of a file with its badges.
func (d *detail) file(f domain.ChangedFile, strip vt.Color) {
	pal := d.c.Palette
	d.c.Screen.DrawText(d.x, d.y, 1, "▎", strip, pal.Bg, 0)
	x := d.c.Screen.DrawText(d.x+2, d.y, d.w-2, filelist.EndOf(f.Path, max(10, d.w-34)), pal.Text, pal.Bg, bold) + 2
	x = d.badge(x, f.IsNew(), "NEW FILE", strings.ToUpper(f.Word()), pal.Emerald)
	if f.IsNew() {
		x = d.badge(x, true, "ONLY HERE", "", pal.Orange)
	}
	if f.Staged != "" {
		d.badge(x, true, "STAGED", "", pal.Teal)
	}
	d.y++
}

func (p *Unsaved) treeDetail(d *detail, r filelist.Row, t domain.UnsavedTree, mark page.ProjectMark, pal render.Palette, s page.Snapshot) {
	now := s.Now()
	d.head(t.Branch, mark, func(x int) {
		if t.Main {
			d.badge(x, false, "", "MAIN CHECKOUT", pal.Teal)
		}
	}, t.Repo, domain.ShortCwd(t.Path), s.TaskTitle(t.TaskID))
	line, _ := r.Line().(treeLine)
	switch {
	case line.aside > 0:
		a := t.Aside[line.aside-1]
		d.line("Aside", a.Title, pal.TextDim)
		d.line("Lost if", "someone drops it (git stash drop). All worktrees of the repo share it", pal.TextDim)
	case line.group == onlyThisMac:
		for _, commit := range t.Commits[:min(3, len(t.Commits))] {
			d.line(commit.Hash, commit.Subject, pal.TextDim)
		}
	case t.Problem != "":
		d.line("Problem", t.Problem, pal.Rose)
	default:
		d.line("Agent", t.AgentText(now), pal.TextDim)
		d.line("Missing", strings.Join(append(t.List.LeftOut, "ignored files are not listed"), " · "), pal.TextDim)
	}
	d.hint("enter files · a agent · t task · v lane · tab view · / search · r reread · " + p.readText(now))
}

func (p *Unsaved) readText(now time.Time) string {
	return "read " + domain.Ago(p.board.ReadAt, now)
}

func whoText(f domain.ChangedFile, now time.Time) string {
	text := cmp.Or(f.By.Text(), "not known")
	if f.By.Why != "" {
		text += ": " + f.By.Why
	}
	if !f.ChangedAt.IsZero() {
		text += ". Last change " + domain.Ago(f.ChangedAt, now)
	}
	return text
}

func alsoText(f domain.ChangedFile) string {
	out := make([]string, len(f.Also))
	for i, a := range f.Also {
		out[i] = a.Branch + " (" + a.By.Text() + ")"
	}
	return strings.Join(out, ", ")
}

func lostText(f domain.ChangedFile) string {
	switch {
	case f.Letter == domain.LetterDeleted:
		return "nothing is lost: git still has the file"
	case f.IsNew():
		return "the folder is removed, or someone throws the file away. git has no version of it"
	}
	return "the folder is removed, or someone throws the change away. git has the file without it"
}
