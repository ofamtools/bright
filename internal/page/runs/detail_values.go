package runs

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"

	"github.com/mattn/go-runewidth"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/value"
)

// drawSubHost draws a part of the page. With a line in focus it scrolls from the top, and only as far as
// that line needs; -1 leaves the cursor of the host where it is.
func drawSubHost(at declarative.Place, host *declarative.Host, rect render.Rect, focusIdx int) {
	if rect.W <= 0 || rect.H <= 0 {
		return
	}
	sub := at.Canvas
	sub.Area = rect
	host.Do(page.Settle{W: rect.W, H: rect.H}, at.Snapshot)
	if focusIdx >= 0 {
		host.Do(page.Select{Index: 0}, at.Snapshot)
		host.Do(page.Select{Index: focusIdx}, at.Snapshot)
	}
	host.Draw(sub, at.Snapshot)
}

func (p *Page) readRunView(s page.Snapshot) declarative.Reading {
	r, ok := p.onRun()
	if !ok {
		return declarative.Reading{}
	}
	_, stTone := lookTone(r.state())
	standing := r.standing()
	if !r.live() && r.state() != lost {
		standing += ", " + long(s.Now().Sub(r.last())) + " ago"
	}
	dotRows := max(1, dotstrip.RecordRows(r.record(), s))
	enter := commandKey(s, "activate", "enter")
	said := page.Hint("all it said", enter)
	hint := page.JoinHints(said, page.Hint("what now", commandKey(s, "focus", "tab")))
	if p.side == sideRight {
		hint = page.JoinHints(page.Hint("does what is marked", enter),
			page.Hint("steps", commandKey(s, "focus", "tab")), page.Hint("all it said", commandKey(s, "output", "o")))
	} else if len(r.choices()) == 0 {
		hint = said
	}
	if r.agentOpen() {
		hint = page.JoinHints(hint, page.Hint("its agent", commandKey(s, "agent", "v")))
	}
	if r.live() {
		hint = page.JoinHints(hint, page.Hint("pause", commandKey(s, "pause", "P")), page.Hint("stop", commandKey(s, "stop", "x")))
	}
	hint = page.JoinHints(hint, page.Hint("change the pipeline", commandKey(s, "change", "e")), page.Hint("back", "esc"))
	return declarative.Reading{Values: func() []value.Field {
		return []value.Field{
			text("runName", r.name()), flag("hasPipe", r.pipeline() != ""), text("pipeName", r.pipeline()),
			toned("standing", standing, stTone), text("origin", r.origin(s)),
			text("dotsPad", padLines(dotRows)), text("hint", hint),
		}
	}}
}

func (p *Page) drawRunBody(at declarative.Place) {
	r, ok := p.onRun()
	if !ok {
		return
	}
	x, y, w, h := at.Rect.X, at.Rect.Y, at.Rect.W, at.Rect.H
	left := render.Rect{X: x - 1, Y: y, W: w*42/100 + 1, H: h}
	right := render.Rect{X: x + w*42/100 + 2, Y: y, W: w - w*42/100 - 2, H: h}
	if !p.wide() {
		lh := min(len(r.parts())+1, max(4, h/3))
		left, right = render.Rect{X: x - 1, Y: y, W: w + 1, H: lh}, render.Rect{X: x - 1, Y: y + lh + 1, W: w + 1, H: max(1, h-lh-1)}
	}
	drawSubHost(at, p.runStepsHost, left, -1)
	if len(r.parts()) > 0 {
		focusIdx := 0
		if p.side == sideRight {
			p.runSideHost.Do(page.Settle{W: right.W, H: right.H}, at.Snapshot) // its lines depend on the room
			if p.runSideHost.Focus(choiceKey(p.marked)) {
				focusIdx, _ = p.runSideHost.Current()
			}
		}
		drawSubHost(at, p.runSideHost, right, focusIdx)
	}
}

func choiceKey(i int) string { return fmt.Sprintf("choice-%d", i) }

