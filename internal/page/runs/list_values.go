package runs

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"github.com/mattn/go-runewidth"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/dispatched"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/value"
)

const (
	ageW      = 4
	countW    = 5
	wideW     = 110
	labelledW = 9
	labelW    = 15
)

var (
	text  = declarative.Text
	toned = declarative.Toned
	flag  = declarative.Flag

	stateLooks = map[state][2]string{
		failed: {"✗", "crimson"}, lost: {"?", "orange"}, asking: {"?", "orange"}, stuck: {"?", "orange"},
		paused: {"‖", "orange"}, working: {"●", "amber"}, queued: {"◷", "blue"}, done: {"✓", "emerald"}, stopped: {"–", "zinc"},
	}
)

func lookTone(st state) (string, string) {
	if l, ok := stateLooks[st]; ok {
		return l[0], l[1]
	}
	return "○", "muted"
}

func (r run) stepLookTone(st page.StepResult) (string, string) {
	switch st.Status {
	case "passed":
		return lookTone(done)
	case "failed":
		return lookTone(failed)
	case "cancelled":
		return lookTone(stopped)
	case "running", "needs_input":
		return lookTone(r.st)
	}
	return lookTone("")
}

func whoTone(kind string, you bool) string {
	switch kindOf(kind) {
	case kindAgent:
		return "violet"
	case kindCommand:
		return "blue"
	case kindMabuchii:
		return "emerald"
	}
	if you {
		return "amber"
	}
	return "cyan"
}

func (p *Page) wide() bool         { return p.lastW >= wideW }
func (p *Page) isTall(l line) bool { return !p.wide() && l.id() != string(earlier) && l.depth() == 0 }

func columns(w int, grouped bool) (name, pipe, bar int) {
	switch {
	case w < wideW-4 && grouped:
		return max(16, (w-10)*4/5), max(8, (w-10)/5-2), 16
	case w < wideW-4:
		return max(16, (w-10)*3/5), max(8, (w-10)*2/5-2), 16
	case grouped:
		return w * 40 / 100, w * 12 / 100, max(15, w*12/100)
	}
	return w * 26 / 100, w * 14 / 100, max(15, w*12/100)
}

type segSpec struct {
	rune, tone string
	bold       bool
}

func barSpecs(steps []page.StepResult, look func(page.StepResult) (string, string)) []segSpec {
	out := make([]segSpec, len(steps))
	for i, st := range steps {
		if st.Status == "pending" {
			out[i] = segSpec{"─", "muted", false}
		} else {
			_, tone := look(st)
			out[i] = segSpec{"━", tone, true}
		}
	}
	return out
}

func squeezeSpecs(bar []segSpec, w int) []segSpec {
	n := len(bar)
	if n <= w || w <= 0 {
		return bar
	}
	out := make([]segSpec, w)
	for i := range out {
		from, to := i*n/w, (i+1)*n/w
		out[i] = bar[from]
		for _, seg := range bar[from:to] {
			if seg.rune == "━" {
				out[i] = seg
			}
		}
	}
	return out
}

func barWords(bar []segSpec, barW, unit int, useGap bool) []declarative.Word {
	if barW <= 0 || len(bar) == 0 {
		return nil
	}
	if unit <= 0 {
		unit, useGap = render.SegmentUnit(len(bar), barW)
	}
	var out []declarative.Word
	for i, cx := 0, 0; i < len(bar) && cx < barW; i++ {
		sw := min(unit, barW-cx)
		out = append(out, declarative.Word{Text: strings.Repeat(bar[i].rune, sw), Tone: bar[i].tone, Bold: bar[i].bold, Cut: true})
		cx += sw
		if useGap && i < len(bar)-1 && cx < barW {
			out = append(out, declarative.Word{Text: " ", Cut: true})
			cx++
		}
	}
	return out
}

func padLines(n int) string {
	if n <= 1 {
		return ""
	}
	return strings.Repeat("\n", n-1)
}

