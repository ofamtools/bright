package gfargo

import (
	"fmt"
	"math/rand"
	"os"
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

var walk = strings.Fields("j k down up enter esc space tab backtab / : ? a d e m n r s u x y z D F G N 1 2 3 * left right backspace ctrl+s ctrl+r ctrl+p t7")

// TestEveryHintedKeyWorks walks each component through random keys and, on the
// way, presses every key the hint bar shows: each one must be taken.
func TestEveryHintedKeyWorks(t *testing.T) {
	for _, mk := range Set().New {
		for seed := range 4 {
			rng := rand.New(rand.NewSource(int64(seed)))
			var path []string
			for range 60 {
				path = append(path, walk[rng.Intn(len(walk))])
				c := mk()
				now := time.Date(2026, 1, 2, 15, 4, 5, 0, time.UTC)
				press(c, &now, path...)
				text(c, 80, 24)
				for _, hint := range c.Hints() {
					alts := strings.Split(hint.Key, "/")
					if hint.Key == "/" {
						alts = []string{"/"}
					}
					if hint.Key == "type" {
						alts = []string{"a"}
					}
					for _, alt := range alts {
						again := mk()
						now := time.Date(2026, 1, 2, 15, 4, 5, 0, time.UTC)
						press(again, &now, path...)
						text(again, 80, 24)
						seq := raw[alt]
						if rest, ctrl := strings.CutPrefix(alt, "ctrl+"); ctrl {
							seq = string(rune(rest[0] - 'a' + 1))
						} else if seq == "" {
							seq = alt
						}
						if !again.Handle(keymap.DecodeKeys([]byte(seq))[0]) {
							t.Fatalf("%s: hint %q (%s) is shown but key %q is not taken, after %v", c.Title(), hint.Key, hint.Label, alt, path)
						}
					}
				}
			}
		}
	}
}

var raw = map[string]string{
	"up": "\x1b[A", "down": "\x1b[B", "right": "\x1b[C", "left": "\x1b[D", "home": "\x1b[H", "end": "\x1b[F",
	"pgup": "\x1b[5~", "pgdn": "\x1b[6~", "enter": "\r", "esc": "\x1b", "tab": "\t", "backtab": "\x1b[Z",
	"space": " ", "backspace": "\x7f",
}

// press sends keys to c. A token "t30" runs 30 ticks of 100ms, "text:a_b"
// types "a b", "ctrl+s" is a control key.
func press(c proto.Component, now *time.Time, tokens ...string) {
	for _, tok := range tokens {
		var n int
		if _, err := fmt.Sscanf(tok, "t%d", &n); err == nil && len(tok) > 1 {
			for range n {
				*now = now.Add(100 * time.Millisecond)
				c.Tick(*now)
			}
			continue
		}
		seq, ok := raw[tok]
		if text, isText := strings.CutPrefix(tok, "text:"); isText {
			seq, ok = strings.ReplaceAll(text, "_", " "), true
		}
		if rest, ctrl := strings.CutPrefix(tok, "ctrl+"); ctrl {
			seq, ok = string(rune(rest[0]-'a'+1)), true
		}
		if !ok {
			seq = tok
		}
		for _, k := range keymap.DecodeKeys([]byte(seq)) {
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
	var hs []string
	for _, hint := range c.Hints() {
		hs = append(hs, hint.Key+" "+hint.Label)
	}
	return b.String() + "hints: " + strings.Join(hs, " ⋅ ") + "\n"
}

func build(kind proto.Kind) proto.Component {
	for _, mk := range Set().New {
		if c := mk(); c.Kind() == kind {
			return c
		}
	}
	return nil
}

// TestShow prints a component as text, to look at it:
//
//	GFARGO_SHOW="list 80x24 / text:daem enter; page 44x12" go test -run TestShow -v ./internal/proto/fable/gfargo
func TestShow(t *testing.T) {
	if os.Getenv("GFARGO_SHOW") == "" {
		t.Skip("set GFARGO_SHOW")
	}
	for _, one := range strings.Split(os.Getenv("GFARGO_SHOW"), ";") {
		spec := strings.Fields(one)
		var w, h int
		fmt.Sscanf(spec[1], "%dx%d", &w, &h)
		c := build(proto.Kind(spec[0]))
		now := time.Date(2026, 1, 2, 15, 4, 5, 0, time.UTC)
		press(c, &now, spec[2:]...)
		fmt.Printf("--- %s\n%s\n", one, text(c, w, h))
	}
}
