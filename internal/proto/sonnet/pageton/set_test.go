package pageton_test

import (
	"regexp"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/prototest"
	"ofam.dev/mabuchii/internal/proto/sonnet/pageton"
	"ofam.dev/mabuchii/internal/proto/sonnet/pageton/daemonlog"
	"ofam.dev/mabuchii/internal/render"
)

func TestSet(t *testing.T) { prototest.Check(t, []proto.Set{pageton.Set()}) }

// The log's promise: once the reader moves, streaming lines never move them,
// and G takes them back to the newest.
func TestPausedLogHoldsItsLine(t *testing.T) {
	c := daemonlog.New()
	s := render.NewScreen(100, 30)
	pal := render.DefaultPalette()
	now := time.Unix(0, 0)
	stream := func() {
		for range 40 {
			now = now.Add(time.Second)
			c.Tick(now)
		}
	}
	selected := func() string {
		s.BeginFrame(pal.Bg)
		c.Draw(s, render.Rect{W: 100, H: 30}, pal, true)
		for y := range 30 {
			var line []rune
			for x := range 100 {
				if r := s.CellAt(x, y).Rune; r != 0 {
					line = append(line, r)
				}
			}
			if m := regexp.MustCompile(`▸ (\d\d:\d\d:\d\d\.\d{3})`).FindStringSubmatch(string(line)); m != nil {
				return m[1]
			}
		}
		t.Fatal("no selected line")
		return ""
	}
	c.Handle(keymap.Key{Name: "k", Rune: 'k'})
	before := selected()
	stream()
	if after := selected(); after != before {
		t.Fatalf("paused log moved from %s to %s", before, after)
	}
	c.Handle(keymap.Key{Name: "G", Rune: 'G'})
	if newest := selected(); newest <= before {
		t.Fatalf("G stayed at %s", newest)
	}
}
