package hyper

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/prototest"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

func TestSet(t *testing.T) { prototest.Check(t, []proto.Set{Set()}) }

func TestSetHasEveryKind(t *testing.T) {
	have := map[proto.Kind]bool{}
	for _, build := range Set().New {
		have[build().Kind()] = true
	}
	for _, k := range proto.Kinds() {
		if !have[k] {
			t.Errorf("no %s component", k)
		}
	}
}

var rawKeys = map[string]string{
	"up": "\x1b[A", "down": "\x1b[B", "right": "\x1b[C", "left": "\x1b[D", "home": "\x1b[H", "end": "\x1b[F",
	"pgup": "\x1b[5~", "pgdn": "\x1b[6~", "enter": "\r", "esc": "\x1b", "tab": "\t", "backtab": "\x1b[Z",
	"space": " ", "backspace": "\x7f",
}

// drive builds the component of a kind and sends it keys. A token tN lets N
// ticks of 100ms pass, and text:words types the words with _ for a space.
func drive(kind proto.Kind, tokens ...string) proto.Component {
	for _, build := range Set().New {
		c := build()
		if c.Kind() != kind {
			continue
		}
		sendKeys(c, tokens...)
		return c
	}
	return nil
}

func sendKeys(c proto.Component, tokens ...string) {
	now := time.Date(2026, 1, 2, 15, 4, 5, 0, time.UTC)
	c.Tick(now)
	for _, tok := range tokens {
		if n, err := strconv.Atoi(strings.TrimPrefix(tok, "t")); err == nil && strings.HasPrefix(tok, "t") && len(tok) > 1 {
			for range n {
				now = now.Add(100 * time.Millisecond)
				c.Tick(now)
			}
			continue
		}
		raw, ok := rawKeys[tok]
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

func text(c proto.Component, w, h int) string {
	s := render.NewScreen(w, h)
	s.BeginFrame(vt.ColorDefault)
	c.Draw(s, render.Rect{W: w, H: h}, render.DefaultPalette(), true)
	var b strings.Builder
	for y := range h {
		for x := range w {
			cell := s.CellAt(x, y)
			switch {
			case cell.Width == 0:
			case cell.Rune == 0:
				b.WriteRune(' ')
			default:
				b.WriteRune(cell.Rune)
			}
		}
		b.WriteString("\n")
	}
	return b.String()
}

// TestShow prints a component as text, to look at it:
//
//	HYPER_SHOW="page 80x24 enter j t30" go test -run TestShow -v ./internal/proto/fable/hyper
func TestShow(t *testing.T) {
	spec := strings.Fields(os.Getenv("HYPER_SHOW"))
	if len(spec) < 2 {
		t.Skip("set HYPER_SHOW")
	}
	var w, h int
	fmt.Sscanf(spec[1], "%dx%d", &w, &h)
	c := drive(proto.Kind(spec[0]), spec[2:]...)
	if c == nil {
		t.Fatalf("no component of kind %q", spec[0])
	}
	fmt.Print(text(c, w, h))
	for _, hint := range c.Hints() {
		fmt.Print(hint.Key, " ", hint.Label, " · ")
	}
	fmt.Println()
}

// marked returns the row that holds the cursor mark and the given text.
func marked(out, with string) string {
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, "▸") && strings.Contains(l, with) {
			return l
		}
	}
	return ""
}

// TestSelectionAndFocusHoldTheirPlace walks the places where a cursor is most
// easily lost: a new order, a closed row, lines that arrive, a column left and
// entered again, an overlay that closes.
func TestSelectionAndFocusHoldTheirPlace(t *testing.T) {
	list := func(keys ...string) string { return text(drive(proto.KindList, keys...), 80, 24) }
	if marked(list("j", "j"), "#321") == "" || marked(list("j", "j", "s"), "#321") == "" {
		t.Error("list: a new order moved the selection off #321")
	}
	closed := list("j", "j", "x", "y")
	if marked(closed, "#321") != "" || marked(closed, "#319") == "" {
		t.Errorf("list: after closing #321 the cursor should be on the next row, #319:\n%s", closed)
	}
	if marked(list("j", "j", "x", "y", "u"), "#321") == "" {
		t.Error("list: u did not bring #321 back under the cursor")
	}

	log := func(keys ...string) string { return text(drive(proto.KindFeedback, keys...), 80, 24) }
	before, after := marked(log("k"), "15:"), marked(log("k", "t60"), "15:")
	if before == "" || before != after {
		t.Errorf("log: lines that arrived moved the selected line:\n%q\n%q", before, after)
	}
	if out := log("k", "t60"); !strings.Contains(out, "PAUSED") || strings.Contains(out, "PAUSED  0 new") {
		t.Errorf("log: scrolling back should pause and count what arrives:\n%s", out)
	}
	if out := log("k", "t60", "space"); !strings.Contains(out, "FOLLOWING") {
		t.Error("log: space did not take up following again")
	}

	tree := text(drive(proto.KindRecord, "j", "l", "j", "j", "t5", "h", "j", "k", "l", "t5"), 80, 24)
	if marked(tree, "lane/T-212-3") == "" {
		t.Errorf("record: the Lanes column forgot its row:\n%s", tree)
	}

	over := drive(proto.KindOverlay, "j", "enter", "text:fable", "esc")
	if out := text(over, 80, 24); marked(out, "Agent") == "" || !strings.Contains(out, "Agent is still none") {
		t.Errorf("overlay: esc should keep the value and give the keys back to the slot:\n%s", out)
	}

	form := text(drive(proto.KindForm, "]", "]", "]", "j", "enter", "text:release", "enter"), 80, 24)
	if !strings.Contains(form, "Delete release-0.4?") {
		t.Errorf("form: enter without the full name must not delete:\n%s", form)
	}
}
