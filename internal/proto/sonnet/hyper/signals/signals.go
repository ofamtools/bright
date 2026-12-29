// Package signals is sonnet's hyperskills feedback view: the same states under
// every terminal capability, so no meaning rests on colour, glyph or motion.
package signals

import (
	"slices"
	"strconv"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/proto/kit"
)

const (
	auto = iota // NO_COLOR first, then what the terminal can do
	trueColour
	sixteen
	mono
)

var colourNames = []string{"auto", "true colour", "16 colours", "none"}

type view struct {
	colour       int
	noColor      bool
	ascii, still bool
	stopped      bool
	samples      []int // MB/s, one per second; -1 is a gap
	ticks, stale int
	copied       int // percent
	problems     []string
	failures     int
	beat         kit.Beat
}

// New returns the signal bench.
func New() proto.Component {
	v := &view{
		samples:  []int{8, 9, 12, 11, 14, 18, 17, 12, 9, 7, 10, 13, 15, 16, 14, 11, 0, 0, 6, 9, 12, 14, 13, 12},
		copied:   38,
		problems: []string{"09:12 lint failed on lane/daemon-mux"},
	}
	return kit.New(proto.KindFeedback, "Signal bench", "Take colour, glyphs or motion away: every state still reads.", 46, 14, v)
}

// effective is the colour mode in use and why.
func (v *view) effective() (int, string) {
	switch {
	case v.colour != auto:
		return v.colour, "set by you"
	case v.noColor:
		return mono, "NO_COLOR is set"
	}
	return trueColour, "terminal says true colour"
}

func (v *view) Tick(now time.Time) bool {
	if !v.beat.Step(now, 200*time.Millisecond) {
		return false
	}
	v.ticks++
	if v.ticks%5 == 0 {
		if v.stopped {
			v.stale++
			v.samples = append(v.samples, -1)
		} else {
			v.samples = append(v.samples, 6+(v.ticks*7/5)%13)
		}
		v.samples = v.samples[max(len(v.samples)-60, 0):]
	}
	// With motion off the screen changes once a second, in one step.
	every := 1
	if v.still {
		every = 5
	}
	if v.ticks%every != 0 {
		return false
	}
	if !v.stopped {
		v.copied = (v.copied + every) % 101
	}
	return true
}

func (v *view) Hints() []proto.Hint {
	h := kit.Hints("c", "colour", "n", "NO_COLOR", "u", "ascii", "m", "motion", "s", "source", "x", "fail")
	if len(v.problems) > 0 {
		h = append(h, proto.Hint{Key: "d", Label: "dismiss"})
	}
	return h
}

func (v *view) Handle(k keymap.Key) bool {
	switch k.Name {
	case "c":
		v.colour = (v.colour + 1) % len(colourNames)
	case "n":
		v.noColor = !v.noColor
	case "u":
		v.ascii = !v.ascii
	case "m":
		v.still = !v.still
	case "s":
		v.stopped = !v.stopped
		v.stale = 0
	case "x":
		v.failures++
		v.problems = slices.Insert(v.problems, 0, "09:"+strconv.Itoa(13+v.failures)+" push "+strconv.Itoa(v.failures)+" refused: remote moved")
		v.problems = v.problems[:min(len(v.problems), 20)]
	case "d":
		if len(v.problems) == 0 {
			return false
		}
		v.problems = v.problems[1:]
	default:
		return false
	}
	return true
}
