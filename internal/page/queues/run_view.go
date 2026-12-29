package queues

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/list"
	"ofam.dev/mabuchii/internal/render"
)

const (
	twoColumns = 100 // from this width on, what a run started stands beside its steps
	madeRows   = 10
)

// runLines is the page of one run: its steps, what it started, what was in it and what it made.
func (v view) runLines(r run) []line {
	w, now, b := v.inner(), v.s.Now(), v.b
	words, ink := runWords(r, now)
	out := append(v.problem(), line{Cells: []cell{{x: margin, w: w, text: r.name(), bold: true}}})
	x := margin + render.StringWidth(r.name()) + 2
	head := &out[len(out)-1]
	for _, part := range append([][2]string{{words, ink}}, v.followers(r)...) {
		if x >= margin+w {
			break
		}
		head.Cells = append(head.Cells, cell{x: x, w: margin + w - x, text: part[0], ink: part[1], bold: true})
		x += render.StringWidth(part[0])
	}
	in := b.entriesOf(r.id())
	facts := []string{}
	if len(in) > 0 {
		facts = append(facts, plural(len(in), "entry", "entries"))
	}
	if d := r.span(); d > 0 && !r.live() {
		facts = append(facts, took(d)+" from the first step to the last")
	}
	if r.stepsChanged() {
		facts = append(facts, "its steps changed since: the next run has the new ones")
	}
	out = append(out, text(margin, w, strings.Join(facts, " · "), "dim"), line{})

	started := b.startedFrom(r.id())
	if len(started) > 0 && w >= twoColumns {
		half := (w - 3) * 53 / 100
		rightX := margin + half + 3
		left := v.runBlock(r, 1, margin, half, now)
		var right []line
		for i, s := range started {
			right = append(right, v.runBlock(s, i+2, rightX, w-half-3, now)...)
		}
		out = append(out, beside(left, right, margin+half+1)...)
	} else {
		out = append(out, v.runBlock(r, 1, margin, w, now)...)
		for i, s := range started {
			out = append(out, v.runBlock(s, i+2, margin, w, now)...)
		}
	}

	if len(in) > 0 {
		out = append(out, line{}, heading(margin, w, "NEW IN IT", "cyan", strconv.Itoa(len(in))))
		titles := make([]string, len(in))
		for i, e := range in {
			titles[i] = orElse(firstLine(e.StringProp("text")), e.Title())
		}
		titleW := widest(w/2, titles...)
		for i, e := range in {
			last := ""
			if all := b.answersOn(e); len(all) > 0 {
				last = answerWords(domain.Record{Props: map[string]any{"answer": all[len(all)-1].StringProp("answer"), "harness": all[len(all)-1].StringProp("harness")}}, v.s)
			}
			out = append(out, line{Cells: []cell{
				{x: margin + indent, w: titleW, text: titles[i]},
				{x: margin + indent + titleW + 3, w: w - indent - titleW - 3, text: joined(" · ", e.StringProp("branch"), agentOf(e, v.s), last), ink: "dim"},
			}}.on(margin-1, w+2, target{onEntry, e.ID}))
		}
	}
	return append(out, v.madeLines(r)...)
}

// nextKey finds the key of the first pipeline that is still to come after a run.
func (v view) nextKey(r run) func(target) bool {
	next := ""
	for _, s := range v.b.startedFrom(r.id()) {
		if keys := startKeys(v.s, s.record().StringProp("pipelineId")); next == "" && s.state() != "passed" && len(keys) > 0 {
			next = keys[0].id
		}
	}
	return func(t target) bool { return t == target{onKey, next} }
}

// followers says beside the state of a run how the last thing is that it started.
func (v view) followers(r run) [][2]string {
	var out [][2]string
	for _, s := range v.b.startedFrom(r.id()) {
		if s.state() == "passed" {
			continue
		}
		words, ink := runWords(s, v.s.Now())
		words, _, _ = strings.Cut(words, ":")
		out = append(out, [2]string{" · " + s.pipeline() + " " + words, ink})
	}
	return out
}

