package filelist

import (
	"fmt"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/render"
)

// DiffView shows what is different in one file, and how far it is scrolled.
type DiffView struct {
	diff        domain.FileDiff
	err         string
	lines       []diffLine
	top, height int
}

type diffLine struct {
	title string
	line  domain.DiffLine
	part  int
	blank bool
}

func (v *DiffView) Path() string          { return v.diff.Path }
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

func (v *DiffView) Scroll(by int)    { v.top = max(0, min(v.top+by, len(v.lines)-v.height)) }
func (v *DiffView) Settle(lines int) { v.height = max(1, lines-diffHead-diffFoot); v.Scroll(0) }

const diffHead, diffFoot = 2, 2

// Draw draws the diff of a file of the list. While another one is still being read it says so.
func (v *DiffView) Draw(c page.Canvas, at render.Rect, f domain.ChangedFile, since string) {
	statusMsg, footer := "", ""
	switch {
	case v.diff.Path != f.Path:
		statusMsg = "Reading the diff…"
	case v.err != "":
		statusMsg = "Could not read the diff: " + v.err
	case len(v.lines) == 0:
		statusMsg = v.diff.Note
	default:
		end, foot := min(len(v.lines), v.top+max(0, at.H-diffHead-diffFoot)), []string(nil)
		if n := len(v.lines) - end; n > 0 && end > 0 {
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
		footer = strings.Join(foot, " · ")
	}
	drawView(c.Screen, at, c.Palette, c.Palette.Bg, func(p declarative.Place) {
		for i, end := v.top, min(len(v.lines), v.top+p.Rect.H); i < end; i++ {
			v.lines[i].draw(p.Canvas, p.Rect, p.Rect.Y+(i-v.top))
		}
	}, text("part", "diff"), text("path", EndOf(f.Path, max(10, at.W-16))), text("added", signed("+", f.Added)),
		text("removed", signed("−", f.Removed)), text("since", since), text("statusMsg", statusMsg), text("footer", footer))
}

func (l diffLine) place() int { return l.part }

func (l diffLine) draw(c page.Canvas, at render.Rect, y int) {
	if l.blank {
		return
	}
	pal, row := c.Palette, render.Rect{X: at.X, Y: y, W: at.W, H: 1}
	if l.title != "" {
		drawView(c.Screen, row, pal, pal.Bg, nil, text("part", "diff_line"), flag("isTitle", true), text("title", l.title))
		return
	}
	bg, tone, sign := pal.Bg, "dim", " "
	switch l.line.Kind {
	case "+":
		bg, tone, sign = render.BlendColor(pal.Bg, pal.Emerald, 18, pal.Bg), "text", "+"
	case "-":
		bg, tone, sign = render.BlendColor(pal.Bg, pal.Rose, 22, pal.Bg), "text", "−"
	}
	num := func(n int) string { return map[bool]string{true: rightPad(strconv.Itoa(n), 4)}[n > 0] }
	drawView(c.Screen, row, pal, bg, nil, text("part", "diff_line"), text("oldNum", num(l.line.Old)), text("newNum", num(l.line.New)),
		toned("sign", sign, tone), toned("code", strings.ReplaceAll(l.line.Text, "\t", "    "), tone))
}
