package view

import (
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/filelist"
	"ofam.dev/o-term/vt"
)

// showsFile is the component that draws one changed file, as every list of files does.
const showsFile = "file"

func (b *binder) dirtyOf(rec domain.Record) page.Dirty {
	src, ok := underlying(b.src).(page.DirtyFiles)
	if !ok {
		return page.Dirty{}
	}
	return src.Dirty(rec.Ref())
}

// dirtyCount is @dirty: how many files of the record are in no commit, or nothing.
func (b *binder) dirtyCount(rec domain.Record) string {
	if n := b.dirtyOf(rec).Count(); n > 0 {
		return strconv.Itoa(n)
	}
	return ""
}

// dirty lists those files, one group for each worktree.
func (b *binder) dirty(rec domain.Record) []group {
	var out []group
	for _, t := range b.dirtyOf(rec).Trees {
		g := group{vars: map[string]string{
			"branch": t.Branch, "total": strconv.Itoa(t.List.Count), "lines": t.List.LinesText(),
			"leftOut": strings.Join(t.List.LeftOut, " · "),
		}}
		for i := range t.List.Files {
			f := &t.List.Files[i]
			g.items = append(g.items, item{rec: rec, file: f, source: t.List.Source, vars: map[string]string{"path": f.Path, "source": t.List.Source.Name()}})
		}
		if len(g.items) > 0 {
			out = append(out, g)
		}
	}
	return out
}

// signRoom is the place of the sign before the names.
const signRoom = 2

func (r row) isFile() bool { return r.kind == showsFile }

func (r row) drawFile(f Frame, x, y, right int, bg vt.Color) {
	if r.file == nil {
		return
	}
	cols := filelist.Columns(x+signRoom, right-x-signRoom, false)
	filelist.Draw(filelist.Pen{Screen: f.Screen, Palette: f.Palette, BG: bg, Y: y, Selected: bg == f.Palette.FocusBg}, cols, *r.file, time.Now())
}

func (h header) empty() bool { return h.text == "" }

// section is what a page gets to know of it. first is its first spot.
func (h header) section(first int) Section {
	return Section{title: h.text, color: h.color, first: first}
}

// draw draws the title of a section and the line below it: the names of the columns when it
// lists files.
func (h header) draw(f Frame, y int) {
	a := f.Area
	f.Screen.DrawText(a.X, y, a.W, h.text, paint(f.Palette, h.color), f.Palette.Bg, vt.AttrBold)
	y++
	if h.files {
		cols := filelist.Columns(a.X+1+signRoom, a.W-1-signRoom, false)
		filelist.Heads(filelist.Pen{Screen: f.Screen, Palette: f.Palette, BG: f.Palette.Bg, Y: y}, cols)
		return
	}
	f.Screen.DrawHLine(a.X, y, a.W, f.Palette.Border, f.Palette.Bg)
}

// File is the changed file that the spot shows, and the list that it is in.
func (s Spot) File() (domain.ChangedFile, domain.FileSource, bool) {
	if s.file == nil {
		return domain.ChangedFile{}, domain.FileSource{}, false
	}
	return *s.file, s.source, true
}