func (p *Page) readList(s page.Snapshot) declarative.Reading {
	rows := p.data.rows()
	w, _ := p.listHost.Size()
	contentW := max(30, cmp.Or(w, max(40, p.lastW))-4)
	nameW, pipeW, barW := columns(contentW, p.data.grouped())
	treeNameCol := min(34, (contentW-24)*2/5) + 5

	values := func() []value.Field {
		counts := []struct {
			n    int
			word string
		}{{p.data.count(needsYou), "need you"}, {p.data.count(atWork), "at work"}, {p.data.count(today), "done today"}}
		var head []declarative.Word
		for i, part := range counts {
			tone, bold := "dim", false
			if i == 0 && part.n > 0 {
				tone, bold = "orange", true
			}
			if i == 0 && part.n == 1 {
				part.word = "needs you"
			}
			if i > 0 {
				head = append(head, declarative.Word{Text: " · ", Tone: "muted", Cut: true})
			}
			head = append(head, declarative.Word{Text: fmt.Sprintf("%d %s", part.n, part.word), Tone: tone, Bold: bold, Cut: true})
		}
		if n := p.data.bundled(needsYou, atWork, today); n > 0 {
			head = append(head,
				declarative.Word{Text: " · ", Tone: "muted", Cut: true},
				declarative.Word{Text: plural(n, "run", "runs") + " in them", Tone: "muted", Cut: true},
			)
		}
		emptyText := "There is no pipeline yet. n makes the first one."
		if s.Search() != "" {
			emptyText = "Nothing has “" + s.Search() + "” in it."
		}
		hint := page.JoinHints(page.Hint("new pipeline", page.ActionKey(s, "record.create", "n")), findHint(s))
		if l, ok := p.current(); ok {
			hint = p.listHint(l, s)
		}
		return []value.Field{
			declarative.Words("head", head...), text("emptyText", emptyText), text("hint", hint),
			{Name: "nameW", Value: value.IntOf(nameW)}, {Name: "pipeW", Value: value.IntOf(pipeW)},
			{Name: "barW", Value: value.IntOf(barW)}, {Name: "treeNameCol", Value: value.IntOf(treeNameCol)},
		}
	}

	lines := make([]declarative.Line, len(rows))
	for i, l := range rows {
		row, tall := l, p.isTall(l)
		h := 1
		if tall {
			h = 2
		}
		rec, marked := lineRecord(row)
		lines[i] = declarative.Line{
			Key: row.id(), Section: string(row.section()), Heading: row.section() != earlier,
			Height: h, Record: rec,
			Values: func() []value.Field {
				more := fmt.Sprint(p.data.count(row.section()))
				if row.section() == today && p.data.grouped() {
					more += "  one row for each version"
				}
				base := []value.Field{
					text("secMore", more), flag("marked", marked), flag("starred", rec.BoolProp("starred")),
					flag("tall", tall),
				}
				if idx, ok := row.ofStep(); ok {
					return append(base, p.stepRowValues(row, idx, treeNameCol, s)...)
				}
				if row.depth() > 0 {
					return append(base, p.insideValues(row, treeNameCol)...)
				}
				_, isRun := row.ofRun()
				target, isPipe := row.ofPipe()
				_, isGroup := row.ofBundle()
				if !isRun && !isPipe && !isGroup {
					fold := "▸"
					if p.open[string(earlier)] || s.Search() != "" {
						fold = "▾"
					}
					return append(base, text("kind", "earlier"), text("earlierTitle", fold+" EARLIER"), text("away", p.data.away()))
				}
				dotsW := 0
				if marked {
					dotsW = max(0, nameW-page.DrawRightDots(p.ruler, 10, nameW, -1, rec, 0, render.Palette{}, s))
				}
				if isPipe {
					fold := "▸"
					if p.open[row.id()] {
						fold = "▾"
					}
					on := "works on a task"
					if target.worksOn() != "" {
						on = "works on " + target.worksOn()
					}
					if !tall {
						on = runewidth.Truncate(on, pipeW, "…")
					}
					what := cmp.Or(oneLine(target.record().StringProp("description")), "It has "+plural(len(target.steps()), "step", "steps"))
					return append(base,
						text("kind", "pipe"), text("fold", fold),
						text("title", runewidth.Truncate(target.name(), max(6, nameW-dotsW), "…")),
						text("on", on), text("what", what),
					)
				}
				v := rowOf(row, p.data)
				if g, ok := row.ofBundle(); ok && g.whole() && v.runsWell() {
					if part, ok := g.singlePart(); ok {
						width := contentW - nameW - pipeW - barW - 21
						if tall {
							width = contentW - barW - 12
						}
						v = v.saying(v.partSentence(s, part, width))
					}
				}
				if g, ok := row.ofBundle(); ok && g.isGroup() {
					v = v.folded(p.open[row.id()])
				}
				return append(base, v.values(rowLayout{
					nameW: nameW - dotsW, pipeW: pipeW, barW: barW, segments: p.data.segments(), tall: tall,
					grouped: p.data.grouped(), bundled: isGroup, urgent: row.section() == needsYou, now: s.Now(),
				})...)
			},
		}
	}
	return declarative.Reading{Values: values, Lines: lines}
}

