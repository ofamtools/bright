package fable

import (
	"fmt"
	"html"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/prototest"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

func TestWorkSets(t *testing.T) { prototest.Check(t, WorkSets()) }

// workComp builds the component whose title starts with prefix.
func workComp(t testing.TB, prefix string) proto.Component {
	t.Helper()
	for _, set := range WorkSets() {
		for _, build := range set.New {
			if c := build(); strings.HasPrefix(c.Title(), prefix) {
				return c
			}
		}
	}
	t.Fatalf("no work page titled %q", prefix)
	return nil
}

var workStart = time.Date(2026, 12, 25, 21, 40, 0, 0, time.UTC)

// workPress sends keys; "tN" runs N ticks of 100ms and "text:words" types a string.
func workPress(c proto.Component, now *time.Time, keys ...string) {
	for _, tok := range keys {
		var n int
		if _, err := fmt.Sscanf(tok, "t%d", &n); err == nil && len(tok) > 1 {
			for range n {
				*now = now.Add(100 * time.Millisecond)
				c.Tick(*now)
			}
			continue
		}
		raw, ok := showRaw[tok]
		if rest, isText := strings.CutPrefix(tok, "text:"); isText {
			raw, ok = strings.ReplaceAll(rest, "_", " "), true
		}
		if !ok {
			raw = tok
		}
		for _, k := range keymap.DecodeKeys([]byte(raw)) {
			c.Handle(k)
		}
	}
}

func workScreen(c proto.Component, w, h int) *render.Screen {
	s := render.NewScreen(w, h)
	s.BeginFrame(vt.ColorDefault)
	c.Draw(s, render.Rect{W: w, H: h}, render.DefaultPalette(), true)
	return s
}

func workText(c proto.Component, w, h int) string {
	s := workScreen(c, w, h)
	var b strings.Builder
	for y := range h {
		for x := range w {
			if cell := s.CellAt(x, y); cell.Width != 0 {
				if cell.Rune == 0 {
					b.WriteRune(' ')
				} else {
					b.WriteRune(cell.Rune)
				}
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func wantText(t *testing.T, c proto.Component, w, h int, want ...string) {
	t.Helper()
	text := workText(c, w, h)
	for _, s := range want {
		if !strings.Contains(text, s) {
			t.Fatalf("%s at %dx%d lacks %q:\n%s", c.Title(), w, h, s, text)
		}
	}
}

// Every page draws, with its focus visible, from 80 to 190 columns and 24 to 50 rows,
// in its first state and after a walk through its keys.
func TestWorkPagesDrawAtEverySize(t *testing.T) {
	walk := []string{"j", "enter", "j", "enter", "f", "j", "enter", "space", "esc", "esc", "t", "x", "esc", "l", "/", "text:a", "enter", "b"}
	pal := render.DefaultPalette()
	for _, set := range WorkSets() {
		for _, build := range set.New {
			for _, sz := range [][2]int{{80, 24}, {100, 32}, {132, 40}, {180, 46}, {190, 50}, {80, 50}, {190, 24}} {
				c := build()
				now := workStart
				for i := -1; i < len(walk); i++ {
					if i >= 0 {
						workPress(c, &now, walk[i], "t2")
					}
					s := workScreen(c, sz[0], sz[1])
					focus, ink := false, 0
					for y := range sz[1] {
						for x := range sz[0] {
							cell := s.CellAt(x, y)
							focus = focus || cell.FG == pal.Focus || cell.BG == pal.FocusBg || cell.BG == pal.Focus
							if cell.Rune != 0 && cell.Rune != ' ' {
								ink++
							}
						}
					}
					_, _, cursor := s.Cursor()
					if !focus && !cursor {
						t.Fatalf("%s at %dx%d after %v: nothing shows where the focus is\n%s", c.Title(), sz[0], sz[1], walk[:i+1], workText(c, sz[0], sz[1]))
					}
					if ink < 100 {
						t.Fatalf("%s at %dx%d after %v: the page is nearly empty", c.Title(), sz[0], sz[1], walk[:i+1])
					}
				}
			}
		}
	}
}

// Every hint a page shows is a key it takes, in its first state and a few later ones.
func TestWorkHintsWork(t *testing.T) {
	states := [][]string{{}, {"enter"}, {"enter", "enter"}, {"f"}, {"f", "enter"}, {"/"}, {"t"}, {"j", "j", "enter", "b"}}
	for _, set := range WorkSets() {
		for i := range set.New {
			for _, state := range states {
				now := workStart
				base := set.New[i]()
				workPress(base, &now, state...)
				for _, h := range base.Hints() {
					for _, alt := range strings.Split(strings.ReplaceAll(h.Key, " ", ""), "/") {
						if alt == "" {
							alt = "/"
						}
						if alt == "type" {
							alt = "a"
						}
						if alt == "gg" {
							alt = "g"
						}
						c := set.New[i]()
						workPress(c, &now, state...)
						raw, ok := showRaw[alt]
						if !ok {
							raw = alt
						}
						if !c.Handle(keymap.DecodeKeys([]byte(raw))[0]) {
							t.Errorf("%s after %v: hint %q (%s) is not taken", base.Title(), state, h.Key, h.Label)
						}
					}
				}
			}
		}
	}
}

func TestWorktreeDoneAndMergedAreSeparate(t *testing.T) {
	now := workStart
	c := workComp(t, "1 ·")
	wantText(t, c, 140, 30, "WORKTREE", "REPO", "TASK", "LANES", "DONE", "MERGED", "NO TASK", "proto/work-pages")
	workPress(c, &now, "space")
	wantText(t, c, 140, 30, "proto/work-pages: work marked done", "◇ waiting")
	workPress(c, &now, "m")
	wantText(t, c, 140, 30, "marked merged into main")
	workPress(c, &now, "x")
	wantText(t, c, 140, 30, "Removed ~/proj/bright/gemini-neon-work-pages", "· removed")
	// The drawer, then the page, then a linked record and back.
	workPress(c, &now, "j", "enter")
	wantText(t, c, 140, 30, "FOR", "STATE", "NEXT", "Merge into main")
	workPress(c, &now, "enter")
	wantText(t, c, 140, 30, "Worktrees › feat/store-worktree-nouns", "LINKED", "HISTORY")
	workPress(c, &now, "enter")
	wantText(t, c, 140, 30, "TASK", "Repo and Worktree nouns in the store", "The plain record page")
	workPress(c, &now, "esc", "n")
	wantText(t, c, 140, 30, "Merged feat/store-worktree-nouns into main", "◆ MERGED")
}

func TestWorktreeResetKeepsACopy(t *testing.T) {
	now := workStart
	c := workComp(t, "1 ·")
	workPress(c, &now, "G", "k", "k", "k", "k", "o", "G", "k", "k", "k")
	wantText(t, c, 150, 40, "spike/dag-node", "internal/render/dag.go")
	workPress(c, &now, "enter")
	wantText(t, c, 150, 40, "Reset internal/render/dag.go?", "136 lines of uncommitted changes will be lost", "A copy is kept at", "Note (optional)")
	workPress(c, &now, "text:wrong_approach", "enter")
	wantText(t, c, 150, 40, "Reset a changed file", "✎ wrong approach", "CHANGED 2")
}

func TestBindingsResolveKeyByKey(t *testing.T) {
	now := workStart
	c := workComp(t, "4 ·")
	text := workText(c, 150, 40)
	wantText(t, c, 150, 40, "THIS NOUN", "THIS PAGE", "GLOBAL", "noun → page → global", "shadowed by this noun", "shadowed by this page", "conflict", "never reached: d runs first", "off while not merged")
	iNoun, iPage, iGlobal := strings.Index(text, "THIS NOUN"), strings.Index(text, "THIS PAGE"), strings.Index(text, "GLOBAL")
	if !(iNoun >= 0 && iNoun < iPage && iPage < iGlobal) {
		t.Fatalf("bindings levels must appear in order THIS NOUN -> THIS PAGE -> GLOBAL (indices %d, %d, %d):\n%s", iNoun, iPage, iGlobal, text)
	}
	workPress(c, &now, "t", "x")
	wantText(t, c, 150, 40, "TRYING")
	if strings.Contains(workText(c, 150, 40), "Runs record.archive") {
		t.Fatal("the trace must come step by step, not all at once")
	}
	workPress(c, &now, "t40")
	wantText(t, c, 150, 40, "off while not merged", "archive the record: exact match, runs", "Runs record.archive")
	workPress(c, &now, "g", "t40")
	wantText(t, c, 150, 40, "wait for the next key", "Pending g")
	workPress(c, &now, "4", "t40")
	wantText(t, c, 150, 40, "pending g", "Runs ui.page.goto: go to Tasks, from global.")
}

func TestReviewStepsTickInTheSandbox(t *testing.T) {
	now := workStart
	c := workComp(t, "5 ·")
	wantText(t, c, 150, 40, "v0.3.74", "Task Drawer opens over the list", "unseen", "left to test")
	workPress(c, &now, "enter")
	wantText(t, c, 150, 40, "CHANGED", "GET THERE", "LOOK FOR", "STEPS 0/5", "EXPECT", "LINKED", "SANDBOX", "TO TEST")
	workPress(c, &now, "tab", "j", "enter")
	wantText(t, c, 150, 40, "KEYS GO HERE", "STEPS 2/5", "The drawer is open over the list")
	workPress(c, &now, "R")
	wantText(t, c, 150, 40, "STEPS 0/5")
	workPress(c, &now, "j", "enter", "+", "-", "esc")
	wantText(t, c, 150, 40, "STEPS 5/5", "Every step is ticked")
	workPress(c, &now, "b", "text:drawer_flickers", "enter")
	wantText(t, c, 150, 40, "BROKEN", "Fix: drawer flickers", "task made from your note")
	workPress(c, &now, "esc")
	wantText(t, c, 150, 40, "broken")
}

func TestFeaturesHaveParents(t *testing.T) {
	now := workStart
	c := workComp(t, "6 ·")
	wantText(t, c, 120, 34, "Task page", "Task row", "Bindings", "Styling", "Queueing", "Relations", "TASKS", "REVIEWS", "WORKTREES")
	workPress(c, &now, "h")
	if strings.Contains(workText(c, 120, 34), "Queueing") {
		t.Fatal("h must fold the parent")
	}
	workPress(c, &now, "l", "j", "a", "text:Hover", "enter")
	wantText(t, c, 120, 34, "Added Task page › Task row › Hover")
}

func TestHistoryNotesUndoAndRestore(t *testing.T) {
	now := workStart
	c := workComp(t, "7 ·")
	wantText(t, c, 160, 40, "TIME", "WHO", "ACTION", "WHAT", "NOTE", "Today · Fri 25 Dec", "Yesterday", "Reset a changed file", "copy kept")
	workPress(c, &now, "j", "enter")
	wantText(t, c, 160, 40, "KEPT", "6.8 KB · 212 lines of changes", "BEFORE", "AFTER", "r restore the kept copy")
	workPress(c, &now, "r")
	wantText(t, c, 160, 40, "Restored the kept copy", "(restored)")
	workPress(c, &now, "esc", "/", "text:squash", "enter")
	wantText(t, c, 160, 40, "Merged into main", "Squash")
	workPress(c, &now, "n", "text:_Checked.", "enter")
	wantText(t, c, 160, 40, "Note saved", "CI green on d999d94. Checked.")
	workPress(c, &now, "u", "esc")
	wantText(t, c, 160, 40, "Merged into main (undone)", "Undid: Merged into main")
	workPress(c, &now, "D")
	wantText(t, c, 160, 40, "hidden: Can be undone", "Deleted a lane")
}

func TestOneFilterForEveryList(t *testing.T) {
	now := workStart
	c := workComp(t, "8 ·")
	wantText(t, c, 160, 40, "470 of 470 shown", "Nothing is hidden")
	workPress(c, &now, "f")
	wantText(t, c, 160, 40, "FILTER BY", "Kind", "State", "[x] Code files", "357", "Checked means shown")
	workPress(c, &now, "enter", "space")
	wantText(t, c, 160, 40, "[ ] Code files", "113 of 470 shown", "hidden: Code files 357")
	workPress(c, &now, "s")
	wantText(t, c, 160, 40, "Saved as a view: Without Code files", "SAVED VIEWS")
	workPress(c, &now, "h", "j", "enter")
	wantText(t, c, 160, 40, "No state", "reset", "committed")
	workPress(c, &now, "j", "j", "j", "j", "o")
	wantText(t, c, 160, 40, "1 of 470 shown")
	workPress(c, &now, "esc", "esc", "F")
	wantText(t, c, 160, 40, "470 of 470 shown")
	// The same picker on the other lists.
	for _, title := range []string{"1 ·", "7 ·"} {
		c := workComp(t, title)
		workPress(c, &now, "f")
		wantText(t, c, 160, 40, "FILTER BY", "Project", "Checked means shown")
	}
}

// TestWorkShow prints a page as text, or saves it as HTML with its colours:
//
//	WORK_SHOW="4 · 100x32 t x t20" go test -run TestWorkShow -v
//	WORK_SHOT=/tmp/out WORK_SHOW="..." writes /tmp/out/<WORK_NAME>.html too
func TestWorkShow(t *testing.T) {
	spec := strings.Fields(os.Getenv("WORK_SHOW"))
	if len(spec) < 3 {
		t.Skip("set WORK_SHOW")
	}
	c := workComp(t, spec[0]+" "+spec[1])
	var w, h int
	fmt.Sscanf(spec[2], "%dx%d", &w, &h)
	now := workStart
	workPress(c, &now, spec[3:]...)
	fmt.Println(workText(c, w, h))
	var hs []string
	for _, hint := range c.Hints() {
		hs = append(hs, hint.Key+" "+hint.Label)
	}
	fmt.Println("hints:", strings.Join(hs, " · "))
	if dir := os.Getenv("WORK_SHOT"); dir != "" {
		path := filepath.Join(dir, os.Getenv("WORK_NAME")+".html")
		if err := os.WriteFile(path, []byte(workHTML(c, w, h, hs)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// workHTML is the page as a web page: one span per run of cells with the same colours.
func workHTML(c proto.Component, w, h int, hs []string) string {
	pal := render.DefaultPalette()
	s := workScreen(c, w, h)
	css := func(col, def vt.Color) string {
		if col.IsDefault() {
			col = def
		}
		r, g, b := col.Components()
		return fmt.Sprintf("#%02x%02x%02x", r, g, b)
	}
	var b strings.Builder
	fmt.Fprintf(&b, `<!DOCTYPE html><meta charset="utf-8"><style>
body{margin:0;background:%s;color:%s;font:14px/19px Menlo,monospace;padding:14px 18px}
.t{color:%s;margin-bottom:8px}.f{white-space:pre;width:%dch;border:1px solid %s;padding:6px 8px}
.r{height:19px;overflow:hidden}.h{color:%s;margin-top:8px;white-space:pre-wrap;width:%dch}
span{display:inline-block;height:19px}</style>`, css(pal.Bg, pal.Bg), css(pal.Text, pal.Text), css(pal.TextDim, pal.TextDim), w, css(pal.Border, pal.Border), css(pal.Muted, pal.Muted), w)
	fmt.Fprintf(&b, `<div class="t">%s · %dx%d · %s</div><div class="f">`, html.EscapeString(c.Title()), w, h, html.EscapeString(c.Blurb()))
	for y := range h {
		b.WriteString(`<div class="r">`)
		for x := 0; x < w; {
			cell := s.CellAt(x, y)
			run := ""
			end := x
			for ; end < w; end++ {
				n := s.CellAt(end, y)
				if n.FG != cell.FG || n.BG != cell.BG || n.Attrs != cell.Attrs {
					break
				}
				if n.Width == 0 {
					continue
				}
				if n.Rune == 0 {
					run += " "
				} else {
					run += string(n.Rune)
				}
			}
			style := fmt.Sprintf("color:%s;background:%s;width:%dch", css(cell.FG, pal.Text), css(cell.BG, pal.Bg), end-x)
			if cell.Attrs&vt.AttrBold != 0 {
				style += ";font-weight:bold"
			}
			if cell.Attrs&vt.AttrItalic != 0 {
				style += ";font-style:italic"
			}
			if cell.Attrs&vt.AttrUnderline != 0 {
				style += ";text-decoration:underline"
			}
			fmt.Fprintf(&b, `<span style="%s">%s</span>`, style, html.EscapeString(run))
			x = end
		}
		b.WriteString("</div>")
	}
	fmt.Fprintf(&b, `</div><div class="h">%s</div>`, html.EscapeString(strings.Join(hs, "  ·  ")))
	return b.String()
}
