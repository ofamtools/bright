package filelist

import (
	"fmt"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// DiffView shows what is different in one file, and how far it is scrolled.
type DiffView struct {
	diff   domain.FileDiff
	err    string
	lines  []diffLine
	top    int
	height int
}

// diffLine is a line on the screen: the title of a place, a line of the file, or a blank.
type diffLine struct {
	title string
	line  domain.DiffLine
	part  int
	blank bool
}

// Path is the file that is shown.
func (v *DiffView) Path() string { return v.diff.Path }

// Diff is what was read last.
func (v *DiffView) Diff() domain.FileDiff { return v.diff }

// Show takes a diff that was read. The same file keeps its place.
func (v *DiffView) Show(d domain.FileDiff, err error) {
	if d.Path != v.diff.Path || d.Source != v.diff.Source {
		v.top = 0
	}
	v.diff, v.err, v.lines = d, "", v.lines[:0]
	if err != nil {
		v.err = err.Error()
	}
	for i, p := range d.Parts {
		if i > 0 {
			v.lines = append(v.lines, diffLine{part: i, blank: true})
		}
		v.lines = append(v.lines, diffLine{title: p.Title, part: i})
		for _, l := range p.Lines {
			v.lines = append(v.lines, diffLine{line: l, part: i})
		}
	}
	v.Scroll(0)
}

// Scroll moves by lines, as far as there are any.
func (v *DiffView) Scroll(by int) {
	v.top = max(0, min(v.top+by, len(v.lines)-v.height))
}

// Settle sets how many lines there are to show the diff in.
func (v *DiffView) Settle(lines int) {
	v.height = max(1, lines-diffHead-diffFoot)
	v.Scroll(0)
}

const (
	diffHead = 2 // the name and a blank line
	diffFoot = 2 // a blank line and what is not in sight
)

// Draw draws the diff of a file of the list. While another one is still being read it says so.
func (v *DiffView) Draw(c page.Canvas, at render.Rect, f domain.ChangedFile, since string) {
	pal, scr := c.Palette, c.Screen
	c.Screen.AddHit(render.HitZone{Rect: at, Scope: "page", Kind: "region", ID: "diff"})
	x := scr.DrawText(at.X, at.Y, at.W-2, EndOf(f.Path, max(10, at.W-16)), pal.Text, pal.Bg, vt.AttrBold) + 2
	x = scr.DrawText(x, at.Y, at.X+at.W-x, signed("+", f.Added), pal.Emerald, pal.Bg, 0) + 1
	x = scr.DrawText(x, at.Y, at.X+at.W-x, signed("−", f.Removed), pal.Rose, pal.Bg, 0) + 2
	if x+len(since) <= at.X+at.W {
		scr.DrawText(at.X+at.W-len(since), at.Y, len(since), since, pal.Muted, pal.Bg, 0)
	}
	say := func(y int, text string) { scr.DrawTruncated(at.X, y, at.W, text, pal.Muted, pal.Bg, 0) }
	y := at.Y + diffHead
	switch {
	case v.diff.Path != f.Path:
		say(y, "Reading the diff…")
		return
	case v.err != "":
		say(y, "Could not read the diff: "+v.err)
		return
	case len(v.lines) == 0:
		say(y, v.diff.Note)
		return
	}
	end := min(len(v.lines), v.top+at.H-diffHead-diffFoot)
	for i := v.top; i < end; i++ {
		v.lines[i].draw(c, at, y)
		y++
	}
	var foot []string
	if n := len(v.lines) - end; n > 0 {
		foot = append(foot, fmt.Sprintf("%d more lines", n))
		if more := v.lines[len(v.lines)-1].place() - v.lines[end-1].place(); more == 1 {
			foot = append(foot, "1 more place in this file")
		} else if more > 1 {
			foot = append(foot, fmt.Sprintf("%d more places in this file", more))
		}
	}
	if v.diff.Note != "" {
		foot = append(foot, v.diff.Note)
	}
	say(at.Y+at.H-1, strings.Join(foot, " · "))
}

// place is which place in the file the line belongs to.
func (l diffLine) place() int { return l.part }

func (l diffLine) draw(c page.Canvas, at render.Rect, y int) {
	pal, scr := c.Palette, c.Screen
	if l.blank {
		return
	}
	if l.title != "" {
		scr.DrawTruncated(at.X, y, at.W, l.title, pal.Violet, pal.Bg, 0)
		return
	}
	bg, fg, sign := pal.Bg, pal.TextDim, " "
	switch l.line.Kind {
	case "+":
		bg, fg, sign = render.BlendColor(pal.Bg, pal.Emerald, 18, pal.Bg), pal.Text, "+"
	case "-":
		bg, fg, sign = render.BlendColor(pal.Bg, pal.Rose, 22, pal.Bg), pal.Text, "−"
	}
	scr.FillRect(render.Rect{X: at.X, Y: y, W: at.W, H: 1}, ' ', fg, bg, 0)
	number := func(x, n int) {
		if n > 0 {
			text := strconv.Itoa(n)
			scr.DrawText(x+max(0, 4-len(text)), y, 5, text, pal.Muted, bg, 0)
		}
	}
	number(at.X, l.line.Old)
	number(at.X+5, l.line.New)
	scr.DrawText(at.X+10, y, 1, sign, fg, bg, 0)
	scr.DrawTruncated(at.X+12, y, at.W-12, strings.ReplaceAll(l.line.Text, "\t", "    "), fg, bg, 0)
}
