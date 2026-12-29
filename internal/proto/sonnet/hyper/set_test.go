package hyper

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/prototest"
	"ofam.dev/mabuchii/internal/render"
)

func TestSet(t *testing.T) { prototest.Check(t, []proto.Set{Set()}) }

func screen(c proto.Component) string {
	s := render.NewScreen(80, 24)
	c.Draw(s, render.Rect{W: 80, H: 24}, render.DefaultPalette(), true)
	var b strings.Builder
	for y := range 24 {
		for x := range 80 {
			if r := s.CellAt(x, y).Rune; r != 0 {
				b.WriteRune(r)
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// A preview that answers after the selection moved on must not be shown.
func TestLatePreviewIsDropped(t *testing.T) {
	c := Set().New[2]()
	press := func(name string) { c.Handle(keymap.Key{Name: name}) }
	press("j") // T-219
	press("k") // back to T-212, already shown
	press("enter")
	press("enter") // lane/daemon-mux: the commit a3433a8 and its slow neighbours
	press("enter") // 4c1e9a2
	press("j")     // server_test.go answers fast, after server.go's slow request
	now := time.Now()
	for i := range 40 {
		c.Tick(now.Add(time.Duration(i) * 100 * time.Millisecond))
	}
	got := screen(c)
	if !strings.Contains(got, "TestStaleSocket") || strings.Contains(got, "dialErr") || !strings.Contains(got, "late replies dropped") {
		t.Fatalf("late reply replaced the preview:\n%s", got)
	}
}
