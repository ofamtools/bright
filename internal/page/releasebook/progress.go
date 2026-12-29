package releasebook

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// Usual is how long each step took the last time that a pipeline went through. A step that was not
// needed then is not in it.
type Usual struct{ took map[string]time.Duration }

func UsualOf(steps []page.StepResult) Usual {
	u := Usual{took: map[string]time.Duration{}}
	for _, st := range steps {
		if st.Status == "passed" {
			u.took[st.ID] = time.Duration(st.DurationMs) * time.Millisecond
		}
	}
	return u
}

func (u Usual) of(id string) time.Duration { return u.took[id] }

// needs is whether a step that has not begun is likely to be needed.
func (u Usual) needs(id string) bool {
	_, ok := u.took[id]
	return ok || len(u.took) == 0
}

// Progress is how far a run is: the steps that count, and the one that it is at.
type Progress struct {
	steps []page.StepResult
	at    int
	usual time.Duration
}

// ProgressOf leaves out the steps that were not needed, or that will hardly be.
func ProgressOf(steps []page.StepResult, ended bool, usual Usual) Progress {
	last := -1
	for i, st := range steps {
		if st.Status != "pending" {
			last = i
		}
	}
	p := Progress{at: -1}
	for i, st := range steps {
		if st.Status == "pending" && (i < last || ended || !usual.needs(st.ID)) {
			continue
		}
		if i == last {
			p.at, p.usual = len(p.steps), usual.of(st.ID)
		}
		p.steps = append(p.steps, st)
	}
	return p
}

// Steps are those that count.
func (p Progress) Steps() []page.StepResult { return p.steps }

// Segments is the bar for a release at work: one piece for each step.
func (p Progress) Segments(pal render.Palette) []render.Segment {
	segs := make([]render.Segment, len(p.steps))
	for i, st := range p.steps {
		segs[i] = render.Segment{Rune: '━', FG: pal.Emerald, Attr: vt.AttrBold}
		switch st.Status {
		case "pending":
			segs[i] = render.Segment{Rune: '─', FG: pal.Muted}
		case "failed":
			segs[i].FG = pal.Crimson
		case "running", "needs_input":
			segs[i].FG = pal.Amber
		}
	}
	return segs
}

// Done is how many of them are done.
func (p Progress) Done() int {
	return len(p.steps) - len(slices.DeleteFunc(slices.Clone(p.steps), func(st page.StepResult) bool { return st.Status == "passed" }))
}

// Now says at which step it is, and for how long already: "The full test: 3 of about 4 minutes".
func (p Progress) Now() string {
	if p.at < 0 {
		return "begins"
	}
	st := p.steps[p.at]
	name := StepName(st.Name)
	ran := time.Duration(st.DurationMs) * time.Millisecond
	switch {
	case st.Status != "running" || ran < time.Second:
		return name
	case p.usual >= 90*time.Second && ran <= p.usual:
		return name + ": " + strconv.Itoa(int(ran.Minutes())) + " of about " + plural(int(p.usual.Round(time.Minute).Minutes()), "minute", "minutes")
	case ran < time.Minute:
		return name
	case p.usual >= 90*time.Second:
		return name + ": " + plural(int(ran.Minutes()), "minute", "minutes") + ", longer than usual"
	}
	return name + ": " + plural(int(ran.Minutes()), "minute", "minutes")
}

// StepName leaves out the number that some steps have in front of their name.
func StepName(name string) string {
	name = strings.TrimSpace(name)
	if num, rest, ok := strings.Cut(name, ". "); ok && num != "" && strings.Trim(num, "0123456789") == "" {
		return strings.TrimSpace(rest)
	}
	return name
}

// Waits is true while the step that it is at needs somebody's word.
func (p Progress) Waits() bool { return p.at >= 0 && p.steps[p.at].Status == "needs_input" }

// ProgressOf is how far the last run of a release is.
func (b *Book) ProgressOf(s Source, r Release) (Progress, bool) {
	run, ok := b.runs[b.Last(r.prop("runId"))]
	if !ok {
		return Progress{}, false
	}
	var before domain.Record
	for _, other := range b.runs {
		if other.StringProp("pipelineId") == run.StringProp("pipelineId") && other.StringProp("status") == "passed" && other.CreatedAt.After(before.CreatedAt) {
			before = other
		}
	}
	var usual Usual
	if before.ID != "" {
		usual = UsualOf(s.Run(before).Results)
	}
	return ProgressOf(s.Run(run).Results, domain.RunEnded(run), usual), true
}