func (p *Page) insideValues(l line, treeNameCol int) []value.Field {
	g := l.within()
	var name, doer, what string
	var st state
	var ran time.Duration
	fold := ""
	if r, ok := l.ofRun(); ok {
		name, doer, what, st = g.inside(r)
		if ran = r.took(); l.depth() > 1 {
			name = what
			if what = ""; st != done {
				what = r.sentence()
			}
		}
	} else {
		name, doer, what, st, ran = g.insideReady()
		if fold = " ▸"; p.open[l.id()] {
			fold = " ▾"
		}
	}
	sign, signTone := lookTone(st)
	arms := l.arms()
	return []value.Field{
		text("kind", "inside"), text("arm", arms), toned("sign", sign, signTone),
		text("name", runewidth.Truncate(name+fold, max(4, treeNameCol-render.StringWidth(arms)-3), "…")),
		toned("doer", doer, "violet"), text("what", what), text("long", fmt.Sprintf("%8s", took(ran))),
	}
}

func (p *Page) stepRowValues(l line, idx, treeNameCol int, s page.Snapshot) []value.Field {
	arms := l.arms()
	nameW := max(4, treeNameCol-render.StringWidth(arms)-3)
	if r, ok := l.stepOwnerRun(); ok && idx >= 0 && idx < len(r.parts()) {
		part := r.parts()[idx]
		sign, signTone := r.stepLookTone(part)
		doer := r.whoDoes(idx)
		return []value.Field{
			text("kind", "inside"), text("arm", arms), toned("sign", sign, signTone),
			text("name", runewidth.Truncate(stepName(part.Name), nameW, "…")),
			toned("doer", doer, whoTone(part.Kind, doer == "you")),
			text("what", r.came(idx)), text("long", fmt.Sprintf("%8s", took(r.ranFor(idx)))),
		}
	}
	if target, ok := l.stepOwnerPipe(); ok && idx >= 0 && idx < len(target.steps()) {
		st := target.steps()[idx]
		what := oneLine(readable(cmp.Or(st.Prompt, st.Command), ""))
		switch kind := kindOf(st.Kind); {
		case kind == kindMabuchii:
			what = mabuchiiDoes(st.Action, st.Args, s)
		case kind == kindGate && asksOwner(st.Expect):
			what = "waits until you say that it is good"
		case kind == kindGate:
			what = "looks for “" + st.Expect + "”"
		}
		doer := who(st.Kind, st.Harness, st.Expect)
		return []value.Field{
			text("kind", "inside"), text("arm", arms), toned("sign", "○", "muted"),
			text("name", runewidth.Truncate(stepName(st.Name), nameW, "…")),
			toned("doer", doer, whoTone(st.Kind, asksOwner(st.Expect))),
			text("what", what), text("long", ""),
		}
	}
	return []value.Field{text("kind", "inside"), text("arm", arms), text("name", "")}
}

