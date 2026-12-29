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
	case kindBright:
		return "emerald"
	}
	if you {
		return "amber"
	}
	return "cyan"
}

func (p *Page) wide() bool         { return p.lastW >= wideW }
func (p *Page) isTall(l line) bool { return !p.wide() && l.id() != string(earlier) && l.depth() == 0 }

func (p *Page) unfoldedCount(l line) int {
	if !p.open[l.id()] {
		return 0
	}
	if r, ok := l.ofRun(); ok {
		return len(r.parts())
	}
	if l.within() != nil {
		return 0
	}
	target, _ := l.ofPipe()
	return len(target.steps())
}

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
		hint := "n new pipeline · / find"
		if l, ok := p.current(); ok {
			hint = p.listHint(l)
		}
		return []value.Field{
			declarative.Words("head", head...), text("emptyText", emptyText), text("hint", hint),
			{Name: "nameW", Value: value.IntOf(nameW)}, {Name: "pipeW", Value: value.IntOf(pipeW)},
			{Name: "barW", Value: value.IntOf(barW)}, {Name: "treeNameCol", Value: value.IntOf(treeNameCol)},
		}
	}

	lines := make([]declarative.Line, len(rows))
	for i, l := range rows {
		row, tall, unfolded := l, p.isTall(l), p.unfoldedCount(l)
		h := 1
		if tall {
			h = 2
		}
		rec, marked := lineRecord(row)
		lines[i] = declarative.Line{
			Key: row.id(), Section: string(row.section()), Heading: row.section() != earlier,
			Height: h + unfolded, Record: rec,
			Values: func() []value.Field {
				more := fmt.Sprint(p.data.count(row.section()))
				if row.section() == today && p.data.grouped() {
					more += "  one row for each version"
				}
				base := []value.Field{
					text("secMore", more), flag("marked", marked), flag("starred", rec.BoolProp("starred")),
					flag("tall", tall), flag("hasUnfolded", unfolded > 0), text("unfoldedPad", padLines(unfolded)),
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
				if g, ok := row.ofBundle(); ok && g.isGroup() {
					v.name = dispatched.FoldPrefix(p.open[row.id()]) + v.name
				}
				sign, signTone := lookTone(v.st)
				unit, useGap := render.SegmentUnit(p.data.segments(), barW)
				bar := barSpecs(v.steps, v.stepLook)
				if p.data.grouped() {
					bar = squeezeSpecs(bar, barW)
					unit, useGap = render.SegmentUnit(len(bar), barW)
				}
				cnt := ""
				if len(v.steps) > 0 || !isGroup {
					cnt = fmt.Sprintf("%*s", countW, fmt.Sprintf("%d/%d", v.passed, len(v.steps)))
				}
				sayTone := "dim"
				if row.section() == needsYou || isGroup && v.st == working {
					sayTone = signTone
				}
				titleW := max(6, nameW-dotsW)
				if v.label != "" {
					titleW = max(6, nameW-labelledW-1-dotsW)
				}
				pipeVal := v.kind
				if !tall {
					pipeVal = runewidth.Truncate(pipeVal, pipeW, "…")
				}
				return append(base,
					text("kind", "run"), toned("sign", sign, signTone),
					flag("hasLabel", v.label != ""), text("label", runewidth.Truncate(v.label, labelledW, "…")),
					text("title", runewidth.Truncate(v.name, titleW, "…")), text("pipe", pipeVal),
					declarative.Words("bar", barWords(bar, barW, unit, useGap)...),
					text("count", cnt), toned("says", v.says, sayTone),
					text("age", fmt.Sprintf("%*s", ageW, domain.AgeSince(v.last, s.Now()))),
				)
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
		text("doer", doer), text("what", what), text("long", fmt.Sprintf("%8s", took(ran))),
	}
}

func lineRecord(l line) (domain.Record, bool) {
	if r, ok := l.ofRun(); ok {
		return r.record(), true
	}
	if g, ok := l.ofBundle(); ok {
		return g.meta().Record, true
	}
	if target, ok := l.ofPipe(); ok {
		return target.record(), true
	}
	return domain.Record{}, false
}

type rowView struct {
	st                      state
	label, name, kind, says string
	steps                   []page.StepResult
	stepLook                func(page.StepResult) (string, string)
	passed                  int
	last                    time.Time
}

func rowOf(l line, b board) rowView {
	g, isGroup := l.ofBundle()
	r, _ := l.ofRun()
	if isGroup {
		r, _ = g.main()
	}
	v := rowView{st: r.state(), name: r.name(), kind: r.pipeline(), says: r.sentence(), steps: r.parts(), stepLook: r.stepLookTone, passed: r.passed(), last: r.last()}
	if b.grouped() {
		progress := b.progress(r)
		v.steps = progress.Steps()
		if isGroup {
			m := g.meta()
			v.st, v.label, v.name, v.kind, v.says, v.last = g.state(), m.Label, m.Name, m.Kind, g.sentence(progress), g.last()
		}
	}
	return v
}

func (p *Page) listHint(l line) string {
	fold := "space its steps"
	if p.open[l.id()] {
		fold = "space close"
	}
	if g, ok := p.onBundle(); ok {
		if !p.open[l.id()] {
			fold = "space its runs"
		}
		out := "enter open it · "
		if l.isSet() {
			out = ""
		}
		if out += fold; !l.isSet() && g.state() == working {
			out += " · v its agent · P pause · x stop"
		}
		return out + " · / find"
	}
	if r, ok := l.ofRun(); ok {
		out := "enter open · " + fold
		switch r.state() {
		case asking:
			out += " · a it is good"
		case stuck:
			if r.mayNotStart() {
				out += " · a go on without this step"
			} else {
				out += " · v answer the agent"
			}
		case paused:
			out += " · P go on"
		case working, queued:
			out += " · v its agent · P pause"
		}
		if r.live() {
			out += " · x stop"
		} else {
			out += " · r run again · d put away"
		}
		return out + " · e change · n new · / find"
	}
	if _, ok := l.ofPipe(); ok {
		return "enter change it · " + fold + " · r start it · n new · d put away · / find"
	}
	return "enter show or fold them"
}

func (p *Page) drawUnfolded(at declarative.Place) {
	rows := p.data.rows()
	if at.Line < 0 || at.Line >= len(rows) {
		return
	}
	p.unfoldedOf = at.Line
	indent := 4 + 3*rows[at.Line].depth()
	sub := at.Canvas
	sub.Area = render.Rect{X: at.Rect.X + indent, Y: at.Rect.Y, W: max(1, at.Rect.W-indent), H: at.Rect.H}
	p.treeHost.Do(page.Settle{W: sub.Area.W, H: sub.Area.H}, at.Snapshot)
	p.treeHost.Draw(sub, at.Snapshot)
}

func (p *Page) readTreeRows(s page.Snapshot) declarative.Reading {
	rows := p.data.rows()
	if p.unfoldedOf < 0 || p.unfoldedOf >= len(rows) {
		return declarative.Reading{}
	}
	l := rows[p.unfoldedOf]
	w, _ := p.treeHost.Size()
	nameCol := min(34, max(10, (w-20)*2/5)) + 5
	r, isRun := l.ofRun()
	target, _ := l.ofPipe()
	n := p.unfoldedCount(l)
	lines := make([]declarative.Line, n)
	for i := range n {
		idx, arm := i, "├─"
		if idx == n-1 {
			arm = "└─"
		}
		lines[i] = declarative.Line{
			Key: fmt.Sprintf("u-%d", idx),
			Values: func() []value.Field {
				if isRun {
					sign, signTone := r.stepLookTone(r.parts()[idx])
					doer := r.whoDoes(idx)
					return []value.Field{
						{Name: "treeNameCol", Value: value.IntOf(nameCol)}, text("arm", arm), toned("sign", sign, signTone),
						text("name", runewidth.Truncate(stepName(r.parts()[idx].Name), max(4, nameCol-5), "…")),
						toned("doer", doer, whoTone(r.parts()[idx].Kind, doer == "you")),
						text("what", r.came(idx)), text("long", fmt.Sprintf("%8s", took(r.ranFor(idx)))),
					}
				}
				st := target.steps()[idx]
				what := oneLine(readable(cmp.Or(st.Prompt, st.Command), ""))
				switch kind := kindOf(st.Kind); {
				case kind == kindBright:
					what = brightDoes(st.Action, st.Args, s)
				case kind == kindGate && asksOwner(st.Expect):
					what = "waits until you say that it is good"
				case kind == kindGate:
					what = "looks for “" + st.Expect + "”"
				}
				doer := who(st.Kind, st.Harness, st.Expect)
				return []value.Field{
					{Name: "treeNameCol", Value: value.IntOf(nameCol)}, text("arm", arm), toned("sign", "○", "muted"),
					text("name", runewidth.Truncate(stepName(st.Name), max(4, nameCol-5), "…")),
					toned("doer", doer, whoTone(st.Kind, asksOwner(st.Expect))), text("what", what), text("long", ""),
				}
			},
		}
	}
	return declarative.Reading{Lines: lines}
}