func (p *Page) readRunSteps(_ page.Snapshot) declarative.Reading {
	r, ok := p.onRun()
	if !ok {
		return declarative.Reading{}
	}
	parts := r.parts()
	lines := make([]declarative.Line, len(parts))
	for i := range parts {
		idx := i
		lines[i] = declarative.Line{
			Key: strconv.Itoa(idx),
			Values: func() []value.Field {
				sign, stTone := r.stepLookTone(parts[idx])
				doer := r.whoDoes(idx)
				return []value.Field{
					toned("sign", sign, stTone), text("name", stepName(parts[idx].Name)),
					toned("doer", doer, whoTone(parts[idx].Kind, doer == "you")),
					text("long", fmt.Sprintf("%8s", took(r.ranFor(idx)))),
				}
			},
		}
	}
	return declarative.Reading{
		Values: func() []value.Field {
			return []value.Field{text("stepCount", fmt.Sprint(len(parts))), flag("activeSide", p.side == sideSteps)}
		},
		Lines: lines,
	}
}

func (p *Page) readRunSide(s page.Snapshot) declarative.Reading {
	r, ok := p.onRun()
	if !ok || len(r.parts()) == 0 {
		return declarative.Reading{}
	}
	w, h := p.runSideHost.Size()
	w, i := max(20, w-1), p.partIdx(r)
	var lines []declarative.Line
	add := func(fields ...value.Field) {
		lines = append(lines, declarative.Line{Key: fmt.Sprintf("rs-%d", len(lines)), Values: func() []value.Field { return fields }})
	}
	addHead := func(title, more string) {
		add(text("kind", "head"), text("title", title), flag("hasMore", more != ""), text("more", more))
	}
	addLabel := func(lbl, val string, most int) {
		for k, line := range wrapCapped(val, max(8, w-labelW-1), most) {
			l := ""
			if k == 0 {
				l = lbl
			}
			add(text("kind", "label"), text("label", l), text("text", line))
		}
	}
	if i == r.at() {
		if head, whyLines := whySection(r); head != "" {
			addHead(head, "")
			most, n := 8, 0
			if h > 0 && h < 16 {
				most = 3
			}
			for _, wl := range whyLines {
				tone := "text"
				if strings.HasPrefix(wl, "✗ ") {
					tone = "crimson"
				} else if strings.HasPrefix(wl, "  ") {
					tone = "dim"
				}
				for _, seg := range render.Wrap(wl, w) {
					if strings.HasPrefix(wl, "  ") {
						seg = "  " + seg
					}
					if n++; n <= most {
						add(text("kind", "text"), toned("text", seg, tone))
					}
				}
			}
			add(text("kind", "blank"))
		}
		if choices := r.choices(); len(choices) > 0 {
			addHead("WHAT NOW", "")
			nameW := 0
			for _, ch := range choices {
				nameW = max(nameW, render.StringWidth(ch.label()))
			}
			for k, ch := range choices {
				add(text("kind", "choice"), flag("sel", p.side == sideRight && k == p.marked), text("choiceIdx", strconv.Itoa(k)),
					value.Field{Name: "choiceW", Value: value.IntOf(nameW)}, text("label", ch.label()), text("text", ch.text()))
				lines[len(lines)-1].Key = choiceKey(k)
			}
			add(text("kind", "blank"))
		}
	}
	if more, checkLines := r.howItGoes(s, i); len(checkLines) > 0 {
		addHead("HOW IT GOES", more)
		for _, cl := range checkLines {
			addLabel(cl[0], cl[1], 3)
		}
		add(text("kind", "blank"))
	}
	if i != r.at() || r.state() != failed {
		part, plan, parts := r.part(i), r.planned(i), r.parts()
		taskTitle := r.record().StringProp("taskTitle")
		addHead(fmt.Sprintf("STEP %d", i+1), stepName(part.Name))
		switch kind := kindOf(part.Kind); {
		case plan.Name == "":
			addLabel("Since then", "The pipeline was changed. It no longer has this step.", 2)
		case kind == kindAgent:
			addLabel("Told to", readable(plan.Prompt, taskTitle), 6)
			addLabel("Done when", "it says so", 1)
		case kind == kindCommand:
			addLabel("Command", plan.Command, 3)
			addLabel("Done when", "it ends without an error", 1)
		case kind == kindMabuchii:
			addLabel("Mabuchii", mabuchiiDoes(plan.Action, plan.Args, s), 2)
		case asksOwner(plan.Expect):
			if plan.Prompt != "" {
				addLabel("You look at", readable(plan.Prompt, taskTitle), 5)
			}
			addLabel("Waits for", "you to say that it is good", 1)
		default:
			addLabel("Looks for", "“"+plan.Expect+"” in what came out before", 2)
		}
		if part.Attempts > 1 {
			addLabel("Tries", fmt.Sprintf("this is try %d", part.Attempts), 1)
		}
		if i+1 < len(parts) {
			addLabel("Then", stepName(parts[i+1].Name)+", by "+r.whoDoes(i+1), 1)
		} else {
			addLabel("Then", "the run is done", 1)
		}
		add(text("kind", "blank"))
	}
	if last, all := p.out.tail(8); p.out.step() == i && all > 0 {
		addHead("LAST LINES", page.JoinHints(fmt.Sprintf("%d of %d", len(last), all), page.Hint("shows all", commandKey(s, "output", "o"))))
		for _, tl := range last {
			add(text("kind", "text"), toned("text", tl, "dim"))
		}
	}
	return declarative.Reading{Lines: lines}
}

