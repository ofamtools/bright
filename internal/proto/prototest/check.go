// Package prototest is the conformance test for prototype template sets.
package prototest

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

const (
	marginX    = 3
	marginY    = 2
	streamLen  = 300
	escPresses = 5
)

type size struct{ w, h int }

var (
	sizes    = []size{{120, 36}, {80, 24}, {50, 16}, {20, 6}}
	full     = sizes[0]
	start    = time.Date(2026, 1, 2, 15, 4, 5, 0, time.UTC)
	sentinel = vt.Cell{Rune: '\uE123', FG: vt.RGB(1, 2, 3), BG: vt.RGB(3, 2, 1), Width: 1}
)

// Check reports every contract violation in sets. An empty slice passes.
func Check(t testing.TB, sets []proto.Set) {
	t.Helper()
	for _, p := range problems(sets) {
		t.Error(p)
	}
}

// CheckComplete is Check plus: every design skill is present, each with all six kinds.
func CheckComplete(t testing.TB, sets []proto.Set) {
	t.Helper()
	Check(t, sets)
	for _, p := range missing(sets) {
		t.Error(p)
	}
}

func missing(sets []proto.Set) []string {
	var out []string
	for _, skill := range proto.Skills() {
		i := slices.IndexFunc(sets, func(s proto.Set) bool { return s.SkillID == skill.ID })
		if i < 0 {
			out = append(out, fmt.Sprintf("skill %s has no set", skill.ID))
			continue
		}
		have := map[proto.Kind]bool{}
		for _, build := range sets[i].New {
			if build == nil {
				continue
			}
			if c := build(); c != nil {
				have[c.Kind()] = true
			}
		}
		for _, k := range proto.Kinds() {
			if !have[k] {
				out = append(out, fmt.Sprintf("skill %s has no %s component", skill.ID, k))
			}
		}
	}
	return out
}

func problems(sets []proto.Set) []string {
	var out []string
	seen := map[string]bool{}
	for i, s := range sets {
		name := fmt.Sprintf("set %d (%s/%s)", i, s.ModelID, s.SkillID)
		owner := slices.Contains(proto.Models(), proto.Model{ID: s.ModelID, Label: s.ModelLabel}) ||
			slices.ContainsFunc(proto.Sections(), func(c proto.Section) bool { return c.ID == s.ModelID && c.Label == s.ModelLabel })
		if !owner {
			out = append(out, fmt.Sprintf("%s: unknown model %q %q; use an entry of proto.Models or proto.Sections", name, s.ModelID, s.ModelLabel))
		}
		_, tabs := proto.Tabs(s.ModelID)
		if !slices.ContainsFunc(tabs, func(k proto.Skill) bool { return k.ID == s.SkillID }) {
			out = append(out, fmt.Sprintf("%s: unknown skill id %q", name, s.SkillID))
		}
		if seen[s.ModelID+"/"+s.SkillID] {
			out = append(out, name+": duplicate set for this model and skill")
		}
		seen[s.ModelID+"/"+s.SkillID] = true
		if blank(s.SkillLabel) || blank(s.Title) || blank(s.Thesis) {
			out = append(out, name+": SkillLabel, Title and Thesis must not be empty")
		}
		if len(s.New) == 0 {
			out = append(out, name+": no components")
		}
		for j, build := range s.New {
			for _, p := range componentProblems(build) {
				out = append(out, fmt.Sprintf("%s component %d: %s", name, j, p))
			}
		}
	}
	return out
}

func blank(s string) bool { return strings.TrimSpace(s) == "" }

