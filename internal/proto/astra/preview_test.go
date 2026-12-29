package astra

import (
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"strings"
	"testing"
)

func snapshot(c proto.Component, w, h int) string {
	s := render.NewScreen(w, h)
	p := render.DefaultPalette()
	s.BeginFrame(p.Bg)
	c.Draw(s, render.Rect{W: w, H: h}, p, true)
	var out strings.Builder
	for y := range h {
		var row strings.Builder
		for x := range w {
			if r := s.CellAt(x, y).Rune; r != 0 {
				row.WriteRune(r)
			}
		}
		out.WriteString(strings.TrimRight(row.String(), " ") + "\n")
	}
	return out.String()
}
func press(c proto.Component, keys ...string) {
	for _, key := range keys {
		k := keymap.Key{Name: key}
		if len([]rune(key)) == 1 {
			k.Rune = []rune(key)[0]
		}
		c.Handle(k)
	}
}
func TestPreview(t *testing.T) {
	for _, s := range Sets() {
		t.Run(s.SkillID, func(t *testing.T) {
			for _, makeView := range s.New {
				for _, w := range []int{120, 80, 60} {
					c := makeView()
					before := snapshot(c, w, max(24, w*3/10))
					key := strings.Split(c.Hints()[0].Key, "/")[0]
					if key == "type" {
						key = "r"
					}
					if key == "" {
						key = "/"
					}
					press(c, key)
					after := snapshot(c, w, max(24, w*3/10))
					t.Logf("%s %d\n%sKEY %s\n%s", c.Title(), w, before, key, after)
				}
			}
		})
	}
}
