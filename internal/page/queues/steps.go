package queues

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/queues/entrydiag"
	"ofam.dev/mabuchii/internal/render"
)

// signOf is the mark of a step, and its colour.
func signOf(status string) (sign, ink string) {
	switch status {
	case "passed":
		return "✓", "emerald"
	case "failed":
		return "✗", "rose"
	case "running":
		return "●", "amber"
	case "needs_input":
		return "●", "orange"
	case "cancelled":
		return "■", "muted"
	}
	return "○", "muted"
}

func stepID(runID string, i int) string { return runID + "/" + strconv.Itoa(i) }

// stepName leaves out the number that some steps have in front of their name.
func stepName(name string) string {
	name = strings.TrimSpace(name)
	if num, rest, ok := strings.Cut(name, ". "); ok && num != "" && strings.Trim(num, "0123456789") == "" {
		return strings.TrimSpace(rest)
	}
	return name
}

// stepLines are the steps of a run in w cells from x on: number, sign, name, what came out and
// how long it took. The widths come from the whole run, so everything lines up.
func (b *board) stepLines(r run, x, w int, now time.Time) []line {
	parts := r.parts()
	names, times := make([]string, len(parts)), make([]string, len(parts))
	for i, p := range parts {
		names[i], times[i] = stepName(p.Name), b.stepTime(r, i, now)
	}
	nameW, timeW := widest(max(12, w*2/5), names...), widest(max(8, w/3), times...)
	const numW = 3
	out := make([]line, 0, len(parts))
	for i, p := range parts {
		sign, ink := signOf(p.Status)
		nameInk, said := "text", r.result(i)
		if p.Status == "pending" {
			nameInk, said = "muted", ""
		}
		nameX := x + numW + 2
		saidX := nameX + nameW + 3
		l := line{Cells: []cell{
			{x: x, w: numW - 1, text: strconv.Itoa(i + 1), ink: "muted", right: true},
			{x: x + numW, w: 1, text: sign, ink: ink, bold: true},
			{x: nameX, w: nameW, text: names[i], ink: nameInk, bold: p.Status == "running" || p.Status == "needs_input"},
			{x: x + w - timeW, w: timeW, text: times[i], ink: "muted", right: true},
		}}
		if room := x + w - timeW - 2 - saidX; room > 4 {
			l.Cells = append(l.Cells, cell{x: saidX, w: room, text: said, ink: "dim"})
		}
		out = append(out, l.on(x-1, w+2, target{onStep, stepID(r.id(), i)}))
	}
	return out
}

// stepTime is how long a step took, and beside a step at work how long it takes most times.
func (b *board) stepTime(r run, i int, now time.Time) string {
	p := r.parts()[i]
	if p.Status == "pending" {
		if r.live() {
			return "next"
		}
		return ""
	}
	d := time.Duration(p.DurationMs) * time.Millisecond
	if !p.Started.IsZero() && (p.Status == "running" || p.Status == "needs_input") {
		d = now.Sub(p.Started) // it goes on, also when nothing was read since
	}
	if p.Status == "running" {
		if last := b.before(r, p.ID); last > time.Second {
			return took(d) + " of about " + took(last)
		}
	}
	return took(d)
}

// runWords is how a run is, in a few words.
func runWords(r run, now time.Time) (words, ink string) {
	step := ""
	if i := r.at(); i >= 0 {
		step = stepName(r.parts()[i].Name)
	}
	switch r.state() {
	case "queued":
		return waitsFor(clean(r.record().StringProp("summary")), now.Sub(domain.RunWaitsSince(r.record()))), "orange"
	case "running":
		return joined(": ", "at work", step), "amber"
	case "needs_input":
		return joined(": ", "waits for you", step), "orange"
	case "paused":
		return "paused", "orange"
	case "passed":
		return "done " + ago(r.ended(), now), "emerald"
	case "failed":
		return joined(": ", "failed", step) + ", " + ago(r.ended(), now), "rose"
	case "cancelled":
		return "stopped " + ago(r.ended(), now), "muted"
	}
	return r.state(), "dim"
}

// waitsFor is why a run has not begun, in the words that it was given for it, and how
// long it waits already.
func waitsFor(why string, waited time.Duration) string {
	if after, ok := strings.CutPrefix(why, "Waits "); ok {
		if waited >= time.Minute {
			after = long(waited) + " " + after
		}
		return entrydiag.MarkStale("waits "+after, waited)
	}
	return entrydiag.MarkStale(joined(": ", "waits", why), waited)
}