func lineRecord(l line) (domain.Record, bool) {
	if r, ok := l.ofRun(); ok {
		return r.record(), true
	}
	if r, ok := l.stepOwnerRun(); ok {
		return r.record(), true
	}
	if g, ok := l.ofBundle(); ok {
		return g.meta().Record, true
	}
	if target, ok := l.ofPipe(); ok {
		return target.record(), true
	}
	if target, ok := l.stepOwnerPipe(); ok {
		return target.record(), true
	}
	return domain.Record{}, false
}

type rowView struct {
	st                      state
	label, name, kind, says string
	steps                   []page.StepResult
	stepLook                func(page.StepResult) (string, string)
	tookNothing             bool
	passed                  int
	last                    time.Time
}

// rowLayout is the room that a row has and how the list shows it.
type rowLayout struct {
	nameW, pipeW, barW, segments   int
	tall, grouped, bundled, urgent bool
	now                            time.Time
}

// runsWell is true for what is done or at work.
func (v rowView) runsWell() bool { return v.st == done || v.st == working }

func (v rowView) saying(says string) rowView {
	v.says = says
	return v
}

func (v rowView) folded(open bool) rowView {
	v.name = dispatched.FoldPrefix(open) + v.name
	return v
}

func (v rowView) values(at rowLayout) []value.Field {
	sign, signTone := lookTone(v.st)
	unit, useGap := render.SegmentUnit(at.segments, at.barW)
	bar := barSpecs(v.steps, v.stepLook)
	if at.grouped {
		bar = squeezeSpecs(bar, at.barW)
		unit, useGap = render.SegmentUnit(len(bar), at.barW)
	}
	cnt := ""
	if len(v.steps) > 0 || !at.bundled {
		cnt = fmt.Sprintf("%*s", countW, fmt.Sprintf("%d/%d", v.passed, len(v.steps)))
	}
	sayTone := "dim"
	if at.urgent || at.bundled && v.st == working {
		sayTone = signTone
	}
	titleW := max(6, at.nameW)
	if v.label != "" {
		titleW = max(6, at.nameW-labelledW-1)
	}
	pipeVal := v.kind
	if !at.tall {
		pipeVal = runewidth.Truncate(pipeVal, at.pipeW, "…")
	}
	return []value.Field{
		text("kind", "run"), flag("tookNothing", v.tookNothing), toned("sign", sign, signTone),
		flag("hasLabel", v.label != ""), text("label", runewidth.Truncate(v.label, labelledW, "…")),
		text("title", runewidth.Truncate(v.name, titleW, "…")), text("pipe", pipeVal),
		declarative.Words("bar", barWords(bar, at.barW, unit, useGap)...),
		text("count", cnt), toned("says", v.says, sayTone),
		text("age", fmt.Sprintf("%*s", ageW, domain.AgeSince(v.last, at.now))),
	}
}

// Leave room for progress even when the branch or lane has a long name.
func (v rowView) partSentence(s page.Snapshot, part domain.Record, width int) string {
	branch := part.StringProp("branch")
	laneName := ""
	if id := part.StringProp("laneId"); id != "" {
		if lane, ok := s.Record(domain.Ref{Kind: "lane", ID: id}); ok && lane.Title() != id {
			laneName = oneLine(lane.Title())
		}
	}
	if branch == v.name {
		branch = ""
	}
	if laneName == v.name {
		laneName = ""
	}
	if width < 1 || branch == "" && laneName == "" {
		return v.says
	}
	var fields []string
	cell := max(1, (width-6)/3)
	for _, text := range []string{branch, laneName} {
		if text != "" {
			text = runewidth.Truncate(text, cell, "…")
			fields = append(fields, text+strings.Repeat(" ", max(0, cell-runewidth.StringWidth(text))))
		}
	}
	return strings.Join(append(fields, v.says), " · ")
}