func componentProblems(build func() proto.Component) []string {
	if build == nil {
		return []string{"nil constructor"}
	}
	var out []string
	cv := canvases{}
	label := ""
	run := func(what string, check func() string) {
		defer func() {
			if p := recover(); p != nil {
				out = append(out, fmt.Sprintf("%s%s: panic: %v", label, what, p))
			}
		}()
		if msg := check(); msg != "" {
			out = append(out, label+msg)
		}
	}
	run("constructor", func() string {
		c := build()
		if c == nil {
			return "constructor returned nil"
		}
		label = fmt.Sprintf("%q: ", c.Title())
		return ""
	})
	if len(out) > 0 {
		return out
	}
	run("description", func() string { return describeProblem(build()) })
	run("first draw", func() string { return cv.drawProblem(build) })
	run("fresh state", func() string { return cv.freshProblem(build) })
	run("live", func() string { return cv.liveProblem(build()) })
	run("hints", func() string { return cv.hintProblem(build) })
	run("tick", func() string { return cv.tickProblem(build()) })
	for i, sz := range sizes {
		run(fmt.Sprintf("key stream at %dx%d", sz.w, sz.h), func() string { return cv.streamProblem(build(), sz, int64(i+1), streamLen) })
	}
	for n := range 20 {
		run("esc", func() string { return cv.streamProblem(build(), sizes[1], int64(100+n), n) })
	}
	return out
}

func describeProblem(c proto.Component) string {
	if blank(c.Title()) || blank(c.Blurb()) {
		return "Title and Blurb must not be empty"
	}
	if !slices.Contains(proto.Kinds(), c.Kind()) {
		return fmt.Sprintf("unknown kind %q", c.Kind())
	}
	if len(c.Hints()) == 0 {
		return "Hints must not be empty"
	}
	for _, h := range c.Hints() {
		if blank(h.Key) || blank(h.Label) {
			return "every Hint needs a Key and a Label"
		}
	}
	return ""
}

// frame is what one Draw left inside its rect.
type frame struct {
	cells  []vt.Cell
	cursor [2]int
	shown  bool
}

func (f frame) equal(o frame) bool {
	return f.shown == o.shown && f.cursor == o.cursor && slices.Equal(f.cells, o.cells)
}

func (f *frame) add(c vt.Cell) { f.cells = append(f.cells, c) }

func (f *frame) showCursor(x, y int) { f.shown, f.cursor = true, [2]int{x, y} }

func (f frame) empty() bool {
	return !slices.ContainsFunc(f.cells, func(c vt.Cell) bool { return c != sentinel && c.Rune != ' ' && c.Rune != 0 })
}

// canvases reuses one screen per size.
type canvases map[size]*render.Screen

// paint draws c at an offset inside a sentinel-filled screen and reports any write outside the rect.
func (cv canvases) paint(c proto.Component, sz size, live bool) (frame, string) {
	w, h := sz.w+2*marginX, sz.h+2*marginY
	s := cv[sz]
	if s == nil {
		s = render.NewScreen(w, h)
		cv[sz] = s
	}
	s.BeginFrame(vt.ColorDefault)
	s.FillRect(render.Rect{W: w, H: h}, sentinel.Rune, sentinel.FG, sentinel.BG, sentinel.Attrs)
	pal := render.DefaultPalette()
	c.Draw(s, render.Rect{X: marginX, Y: marginY, W: sz.w, H: sz.h}, pal, live)

	var f frame
	problem := ""
	for y := range h {
		for x := range w {
			cell := s.CellAt(x, y)
			inside := x >= marginX && x < marginX+sz.w && y >= marginY && y < marginY+sz.h
			where := func() string {
				return fmt.Sprintf("at %dx%d, column %d row %d of the rect", sz.w, sz.h, x-marginX, y-marginY)
			}
			switch {
			case !inside:
				if cell != sentinel && problem == "" {
					problem = fmt.Sprintf("Draw wrote %q outside its rect %s", cell.Rune, where())
				}
				continue
			case cell.Width == 2 && x == marginX+sz.w-1 && problem == "":
				problem = fmt.Sprintf("wide rune %q sticks out of the right edge %s", cell.Rune, where())
			case !live && problem == "" && cell != sentinel && (cell.FG == pal.Focus || cell.BG == pal.Focus || cell.BG == pal.FocusBg):
				problem = "Draw used Palette.Focus/FocusBg while not live " + where()
			}
			f.add(cell)
		}
	}
	x, y, shown := s.Cursor()
	if shown {
		f.showCursor(x-marginX, y-marginY)
		if problem == "" && !live {
			problem = "Draw showed the hardware cursor while not live"
		}
		if problem == "" && (x < marginX || x >= marginX+sz.w || y < marginY || y >= marginY+sz.h) {
			problem = fmt.Sprintf("Draw put the cursor outside its rect at %dx%d", sz.w, sz.h)
		}
	}
	return f, problem
}

