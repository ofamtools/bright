package pageton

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

func TestSet(t *testing.T) {
	set := Set()
	prototest.Check(t, []proto.Set{set})
	for i, kind := range proto.Kinds() {
		if got := set.New[i]().Kind(); got != kind {
			t.Errorf("component %d is a %s, want the %s", i, got, kind)
		}
	}
}

var named = map[string]string{
	"up": "\x1b[A", "down": "\x1b[B", "right": "\x1b[C", "left": "\x1b[D", "enter": "\r", "esc": "\x1b",
	"tab": "\t", "backtab": "\x1b[Z", "space": " ", "backspace": "\x7f",
}

// driver feeds keys and fake time to one component and reads its screen.
type driver struct {
	c   proto.Component
	now time.Time
}

func drive(build func() proto.Component) *driver {
	return &driver{c: build(), now: time.Date(2026, 1, 2, 15, 4, 5, 0, time.UTC)}
}

// do takes keys by name, "text:words" to type (with _ for a space), and tN for N ticks of 100ms.
func (d *driver) do(tokens ...string) *driver {
	for _, tok := range tokens {
		if n, err := strconv.Atoi(strings.TrimPrefix(tok, "t")); err == nil && len(tok) > 1 && tok[0] == 't' {
			for range n {
				d.now = d.now.Add(100 * time.Millisecond)
				d.c.Tick(d.now)
			}
			continue
		}
		raw, ok := named[tok]
		if rest, typed := strings.CutPrefix(tok, "text:"); typed {
			raw, ok = strings.ReplaceAll(rest, "_", " "), true
		}
		if rest, ctrl := strings.CutPrefix(tok, "ctrl+"); ctrl {
			raw, ok = string(rune(rest[0]-'a'+1)), true
		}
		if !ok {
			raw = tok
		}
		for _, k := range keymap.DecodeKeys([]byte(raw)) {
			d.c.Handle(k)
		}
	}
	return d
}

func (d *driver) screen(w, h int) string {
	s := render.NewScreen(w, h)
	s.BeginFrame(vt.ColorDefault)
	d.c.Draw(s, render.Rect{W: w, H: h}, render.DefaultPalette(), true)
	var b strings.Builder
	for y := range h {
		for x := range w {
			switch cell := s.CellAt(x, y); {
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

func (d *driver) want(t *testing.T, what string, has ...string) {
	t.Helper()
	got := d.screen(80, 24)
	for _, s := range has {
		if !strings.Contains(got, s) {
			t.Fatalf("%s: the screen does not show %q\n%s", what, s, got)
		}
	}
}

// The list is where state can go wrong: filter, sort, marks, delete and undo
// all work on the same rows.
func TestFilterSortDeleteUndo(t *testing.T) {
	d := drive(Set().New[1])
	d.want(t, "start", "row 1 of 12", "12 of 12 tasks")

	d.do("/", "text:bright", "enter", "text:in_prog")
	d.want(t, "two terms", "bright ×", "row 1 of 3", "3 of 12 tasks · 1 filter", "T-225")

	d.do("enter", "enter", "5", "5")
	d.want(t, "sorted", "2 filters · sorted by Prio ▼", "▼ Prio")
	if first := strings.Index(d.screen(80, 24), "T-219"); first > strings.Index(d.screen(80, 24), "T-212") {
		t.Fatalf("p1 rows must come before the p0 row when Prio is descending\n%s", d.screen(80, 24))
	}

	d.do("space", "space", "x")
	d.want(t, "confirm names its targets", "Delete 2 tasks?", "T-219", "T-225")
	d.do("j")
	d.want(t, "any key but y keeps the rows", "3 of 12 tasks")

	d.do("x", "y")
	d.want(t, "deleted", "1 of 10 tasks", "Deleted 2 tasks")
	d.do("x", "y")
	d.want(t, "filtered to nothing", "No task matches bright + in prog", "esc to clear")

	d.do("u", "esc")
	d.want(t, "one level of undo: only the last delete comes back", "row 1 of 10", "10 of 10 tasks", "T-212")
	if d.c.Handle(keymap.DecodeKeys([]byte("\x1b"))[0]) {
		t.Fatal("esc with no filter left must go back to the gallery")
	}
}

// TestShow prints screens for the eye:
//
//	PAGETON_SHOW="list 80x24 / text:bright enter t3" go test -run TestShow -v
func TestShow(t *testing.T) {
	spec := strings.Fields(os.Getenv("PAGETON_SHOW"))
	if len(spec) < 2 {
		t.Skip("set PAGETON_SHOW")
	}
	var w, h int
	fmt.Sscanf(spec[1], "%dx%d", &w, &h)
	for _, build := range Set().New {
		if kind := string(build().Kind()); kind != spec[0] && spec[0] != "all" {
			continue
		}
		d := drive(build).do(spec[2:]...)
		var hints []string
		for _, hint := range d.c.Hints() {
			hints = append(hints, hint.Key+" "+hint.Label)
		}
		fmt.Printf("── %s · %s · %dx%d\n%s── hints: %s\n", d.c.Kind(), d.c.Title(), w, h, d.screen(w, h), strings.Join(hints, " · "))
	}
}
