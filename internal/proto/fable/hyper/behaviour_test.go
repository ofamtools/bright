package hyper

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

func hinted(c proto.Component, key string) bool {
	for _, h := range c.Hints() {
		if h.Key == key {
			return true
		}
	}
	return false
}

func TestMonitorListMovesRowByRow(t *testing.T) {
	c := drive(proto.KindPage)
	first := marked(text(c, 80, 14), "")
	sendKeys(c, "j")
	second := marked(text(c, 80, 14), "")
	all := text(c, 80, 14)
	if i, j := strings.Index(all, first[4:14]), strings.Index(all, second[4:14]); i < 0 || strings.Count(all[i:j], "\n") != 1 {
		t.Errorf("j should go to the next line:\n%s", all)
	}
}

func TestPickerKeepsItsButtonInLowWindows(t *testing.T) {
	for h := 8; h <= 14; h++ {
		out := text(drive(proto.KindOverlay), 60, h)
		if !strings.Contains(out, "too small") && !strings.Contains(out, "[ Create the worktree ]") {
			t.Errorf("height %d: the button is covered:\n%s", h, out)
		}
	}
}

func TestLogCountsOnlyWhatArrivesWhilePaused(t *testing.T) {
	if out := text(drive(proto.KindFeedback, "r", "t80", "k"), 80, 24); !strings.Contains(out, "PAUSED  0 new") {
		t.Errorf("lines that arrived while following count as new:\n%s", out)
	}
	c := drive(proto.KindFeedback, "r")
	if !hinted(c, "c") {
		t.Error("a retry on its way can be cancelled")
	}
	sendKeys(c, "c")
	if hinted(c, "c") || hinted(c, "r") {
		t.Error("a cancelled retry offers c or r before the server answered")
	}
	narrow := drive(proto.KindFeedback, "v", "v", "/", "text:abcdefghijklmnopqrstuvwxyz")
	if s := screen(narrow, 34, 14); !s.shown {
		t.Error("the search field lost its cursor in a narrow window")
	}
}

func TestListSaysThatAllAreClosed(t *testing.T) {
	var keys []string
	for range 7 {
		keys = append(keys, "x", "y")
	}
	c := drive(proto.KindList, keys...)
	if out := text(c, 80, 24); !strings.Contains(out, "All pull requests are closed.") || strings.Contains(out, "esc drops") {
		t.Errorf("wrong empty state:\n%s", out)
	}
	if hinted(c, "esc") || !hinted(c, "u") {
		t.Errorf("wrong hints without pull requests: %v", c.Hints())
	}
}

func TestResultPanelFollowsItsCursor(t *testing.T) {
	// Change what the arrows change in every section, then walk the result.
	var keys []string
	for range 4 {
		for range 6 {
			keys = append(keys, "right", "j")
		}
		keys = append(keys, "]", "g")
	}
	// An empty name (ctrl+u) adds a problem at the very end.
	c := drive(proto.KindForm, append(keys, "enter", "\x15", "enter", "tab")...)
	for step := range 12 {
		if out := text(c, 60, 12); !strings.Contains(out, "┃ ▸") {
			t.Fatalf("after %d steps the cursor left the result panel:\n%s", step, out)
		}
		sendKeys(c, "j")
	}
	if out := text(c, 60, 12); !strings.Contains(out, "┃ ▸ ✗ Name") {
		t.Errorf("the last row should be the problem of the name:\n%s", out)
	}
}

func TestDrawingWideRemembersNothing(t *testing.T) {
	c := drive(proto.KindRecord)
	before := text(c, 60, 24)
	text(c, 120, 36)
	if got := text(c, 60, 24); got != before {
		t.Errorf("drawing wide changed the narrow drawing:\n%s\n%s", before, got)
	}
}

// Only the panel with the keys may show a mark in the focus colour.
func TestOneFocusedMark(t *testing.T) {
	for kind, keys := range map[proto.Kind][]string{proto.KindList: {"j"}, proto.KindForm: nil, proto.KindOverlay: {"enter"}, proto.KindFeedback: {"k", "e"}, proto.KindRecord: nil} {
		if n := screen(drive(kind, keys...), 120, 36).focused; n != 1 {
			t.Errorf("%s: %d marks in the focus colour, want 1", kind, n)
		}
	}
}

type seen struct {
	focused int
	shown   bool
}

func screen(c proto.Component, w, h int) seen {
	s := render.NewScreen(w, h)
	s.BeginFrame(vt.ColorDefault)
	pal := render.DefaultPalette()
	c.Draw(s, render.Rect{W: w, H: h}, pal, true)
	var out seen
	for y := range h {
		for x := range w {
			if cell := s.CellAt(x, y); cell.Rune == '▸' && cell.FG == pal.Focus {
				out.focused++
			}
		}
	}
	_, _, out.shown = s.Cursor()
	return out
}