func whySection(r run) (string, []string) {
	switch r.state() {
	case failed:
		return "WHY IT STOPPED", r.why().full()
	case lost:
		return "WHY IT IS HERE", []string{
			"Nothing has come from it for " + long(r.silence()) + ", and Mabuchii does not follow it any more.",
			"That happens when Mabuchii is closed or started again during a run.",
		}
	case stuck:
		return "WHAT IT WAITS FOR", []string{r.sentence() + "."}
	}
	return "", nil
}

func wrapCapped(val string, w, most int) []string {
	w = max(4, w)
	lines := render.Wrap(val, w)
	if len(lines) > most {
		lines = lines[:most]
		lines[most-1] = runewidth.Truncate(lines[most-1]+" …", w, "…")
	}
	return lines
}

func (p *Page) readOutput(s page.Snapshot) declarative.Reading {
	r, ok := p.onRun()
	if !ok || p.out.step() >= len(r.parts()) {
		return declarative.Reading{}
	}
	wrapped, hint := p.out.wrapped(), page.Hint("back", "esc")
	if len(wrapped) > 0 {
		hint = page.JoinHints(
			page.HintWith(" ", "scroll", page.MotionKey(s, "row", 1, "j"), page.MotionKey(s, "row", -1, "k")),
			page.Hint("first", page.MotionKey(s, "first", 1, "gg")),
			page.Hint("last", page.MotionKey(s, "last", 1, "G")), hint)
	}
	lines := make([]declarative.Line, len(wrapped))
	for i, l := range wrapped {
		lineText, tone := l, "dim"
		if failedTest.MatchString(lineText) {
			tone = "crimson"
		}
		lines[i] = declarative.Line{Key: fmt.Sprintf("o-%d", i), Values: func() []value.Field { return []value.Field{toned("line", lineText, tone)} }}
	}
	return declarative.Reading{
		Values: func() []value.Field {
			return []value.Field{text("stepName", stepName(r.part(p.out.step()).Name)), text("runName", r.name()), text("lineCount", plural(len(p.out.all()), "line", "lines")), text("hint", hint)}
		},
		Lines: lines,
	}
}

func settingHeight(set setting, valueW int) int {
	opts := set.options()
	if len(opts) == 0 {
		return 1
	}
	x, lines := 0, 1
	for _, o := range opts {
		ow := min(render.StringWidth(o.name())+2, max(1, valueW))
		if x > 0 && x+ow > valueW {
			x, lines = 0, lines+1
		}
		x += ow + 1
	}
	return lines
}

