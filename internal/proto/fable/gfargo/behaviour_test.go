package gfargo

import (
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
)

// after sends keys to a fresh component, drawing after each one as the program does.
func after(kind proto.Kind, w, h int, tokens ...string) proto.Component {
	c := build(kind)
	now := time.Date(2026, 1, 2, 15, 4, 5, 0, time.UTC)
	c.Tick(now)
	text(c, w, h)
	for _, tok := range tokens {
		press(c, &now, tok)
		text(c, w, h)
	}
	return c
}

func escHints(c proto.Component) int {
	n := 0
	for _, h := range c.Hints() {
		if slices.Contains(strings.Split(h.Key, "/"), "esc") {
			n++
		}
	}
	return n
}

func TestEscTakesOffOneNamedLayerAtATime(t *testing.T) {
	c := after(proto.KindList, 80, 24, "/", "text:in_progress", "enter", "space", "enter", "d", "?")
	if out := text(c, 80, 24); !strings.Contains(out, "[y/N]") || strings.Contains(out, "Keys ") {
		t.Errorf("? must not open over the archive question:\n%s", out)
	}
	for layer := range 4 {
		if n := escHints(c); n != 1 {
			t.Errorf("layer %d shows %d esc hints, want 1:\n%s", layer, n, text(c, 80, 24))
		}
		if !c.Handle(keymap.DecodeKeys([]byte("\x1b"))[0]) {
			t.Fatalf("esc left with layer %d still there", layer)
		}
	}
	if c.Handle(keymap.DecodeKeys([]byte("\x1b"))[0]) {
		t.Error("esc with nothing left to take off must leave")
	}
	if fleet := after(proto.KindPage, 80, 24, "enter", "r"); escHints(fleet) != 1 {
		t.Errorf("fleet: a refresh inside an agent shows %d esc hints, want 1", escHints(fleet))
	}
}

func TestFilterMatchesTheWordsShown(t *testing.T) {
	// text: types a space for each _.
	for _, query := range []string{"in_progress", "nobody"} {
		if out := text(after(proto.KindList, 120, 24, "/", "text:"+query), 120, 24); strings.Contains(out, "No task matches") {
			t.Errorf("filter %q found nothing:\n%s", query, out)
		}
	}
}

func TestDocsWithOneTitleStayApart(t *testing.T) {
	clearField := []string{"ctrl+u", "ctrl+k"}
	keys := append([]string{"e"}, append(clearField, "text:twin", "enter", "j", "j", "e")...)
	keys = append(keys, append(clearField, "text:twin", "enter", "e")...)
	keys = append(keys, append(clearField, "text:third", "enter")...)
	out := text(after(proto.KindOverlay, 80, 24, keys...), 80, 24)
	twin, third := strings.Index(out, "twin"), strings.Index(out, "third")
	if twin < 0 || third < twin {
		t.Errorf("the second twin was renamed, so the first one must keep its title:\n%s", out)
	}

	keys = append([]string{"e"}, append(clearField, "text::", "enter", "D", "enter")...)
	if out := text(after(proto.KindOverlay, 80, 24, keys...), 80, 24); !strings.Contains(out, "nothing was deleted") {
		t.Errorf("enter on an empty field deleted a doc:\n%s", out)
	}
}

func TestPaletteSaysThatItIsEmpty(t *testing.T) {
	var keys []string
	for range 20 {
		keys = append(keys, "a", "y")
	}
	c := after(proto.KindOverlay, 80, 24, append(keys, ":", "text:zzz")...)
	if out := text(c, 80, 24); !strings.Contains(out, "No command matches") || !strings.Contains(out, "widen the search") {
		t.Errorf("one command left: the empty state is cut:\n%s", out)
	}
}

func TestDiffScrollsBackAtOnce(t *testing.T) {
	for _, keys := range [][]string{{"3", "n", "n"}, {"3", "n", "n", "j", "j", "j"}} {
		before := text(after(proto.KindRecord, 50, 16, keys...), 50, 16)
		if !strings.Contains(before, "hunk 3/3") {
			t.Errorf("after %v the hunk should be the third:\n%s", keys, before)
		}
		if up := text(after(proto.KindRecord, 50, 16, append(keys, "k")...), 50, 16); firstRow(up) == firstRow(before) {
			t.Errorf("after %v the first k moved nothing:\n%s", keys, up)
		}
	}
}

// firstRow is the first diff row on the screen.
func firstRow(out string) string { return strings.Split(out, "\n")[4] }

func TestHelpScrollsBackAtOnceAfterItGrew(t *testing.T) {
	c := after(proto.KindList, 50, 14, "?", "j", "j", "j", "j", "j", "j", "j", "j", "j", "j", "j", "j", "j", "j", "j", "j", "j", "j", "j", "j")
	before := text(c, 50, 20)
	now := time.Now()
	press(c, &now, "k")
	if text(c, 50, 20) == before {
		t.Errorf("the first k moved nothing:\n%s", before)
	}
}

func TestOutputScrollsBackAtOnceAfterItGrew(t *testing.T) {
	c := after(proto.KindFeedback, 80, 12, "t200", "k")
	before := text(c, 80, 22)
	now := time.Now()
	press(c, &now, "k")
	if text(c, 80, 22) == before {
		t.Errorf("the first k moved nothing:\n%s", before)
	}
}

func TestTimeOfARun(t *testing.T) {
	// Down to the trigger, "at a time", and into the field that then shows.
	at := func(typed string, more ...string) string {
		keys := append([]string{"tab", "tab", "right", "tab", "text:" + typed, "tab"}, more...)
		return text(after(proto.KindForm, 80, 24, keys...), 80, 24)
	}
	for typed, ok := range map[string]bool{"02:00": true, "23:59": true, "+2:+5": false, "-0:-0": false, "24:00": false, "12:60": false, "2:000": false, "": false} {
		if got := !strings.Contains(at(typed), "use 24h time"); got != ok {
			t.Errorf("time %q accepted = %v, want %v", typed, got, ok)
		}
	}
	if out := at("02:00", "backtab", "backtab", "left"); strings.Contains(out, "changed, not started") {
		t.Errorf("back on now, the hidden time still counts as a change:\n%s", out)
	}
}