func rowOf(l line, b board) rowView {
	g, isGroup := l.ofBundle()
	r, _ := l.ofRun()
	if isGroup {
		r, _ = g.main()
	}
	v := rowView{tookNothing: !isGroup && r.tookNothing(), st: r.state(), name: r.name(), kind: r.pipeline(), says: r.sentence(), steps: r.parts(), stepLook: r.stepLookTone, passed: r.passed(), last: r.last()}
	if b.grouped() {
		progress := b.progress(r)
		v.steps = progress.Steps()
		if isGroup {
			v.tookNothing = g.tookNothing()
			m := g.meta()
			v.st, v.label, v.name, v.kind, v.says, v.last = g.state(), m.Label, m.Name, m.Kind, g.sentence(progress), g.last()
		}
	}
	return v
}

// keysPage names the page to the live keymap.
const keysPage = "pipelines"

func commandKey(s page.Snapshot, command, fallback string) string {
	return page.CommandKey(s, keysPage, command, 0, fallback)
}

func findHint(s page.Snapshot) string {
	return page.Hint("find", page.ActionKey(s, "ui.search.open", "/"))
}

func (p *Page) listHint(l line, s page.Snapshot) string {
	hint := func(label, command, fallback string) string {
		return page.Hint(label, commandKey(s, command, fallback))
	}
	space := func(label string) string { return hint(label, "space", "space") }
	if _, ok := l.ofStep(); ok {
		return page.JoinHints(hint("inspect step", "activate", "enter"), space("close steps"),
			page.Hint("parent", page.MotionKey(s, "column", -1, "h")), findHint(s))
	}
	fold := space("its steps")
	if p.open[l.id()] {
		fold = space("close")
	}
	create := page.Hint("new", page.ActionKey(s, "record.create", "n"))
	away := page.Hint("put away", page.ActionKey(s, "record.delete", "d"))
	if g, ok := p.onBundle(); ok {
		if !p.open[l.id()] {
			fold = space("its runs")
		}
		out := hint("open it", "activate", "enter")
		if l.isSet() {
			out = ""
		}
		out = page.JoinHints(out, fold)
		if !l.isSet() && g.state() == working {
			out = page.JoinHints(out, hint("its agent", "agent", "v"), hint("pause", "pause", "P"), hint("stop", "stop", "x"))
		}
		return page.JoinHints(out, findHint(s))
	}
	if r, ok := l.ofRun(); ok {
		out := page.JoinHints(hint("open", "activate", "enter"), fold)
		switch r.state() {
		case asking:
			out = page.JoinHints(out, hint("it is good", "yes", "a"))
		case stuck:
			if r.mayNotStart() {
				out = page.JoinHints(out, hint("go on without this step", "yes", "a"))
			} else {
				out = page.JoinHints(out, hint("answer the agent", "agent", "v"))
			}
		case paused:
			out = page.JoinHints(out, hint("go on", "pause", "P"))
		case working, queued:
			out = page.JoinHints(out, hint("its agent", "agent", "v"), hint("pause", "pause", "P"))
		}
		if r.live() {
			out = page.JoinHints(out, hint("stop", "stop", "x"))
		} else {
			out = page.JoinHints(out, hint("run again", "again", "r"), away)
		}
		return page.JoinHints(out, hint("change", "change", "e"), create, findHint(s))
	}
	if _, ok := l.ofPipe(); ok {
		return page.JoinHints(hint("change it", "activate", "enter"), fold, hint("start it", "again", "r"), create, away, findHint(s))
	}
	return hint("show or fold them", "activate", "enter")
}
