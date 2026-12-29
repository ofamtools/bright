package look

import (
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/proto/kit"
	"ofam.dev/o-term/vt"
)

var sparkSteps = []rune("▁▂▃▄▅▆▇█")

// Spark draws the last w values as bars between their own low and high.
// A negative value is a missing sample and stays a gap, never a zero.
func Spark(vals []int, w int) string {
	if len(vals) > w {
		vals = vals[len(vals)-w:]
	}
	lo, hi := Range(vals)
	var b strings.Builder
	for _, v := range vals {
		switch {
		case v < 0:
			b.WriteRune('·')
		case hi == lo:
			b.WriteRune(sparkSteps[0])
		default:
			b.WriteRune(sparkSteps[(v-lo)*(len(sparkSteps)-1)/(hi-lo)])
		}
	}
	return b.String()
}

// Range is the lowest and highest sample that is not missing.
func Range(vals []int) (lo, hi int) {
	first := true
	for _, v := range vals {
		if v < 0 {
			continue
		}
		if first || v < lo {
			lo = v
		}
		if first || v > hi {
			hi = v
		}
		first = false
	}
	return lo, hi
}

// Gauge draws [████░░░] for part of whole in w cells and returns the next x.
func Gauge(p kit.Pen, x, y, w, part, whole int, fg vt.Color) int {
	if w < 4 {
		return x
	}
	n := 0
	if whole > 0 {
		n = kit.Clamp(part*(w-2)/whole, 0, w-2)
	}
	c := Of(p)
	p.Put(x, y, "[", c.Line)
	p.Put(x+1, y, strings.Repeat("█", n), fg)
	p.Put(x+1+n, y, strings.Repeat("░", w-2-n), c.Line)
	p.Put(x+w-1, y, "]", c.Line)
	return x + w
}

// Wrap breaks s into lines of at most w cells, at spaces.
func Wrap(s string, w int) []string {
	if w < 1 {
		return nil
	}
	var out []string
	line := ""
	for _, word := range strings.Fields(s) {
		switch {
		case line == "":
			line = word
		case kit.Width(line)+1+kit.Width(word) <= w:
			line += " " + word
		default:
			out = append(out, line)
			line = word
		}
	}
	if line != "" {
		out = append(out, line)
	}
	return out
}

// Ago writes minutes as an age: 12m, 3h, 2d.
func Ago(mins int) string {
	switch {
	case mins < 60:
		return strconv.Itoa(mins) + "m"
	case mins < 60*24:
		return strconv.Itoa(mins/60) + "h"
	}
	return strconv.Itoa(mins/(60*24)) + "d"
}

// Secs writes seconds as a duration: 41s, 6m 52s.
func Secs(s int) string {
	if s < 60 {
		return strconv.Itoa(s) + "s"
	}
	return strconv.Itoa(s/60) + "m " + strconv.Itoa(s%60) + "s"
}
