package opus

import (
	"fmt"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// helper is a sub-agent working beside the others.
type helper struct {
	name  string
	job   string
	doing []string
	need  int // clock steps until it is finished
	stall int // clock step at which the provider refuses it, or 0
}

const (
	runStep  = 80 * time.Millisecond
	retryFor = 40
)

// runStatus is the live region of a running agent: loader, retries and helpers.
type runStatus struct {
	helpers []helper
	done    []int
	at      int
	retry   int
	loading string
	frame   int
	stopped bool
	clock   clock
}

func newRunStatus() proto.Component {
	return newComponent(proto.KindFeedback, "Agents at work",
		"Three helpers run at once and one is rate limited. Switch the loader, stop them, or run them again.",
		&runStatus{loading: "gradient", done: make([]int, 3), helpers: []helper{
			{"reviewer", "Review #222", []string{"reading the diff", "checking the signal tests", "writing two comments"}, 130, 0},
			{"doc-writer", "Update the hooks guide", []string{"reading docs/hooks.md", "rewriting the event table"}, 175, 60},
			{"triage", "Label 50 new issues", []string{"fetching issues", "labelling 1 to 25", "labelling 26 to 50"}, 100, 0},
		}})
}

func (r *runStatus) hints() []proto.Hint {
	out := keys("tab", "loader")
	if r.active() {
		return append(out, keys("esc", "stop")...)
	}
	return append(out, keys("r", "run again")...)
}

func (r *runStatus) active() bool {
	if r.stopped {
		return false
	}
	for i, h := range r.helpers {
		if r.done[i] < h.need {
			return true
		}
	}
	return false
}

func (r *runStatus) handle(k keymap.Key) bool {
	switch k.Name {
	case "tab":
		r.loading = next(loaderStyles, r.loading)
	case "r":
		if r.active() {
			return false
		}
		r.done = make([]int, len(r.helpers))
		r.at, r.retry, r.stopped = 0, 0, false
	case "esc":
		if !r.active() {
			return false
		}
		r.stopped = true
	default:
		return false
	}
	return true
}

func (r *runStatus) tick(now time.Time) bool {
	n := r.clock.steps(now, runStep)
	for range n {
		r.frame++
		if !r.active() {
			continue
		}
		r.at++
		for i, h := range r.helpers {
			if h.stall > 0 && r.done[i] == h.stall && r.retry < retryFor {
				r.retry++
				continue
			}
			r.done[i] = min(r.done[i]+1, h.need)
		}
	}
	return n > 0
}

func (r *runStatus) spent() (tok int) {
	for _, d := range r.done {
		tok += d * 110
	}
	return tok
}

func (r *runStatus) draw(c canvas, p render.Palette) {
	c = column(c)
	head := []span{tx("  ", p.Text)}
	switch {
	case r.active():
		head = loader(r.loading, "Working", r.frame, p)
	case r.stopped:
		head = []span{bo("⊘ Stopped", p.Muted)}
	default:
		head = []span{bo("✓ Finished", p.Emerald)}
	}
	c.spans(0, 1, 16, head...)
	c.spans(16, 1, c.w()-16, tx(seconds(r.at*80+1), p.TextDim), tx(fmt.Sprintf("  ·  %s tokens", tokens(r.spent())), p.Muted))
	y := 3
	for i, h := range r.helpers {
		if y+1 >= c.h() {
			return
		}
		r.drawHelper(c.sub(0, y, c.w(), 3), i, h, p)
		y += 3
	}
	if r.active() || c.h()-y < 7 {
		r.drawSampler(c.sub(0, y+1, c.w(), c.h()-y-1), p)
		return
	}
	msg := "Two comments on `#222`, a rewritten hooks guide, and 50 labelled issues. The rate limit cost 3 seconds."
	if r.stopped {
		msg = "Everything finished before you stopped it is kept. Press `r` to start again."
	}
	for i, l := range wrap(msg, min(c.w(), 88)) {
		c.spans(0, y+i, c.w(), prose(l, p)...)
	}
	r.drawSampler(c.sub(0, y+4, c.w(), c.h()-y-4), p)
}

func (r *runStatus) drawHelper(c canvas, i int, h helper, p render.Palette) {
	done := r.done[i]
	waiting := h.stall > 0 && done == h.stall && r.retry < retryFor
	mark, tint := bo("●", p.Amber), p.Amber
	note, noteFG := h.doing[min(done*len(h.doing)/h.need, len(h.doing)-1)], p.TextDim
	switch {
	case done >= h.need:
		mark, tint, note, noteFG = bo("✓", p.Emerald), p.Emerald, "done", p.Emerald
	case r.stopped:
		mark, tint, note, noteFG = bo("⊘", p.Muted), p.Muted, "stopped", p.Muted
	case waiting:
		left := float64(retryFor-r.retry) * runStep.Seconds()
		mark, tint, note, noteFG = bo("↻", p.Rose), p.Rose, fmt.Sprintf("rate limited (429) · trying again in %.0fs", left+0.5), p.Rose
	}
	c.spans(0, 0, 2, mark)
	c.bold(2, 0, h.name, p.Text)
	c.put(16, 0, c.w()-16, h.job, p.TextDim, 0)
	c.text(2, 1, "└", p.Border)
	c.put(4, 1, 12, tokens(done*110)+" tok", p.Muted, 0)
	c.put(16, 1, c.w()-44, note, noteFG, 0)
	if c.w() > 70 {
		c.rail(c.w()-24, 1, 24, float64(done)/float64(h.need), tint, p.SurfaceHi)
	}
}

// drawSampler shows every loader at once so that they can be compared.
func (r *runStatus) drawSampler(c canvas, p render.Palette) {
	if c.h() < 5 {
		return
	}
	c.text(0, 1, "Loader", p.Muted)
	for i, style := range loaderStyles {
		mark, fg := "  ", vt.Color(p.Muted)
		if style == r.loading {
			mark, fg = "● ", p.Text
		}
		if style == r.loading {
			c.wash(15, 1+i, 48, 1, p.FocusBg)
		}
		c.text(16, 1+i, mark, p.Focus)
		c.text(18, 1+i, style, fg)
		c.spans(30, 1+i, c.w()-30, loader(style, "Reading internal/signals", r.frame, p)...)
	}
}