func (cv canvases) drawProblem(build func() proto.Component) string {
	for _, sz := range sizes {
		for _, live := range []bool{false, true} {
			a, b := build(), build()
			first, problem := cv.paint(a, sz, live)
			if problem != "" {
				return problem
			}
			again, _ := cv.paint(a, sz, live)
			other, _ := cv.paint(b, sz, live)
			if !first.equal(again) || !first.equal(other) {
				return fmt.Sprintf("Draw is not deterministic at %dx%d: same state, different drawing", sz.w, sz.h)
			}
			if first.empty() {
				return fmt.Sprintf("Draw shows nothing at %dx%d", sz.w, sz.h)
			}
		}
	}
	return ""
}

func (cv canvases) freshProblem(build func() proto.Component) string {
	used := build()
	before, _ := cv.paint(used, full, true)
	rng := rand.New(rand.NewSource(7))
	for range 60 {
		used.Handle(randomKey(rng))
	}
	if after, _ := cv.paint(build(), full, true); !before.equal(after) {
		return "constructor does not return fresh state: keys sent to one instance changed another"
	}
	return ""
}

func (cv canvases) liveProblem(c proto.Component) string {
	on, _ := cv.paint(c, full, true)
	off, _ := cv.paint(c, full, false)
	if on.equal(off) {
		return "live and not live look the same"
	}
	return ""
}

func (cv canvases) hintProblem(build func() proto.Component) string {
	var tried []string
	for _, h := range build().Hints() {
		for _, seq := range hintKeys(h.Key) {
			tried = append(tried, h.Key)
			if cv.changes(build(), build(), seq) {
				return ""
			}
		}
	}
	return fmt.Sprintf("no advertised hint key changes the drawing (tried %q)", tried)
}

// changes compares a component that got the keys with a twin that did not, so
// an animation started by the key counts and one that runs anyway does not.
func (cv canvases) changes(pressed, twin proto.Component, seq []string) bool {
	cv.paint(pressed, full, true)
	cv.paint(twin, full, true)
	for _, name := range seq {
		pressed.Handle(key(name))
	}
	for i := range 21 {
		if i > 0 {
			now := start.Add(time.Duration(i) * 50 * time.Millisecond)
			pressed.Tick(now)
			twin.Tick(now)
		}
		a, _ := cv.paint(pressed, full, true)
		b, _ := cv.paint(twin, full, true)
		if !a.equal(b) {
			return true
		}
	}
	return false
}

func (cv canvases) tickProblem(c proto.Component) string {
	before, _ := cv.paint(c, full, true)
	for i := range 60 {
		redraw := c.Tick(start.Add(time.Duration(i) * 100 * time.Millisecond))
		after, _ := cv.paint(c, full, true)
		if !redraw && !before.equal(after) {
			return "Tick returned false but the drawing changed"
		}
		before = after
	}
	return ""
}

func (cv canvases) streamProblem(c proto.Component, sz size, seed int64, n int) string {
	rng := rand.New(rand.NewSource(seed))
	now := start
	var sent []string
	fail := func(what string) string {
		return fmt.Sprintf("%s (seed %d, last keys %q)", what, seed, sent[max(0, len(sent)-8):])
	}
	defer func() {
		if p := recover(); p != nil {
			panic(fail(fmt.Sprint(p)))
		}
	}()
	cv.paint(c, sz, true)
	for range n {
		k := randomKey(rng)
		sent = append(sent, k.Name)
		c.Handle(k)
		c.Hints()
		if rng.Intn(3) == 0 {
			now = now.Add(time.Duration(rng.Intn(400)) * time.Millisecond)
			c.Tick(now)
		}
		if _, problem := cv.paint(c, sz, rng.Intn(5) > 0); problem != "" {
			return fail(problem)
		}
	}
	for range escPresses {
		if !c.Handle(key("esc")) {
			return ""
		}
		if _, problem := cv.paint(c, sz, true); problem != "" {
			return fail(problem)
		}
	}
	return fail(fmt.Sprintf("esc is a trap: still consumed after %d presses", escPresses))
}