// runBlock is a run with its steps, and the keys that start its pipeline.
func (v view) runBlock(r run, number, x, w int, now time.Time) []line {
	_, ink := runWords(r, now)
	words := map[string]string{"passed": "done " + ago(r.ended(), now), "queued": "waits", "needs_input": "waits for you", "running": "at work"}[r.state()]
	if words == "" {
		words, _ = runWords(r, now)
	}
	n := strconv.Itoa(number)
	out := []line{heading(x+len(n)+2, w-len(n)-2, strings.ToUpper(r.pipeline()), ink, words)}
	out[0].Cells = append(out[0].Cells, cell{x: x, w: len(n), text: n, ink: ink, bold: true})
	out = append(out, v.b.stepLines(r, x+indent, w-indent, now)...)
	if why := strings.TrimSpace(r.record().StringProp("summary")); r.state() != "passed" && why != "" {
		if r.state() == "queued" {
			why, _ = runWords(r, now)
		}
		out = append(out, line{})
		out = append(out, wrapped(upper(clean(why)), x+indent, w-indent, ink)...)
	}
	if number > 1 { // the run itself is over; what follows can be started again by hand
		if keys := startKeys(v.s, r.record().StringProp("pipelineId")); len(keys) > 0 {
			out = append(out, line{})
			for _, k := range keys {
				keyW := render.StringWidth(k.key)
				out = append(out, line{Cells: []cell{
					{x: x + indent, w: keyW, text: k.key, bold: true},
					{x: x + indent + keyW + 2, w: w - indent - keyW - 2, text: upper(k.label), bold: true},
				}}.on(x+indent-1, w-indent+1, target{onKey, k.id}))
			}
		}
	}
	return append(out, line{})
}

// madeLines lists the records of the noun that the queue names, with the columns of that noun.
func (v view) madeLines(r run) []line {
	kind := r.makes()
	if kind == "" {
		return nil
	}
	var schema domain.NounSchema
	for _, n := range v.s.Schemas() {
		if n.Kind == kind {
			schema = n
		}
	}
	var recs []domain.Record
	for _, m := range v.b.records() {
		if m.Kind == kind {
			recs = append(recs, m)
		}
	}
	if schema.Kind == "" || len(recs) == 0 {
		return nil
	}
	slices.SortStableFunc(recs, func(a, b domain.Record) int { return b.CreatedAt.Compare(a.CreatedAt) })
	all := len(recs)
	recs = recs[:min(all, madeRows)]
	w := v.inner()
	names := schema.Columns
	if len(names) == 0 {
		names = []string{schema.EffectiveLabelProp()}
	}
	values := make([][]string, len(recs))
	var cols []list.Column
	room := w - indent
	for c, name := range names {
		col := list.Column{ID: name, Head: strings.ToUpper(fieldNames(v.s, kind)(name))}
		texts := []string{col.Head}
		for i, m := range recs {
			values[i] = append(values[i], v.valueOf(m, schema, name))
			texts = append(texts, values[i][c])
		}
		col.W = widest(32, texts...)
		if room < col.W && c > 0 {
			break
		}
		room -= col.W + 2
		cols = append(cols, col)
	}
	fit := list.FitColumns(margin+indent, w-indent, cols)
	out := []line{{}, heading(margin, w, strings.ToUpper(schema.Plural), "cyan", strconv.Itoa(all))}
	heads := map[string]cell{}
	for _, c := range fit {
		heads[c.ID] = cell{text: c.Head, ink: "muted"}
	}
	out = append(out, row(fit, heads))
	for i, m := range recs {
		cells := map[string]cell{}
		for c, col := range fit {
			ink := "dim"
			if c == 0 {
				ink = "text"
			}
			cells[col.ID] = cell{text: values[i][c], ink: ink, bold: m.StringProp("runId") == r.id()}
		}
		out = append(out, row(fit, cells).on(margin-1, w+2, target{onMade, m.Kind + "/" + m.ID}))
	}
	return out
}

// valueOf is a property as people read it. A time is how long ago it was.
func (v view) valueOf(m domain.Record, schema domain.NounSchema, name string) string {
	if spec, _ := schema.PropertySpec(name); spec.Type == domain.PropDateTime {
		if t, err := time.Parse(time.RFC3339Nano, m.StringProp(name)); err == nil {
			return domain.AgeSince(t, v.s.Now()) + " ago"
		}
	}
	return short(clean(v.s.Text(m, name)))
}