func settingLine(set setting, index int, focused bool, optAt int, kind string, valueW int) declarative.Line {
	opts := set.options()
	return declarative.Line{
		Key: fmt.Sprintf("%s-%d", kind, index), Height: settingHeight(set, valueW),
		Values: func() []value.Field {
			out := []value.Field{text("kind", "set"), flag("sel", focused), text("hitKey", fmt.Sprintf("%s:%d", kind, index)), text("label", set.name()), flag("hasOpts", len(opts) > 0), text("val", set.value())}
			at := -1
			if focused {
				if at = optAt; at < 0 {
					at = set.chosen()
				}
			}
			for i, o := range opts {
				if i >= 5 {
					break
				}
				prefix := fmt.Sprintf("o%d", i)
				out = append(out, text(prefix, " "+o.name()+" "), flag(prefix+"on", i == set.chosen()), flag(prefix+"mark", i == at), text(prefix+"hit", fmt.Sprintf("%s:%d:%d", kind, index, i+1)))
			}
			return out
		},
	}
}

func (p *Page) readChange(s page.Snapshot) declarative.Reading {
	e := p.edit
	contentW := max(20, p.lastW-4)
	storyLines := wrapCapped(e.story(s), min(contentW, 150), max(2, p.lastH/6))
	headH := 0
	for _, set := range e.head() {
		headH += settingHeight(set, max(10, contentW-labelW-2))
	}
	return declarative.Reading{Values: func() []value.Field {
		return []value.Field{text("pipeName", e.target().name()), text("story", strings.Join(storyLines, "\n")), text("headPad", padLines(headH)), text("starts", starts(e.pipeline(), s)), text("hint", p.changeHint(s))}
	}}
}

func (p *Page) readChangeHead(_ page.Snapshot) declarative.Reading {
	e := p.edit
	w, _ := p.changeHeadHost.Size()
	valueW, leftAt := max(10, cmp.Or(w, p.lastW-3)-labelW-3), e.leftAt()
	lines := make([]declarative.Line, 0, len(e.head()))
	for i, set := range e.head() {
		lines = append(lines, settingLine(set, i, !e.onRight() && leftAt == i, e.option(), "left", valueW))
	}
	return declarative.Reading{Lines: lines}
}

func (p *Page) drawChangeHead(at declarative.Place) { drawSubHost(at, p.changeHeadHost, at.Rect, -1) }

func (p *Page) drawChangeBody(at declarative.Place) {
	e := p.edit
	x, y, w, h := at.Rect.X, at.Rect.Y, at.Rect.W, at.Rect.H
	left := render.Rect{X: x, Y: y, W: (w-1)*36/100 + 1, H: h}
	right := render.Rect{X: x + (w-1)*36/100 + 3, Y: y, W: w - (w-1)*36/100 - 3, H: h}
	if !p.wide() {
		lh := min(len(e.steps())+2, max(4, h*2/5))
		left, right = render.Rect{X: x, Y: y, W: w, H: lh}, render.Rect{X: x, Y: y + lh + 1, W: w, H: max(1, h-lh-1)}
	}
	drawSubHost(at, p.changeStepsHost, left, max(0, e.leftAt()-len(e.head())))
	sideFocus := 0
	if e.onRight() {
		r, _ := e.cursor()
		sideFocus = r + 1
	}
	drawSubHost(at, p.changeSideHost, right, sideFocus)
}

func (p *Page) readChangeSteps(_ page.Snapshot) declarative.Reading {
	e := p.edit
	before, atIdx, steps := len(e.head()), e.leftAt(), e.steps()
	lines := make([]declarative.Line, 0, len(steps)+1)
	for i, step := range steps {
		idx, rec, leftIdx := i, step, before+i
		lines = append(lines, declarative.Line{
			Key: "cs-" + rec.ID,
			Values: func() []value.Field {
				doer := who(rec.StringProp("stepKind"), rec.StringProp("harness"), rec.StringProp("expect"))
				return []value.Field{
					flag("isAdd", false), flag("sel", leftIdx == atIdx && !e.onRight()), flag("dimSel", leftIdx == atIdx),
					text("leftIdx", strconv.Itoa(leftIdx)), text("num", fmt.Sprintf("%2d", idx+1)),
					flag("starred", rec.BoolProp("starred")), text("name", recordName(rec)),
					toned("doer", doer, whoTone(rec.StringProp("stepKind"), doer == "you")),
				}
			},
		})
	}
	addIdx := before + len(steps)
	lines = append(lines, declarative.Line{
		Key: "cs-add",
		Values: func() []value.Field {
			return []value.Field{flag("isAdd", true), flag("sel", addIdx == atIdx && !e.onRight()), flag("dimSel", addIdx == atIdx), text("leftIdx", strconv.Itoa(addIdx))}
		},
	})
	_, areaH := p.changeStepsHost.Size()
	vis := max(1, areaH-1)
	top := max(0, atIdx-before-vis+1)
	return declarative.Reading{
		Values: func() []value.Field {
			return []value.Field{text("stepCount", fmt.Sprint(len(steps))), flag("hasAbove", top > 0), flag("hasBelow", top+vis < len(lines))}
		},
		Lines: lines,
	}
}

