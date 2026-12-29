package signals

import (
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/o-term/vt"
)

type tone int

const (
	good tone = iota
	warn
	bad
	busy
	quiet
)

func (v *view) ink(p kit.Pen, t tone) vt.Color {
	c := p.Pal()
	mode, _ := v.effective()
	if mode == mono {
		return c.Text
	}
	if mode == sixteen {
		return []vt.Color{vt.Indexed(10), vt.Indexed(11), vt.Indexed(9), vt.Indexed(14), vt.Indexed(8)}[t]
	}
	return []vt.Color{c.Emerald, c.Amber, c.Rose, c.Cyan, c.TextDim}[t]
}

func (v *view) glyph(uni, plain string) string {
	if v.ascii {
		return plain
	}
	return uni
}

func (v *view) spinner() string {
	switch {
	case v.still:
		return v.glyph("…", "..")
	case v.ascii:
		return string(`|/-\`[v.ticks%4])
	}
	return kit.Spinner(v.ticks)
}

func (v *view) Draw(p kit.Pen) {
	c := p.Pal()
	title := v.glyph("▌ ", "| ")
	if !p.Live() {
		title = "  "
	}
	p.Bold(0, 0, title+"Signals", p.Focus())
	mode, why := v.effective()
	p.Put(12, 0, "colour "+colourNames[mode]+" ("+why+")", c.TextDim)
	glyphs, motion := "unicode", "on"
	if v.ascii {
		glyphs = "ascii"
	}
	if v.still {
		motion = "off"
	}
	p.Put(12, 1, "glyphs "+glyphs+" · motion "+motion, c.TextDim)
	sec := func(y int, name string) {
		p.Put(1, y, name+" "+strings.Repeat(v.glyph("─", "-"), max(p.W()-len(name)-3, 0)), c.Muted)
	}
	sec(2, "states")
	states := []struct {
		uni, plain, word, what string
		t                      tone
	}{
		{"✓", "OK", "done", "tests 212 of 212", good},
		{"!", "!", "waiting", "merge needs your answer", warn},
		{"✗", "X", "failed", "lint, exit 1", bad},
		{"?", "?", "unknown", "push sent, no reply", warn},
	}
	for i, s := range states {
		p.Put(2, 3+i, v.glyph(s.uni, s.plain), v.ink(p, s.t))
		p.Put(6, 3+i, s.word, v.ink(p, s.t))
		p.Put(16, 3+i, s.what, c.Text)
	}
	v.drawTransfer(p, 7)
	v.drawRate(p, 9, c.Muted)
	sec(11, "problems, kept until dismissed: "+strconv.Itoa(len(v.problems)))
	for i := 0; 12+i < p.H() && i < len(v.problems); i++ {
		p.Put(2, 12+i, v.glyph("✗ ", "X ")+v.problems[i], v.ink(p, bad))
	}
	if len(v.problems) == 0 {
		p.Put(2, 12, "none", c.TextDim)
	}
}

func (v *view) drawTransfer(p kit.Pen, y int) {
	c := p.Pal()
	mark, fg := v.spinner(), v.ink(p, busy)
	if v.stopped {
		mark, fg = v.glyph("‖", "="), v.ink(p, warn)
	}
	p.Put(2, y, mark, fg)
	p.Put(6, y, "upload", c.Text)
	w := kit.Clamp(p.W()-36, 10, 40)
	n := w * v.copied / 100
	full, rest := v.glyph("━", "#"), v.glyph("─", ".")
	x := p.Put(16, y, strings.Repeat(full, n), fg)
	p.Put(x, y, strings.Repeat(rest, w-n), c.Muted)
	p.Put(17+w, y, strconv.Itoa(v.copied)+"% of 640 MB", c.Text)
}

// drawRate shows the throughput with its numbers, so the shape is never alone.
func (v *view) drawRate(p kit.Pen, y int, muted vt.Color) {
	c := p.Pal()
	p.Put(6, y, "rate", c.Text)
	n := min(len(v.samples), kit.Clamp(p.W()-36, 10, 40))
	levels := []rune(v.glyph("▁▂▃▄▅▆▇█", "_.:-=+*#"))
	peak, last := 0, -1
	var b strings.Builder
	for _, s := range v.samples[len(v.samples)-n:] {
		if s < 0 {
			b.WriteByte(' ')
			continue
		}
		peak, last = max(peak, s), s
		b.WriteRune(levels[min(s*len(levels)/20, len(levels)-1)])
	}
	p.Put(16, y, b.String(), v.ink(p, busy))
	if v.stopped {
		p.Put(17+n, y, "stale "+strconv.Itoa(v.stale)+"s", v.ink(p, warn))
		p.Put(16, y+1, "no samples is a gap, not 0 MB/s", muted)
		return
	}
	p.Put(17+n, y, strconv.Itoa(last)+" MB/s", c.Text)
	p.Put(16, y+1, "peak "+strconv.Itoa(peak)+" MB/s, last "+strconv.Itoa(n)+" s", muted)
}
