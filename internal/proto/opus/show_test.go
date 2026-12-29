package opus

import (
	"fmt"
	"html"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// TestShow prints components for a human to look at:
//
//	OPUS_SHOW=gfargo/list OPUS_SIZE=80x24 OPUS_KEYS="j j ~500 enter" go test -run TestShow -v
//
// ~N runs the clock for N ms. OPUS_HTML=file writes the frames in colour instead.
// Several key scripts are separated with "|".
func TestShow(t *testing.T) {
	want := os.Getenv("OPUS_SHOW")
	if want == "" {
		t.Skip("OPUS_SHOW not set")
	}
	w, h := 120, 36
	if s := os.Getenv("OPUS_SIZE"); s != "" {
		fmt.Sscanf(s, "%dx%d", &w, &h)
	}
	var page strings.Builder
	page.WriteString(`<body style="background:#000;margin:8px;width:2090px"><style>pre span{display:inline-block;height:17px;width:8.43px;overflow:hidden;white-space:pre}pre{font:14px/17px Menlo;margin:0 8px 8px 0;display:inline-block;vertical-align:top}</style>`)
	skill, kind, _ := strings.Cut(want, "/")
	for _, set := range Sets() {
		for _, build := range set.New {
			if !strings.Contains(set.SkillID, skill) || !strings.Contains(string(build().Kind()), kind) {
				continue
			}
			for script := range strings.SplitSeq(os.Getenv("OPUS_KEYS"), "|") {
				c := build()
				s := play(c, script, w, h)
				if os.Getenv("OPUS_HTML") != "" {
					page.WriteString(frameHTML(s, w, h))
					continue
				}
				fmt.Printf("── %s · %s [%s] %v\n%s", set.Title, c.Title(), script, c.Hints(), frameText(s, w, h))
			}
		}
	}
	if path := os.Getenv("OPUS_HTML"); path != "" {
		if err := os.WriteFile(path, []byte(page.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func play(c proto.Component, script string, w, h int) *render.Screen {
	s, pal := render.NewScreen(w, h), render.DefaultPalette()
	now := time.Date(2026, 1, 2, 15, 4, 5, 0, time.UTC)
	paint := func() {
		s.BeginFrame(pal.Bg)
		c.Draw(s, render.Rect{W: w, H: h}, pal, true)
	}
	c.Tick(now)
	paint()
	for step := range strings.FieldsSeq(script) {
		if ms, ok := strings.CutPrefix(step, "~"); ok {
			n, _ := strconv.Atoi(ms)
			for range n / 50 {
				now = now.Add(50 * time.Millisecond)
				c.Tick(now)
			}
		} else if text, ok := strings.CutPrefix(step, "type:"); ok {
			for _, k := range keymap.DecodeKeys([]byte(strings.ReplaceAll(text, "_", " "))) {
				c.Handle(k)
			}
		} else {
			c.Handle(keymap.Key{Name: step, Rune: runeOf(step)})
		}
		paint()
	}
	return s
}

func runeOf(name string) rune {
	if name == "space" {
		return ' '
	}
	if r := []rune(name); len(r) == 1 {
		return r[0]
	}
	return 0
}

func frameText(s *render.Screen, w, h int) string {
	var b strings.Builder
	for y := range h {
		var line strings.Builder
		for x := range w {
			if c := s.CellAt(x, y); c.Width > 0 {
				line.WriteRune(c.Rune)
			}
		}
		b.WriteString("▕" + strings.TrimRight(line.String(), " ") + "\n")
	}
	return b.String()
}

func frameHTML(s *render.Screen, w, h int) string {
	var b strings.Builder
	b.WriteString("<pre>")
	cx, cy, shown := s.Cursor()
	hex := func(c vt.Color) string { r, g, bl := c.Components(); return fmt.Sprintf("#%02x%02x%02x", r, g, bl) }
	for y := range h {
		for x := range w {
			c := s.CellAt(x, y)
			if c.Width == 0 {
				continue
			}
			style := "color:" + hex(c.FG) + ";background:" + hex(c.BG)
			if c.Attrs&vt.AttrBold != 0 {
				style += ";font-weight:bold"
			}
			if c.Attrs&vt.AttrItalic != 0 {
				style += ";font-style:italic"
			}
			if c.Attrs&vt.AttrUnderline != 0 {
				style += ";text-decoration:underline"
			}
			if shown && x == cx && y == cy {
				style = "color:#000;background:#fff"
			}
			fmt.Fprintf(&b, `<span style="%s">%s</span>`, style, html.EscapeString(string(c.Rune)))
		}
		b.WriteString("\n")
	}
	b.WriteString("</pre>")
	return b.String()
}