func (p *Page) readChangeSide(_ page.Snapshot) declarative.Reading {
	e := p.edit
	w, _ := p.changeSideHost.Size()
	w = max(20, w-1)
	var lines []declarative.Line
	add := func(fields ...value.Field) {
		lines = append(lines, declarative.Line{Key: fmt.Sprintf("ss-%d", len(lines)), Values: func() []value.Field { return fields }})
	}
	at := e.stepAt()
	if e.writtenInside() || at < 0 {
		msg := "A step is something that an agent, a command, Mabuchii or you do. They go one after the other, and each gets what the ones before it gave."
		if e.writtenInside() {
			msg = "The steps of this pipeline are written inside it as text, so they can't be chosen here. They run as before. e opens the text."
		}
		for _, l := range render.Wrap(msg, w) {
			add(text("kind", "prose"), text("text", l))
		}
		return declarative.Reading{Lines: lines}
	}
	add(text("kind", "head"), text("title", fmt.Sprintf("STEP %d", at+1)), text("more", recordName(e.steps()[at])))
	row, _ := e.cursor()
	for i, set := range e.settings() {
		lines = append(lines, settingLine(set, i, e.onRight() && row == i, e.option(), "setting", max(10, w-labelW-2)))
	}
	add(text("kind", "blank"))
	for _, fact := range stepFacts(e.steps(), at, e.alsoIn()) {
		for k, l := range wrapCapped(fact[1], max(8, w-labelW-2), 3) {
			lbl := ""
			if k == 0 {
				lbl = fact[0]
			}
			add(text("kind", "label"), text("label", lbl), text("text", l))
		}
	}
	return declarative.Reading{Lines: lines}
}

func (p *Page) changeHint(s page.Snapshot) string {
	e := p.edit
	enter := commandKey(s, "activate", "enter")
	back := page.Hint("back", "esc")
	if set, ok := e.focused(); ok {
		out := page.Hint("changes it", enter)
		if len(set.options()) > 0 {
			out = page.JoinHints(
				page.HintWith(" ", "choices", page.MotionKey(s, "column", -1, "h"), page.MotionKey(s, "column", 1, "l")),
				page.Hint("sets", commandKey(s, "space", "space")))
		}
		if e.onRight() {
			return page.JoinHints(out, page.Hint("steps", commandKey(s, "focus", "tab")), page.Hint("back to the steps", "esc"))
		}
		return page.JoinHints(out,
			page.HintWith(" ", "down to the steps", page.MotionKey(s, "row", 1, "j"), page.MotionKey(s, "row", -1, "k")),
			page.Hint("start it", commandKey(s, "again", "r")), back)
	}
	if _, ok := e.step(); ok {
		return page.JoinHints(page.Hint("its settings", enter),
			page.Hint("add a step", commandKey(s, "add-guided", "a")),
			page.HintWith(" ", "move it", page.CommandKey(s, keysPage, "move", 1, "J"), page.CommandKey(s, keysPage, "move", -1, "K")),
			page.Hint("take it out", commandKey(s, "take-out", "d")),
			page.Hint("everything about it", page.ActionKey(s, "record.set", "e")), back)
	}
	return page.JoinHints(page.Hint("add a step", enter), page.Hint("add with every field", commandKey(s, "add", "o")), back)
}

func starts(id string, s page.Snapshot) string {
	for rec := range s.Records("schedule") {
		args, _ := rec.Props["args"].(map[string]any)
		if rec.StringProp("action") == "pipeline.run" && domain.FormatValue(args["id"]) == id {
			return "when you say so, and by the schedule “" + rec.Title() + "”"
		}
	}
	return "when you say so, with r"
}