// span is from the start of the first step to the end of the last one.
func (r run) span() time.Duration {
	for _, p := range r.steps {
		if !p.Started.IsZero() {
			return r.ended().Sub(p.Started)
		}
	}
	return 0
}

// agentOf names who handed an entry in: the program and the pane.
func agentOf(e domain.Record, s page.Snapshot) string {
	id := e.StringProp("paneId")
	if id == "" {
		return ""
	}
	pane, ok := s.Record(domain.Ref{Kind: "pane", ID: id})
	name, harness := s.PaneTitle(id), pane.StringProp("harness")
	if !ok && name == id {
		return "a pane that is gone"
	}
	if harness == "" || strings.Contains(strings.ToLower(name), strings.ToLower(harness)) {
		return name
	}
	return harness + " · " + name
}

// answerWords is one answer of a step, as a sentence.
func answerWords(a domain.Record, s page.Snapshot) string {
	by := a.StringProp("harness")
	if by == "" && a.StringProp("paneId") != "" {
		by = s.PaneTitle(a.StringProp("paneId"))
	}
	out := a.StringProp("answer")
	if by != "" {
		out += " by " + by
	}
	if c := a.StringProp("commit"); c != "" {
		out += " for the commit " + c[:min(7, len(c))]
	}
	if why := firstLine(a.StringProp("reason")); why != "" {
		out += ". “" + why + "”"
	}
	return out
}

// stepOf is the name of the step that gave an answer.
func stepOf(a domain.Record, s page.Snapshot) string {
	if step, ok := s.Record(domain.Ref{Kind: "step", ID: a.StringProp("stepId")}); ok {
		return stepName(step.Title())
	}
	return "Answer"
}

// startKey is a key that starts a pipeline. It is a binding, so it is data.
type startKey struct{ id, key, label, pipeline string }

// startKeys are the keys that start one of these pipelines on this page.
func startKeys(s page.Snapshot, pipelines ...string) []startKey {
	var out []startKey
	for b := range s.Records("binding") {
		if b.StringProp("action") != "pipeline.run" || b.StringProp("mode") != "normal" {
			continue
		}
		var args map[string]any
		readJSON(b, "args", &args)
		id := domain.FormatValue(args["id"])
		if id == "" || !slices.Contains(pipelines, id) {
			continue
		}
		label := b.StringProp("label")
		if label == "" {
			pipe, _ := s.Record(domain.Ref{Kind: "pipeline", ID: id})
			label = "start " + pipe.Title()
		}
		out = append(out, startKey{b.ID, b.StringProp("key"), label, id})
	}
	slices.SortFunc(out, func(x, y startKey) int { return strings.Compare(x.key+x.id, y.key+y.id) })
	return out
}

// StepTexts are the steps of a run as plain texts of w cells, for a page that is made of data.
func StepTexts(rec domain.Record, s page.Snapshot, w int) []string {
	b := &board{}
	r := newRun(rec, wording{}, nil, s)
	var out []string
	for _, l := range b.stepLines(r, 1, w-2, s.Now()) {
		out = append(out, l.plain(w))
	}
	return out
}

// StartTexts say how a pipeline is started and which steps it has.
func StartTexts(pipe domain.Record, s page.Snapshot) []string {
	keys := startKeys(s, pipe.ID)
	var out []string
	for _, k := range keys {
		out = append(out, k.key+"  "+k.label)
	}
	if len(keys) == 0 {
		out = append(out, "No key starts it. A binding with the action pipeline.run gives it one.")
	}
	for i, st := range s.Steps(pipe) {
		out = append(out, fmt.Sprintf("%2d  %s", i+1, stepName(st.Name)))
	}
	return out
}

// plain is a line without colours.
func (l line) plain(w int) string {
	out := []rune(strings.Repeat(" ", w))
	for _, c := range l.Cells {
		x, s := c.x, []rune(c.text)
		if c.right {
			x += max(0, c.w-render.StringWidth(c.text))
		}
		if len(s) > c.w && c.w > 0 {
			s = append(s[:c.w-1], '…')
		}
		for i, r := range s {
			if x+i < len(out) {
				out[x+i] = r
			}
		}
	}
	return strings.TrimRight(string(out), " ")
}
