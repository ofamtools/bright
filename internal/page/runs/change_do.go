package runs

import (
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// mabuchiiCan are the actions to choose from for a step that Mabuchii does itself. Each comes with
// what it needs, so that it works in every pipeline.
var mabuchiiCan = []struct {
	id, action, label, detail string
	args                      map[string]any
}{
	{"start", "record.set", "Mark the task as in progress", "", map[string]any{"kind": "task", "id": "{{taskId}}", "key": "status", "value": "in_progress"}},
	{"done", "task.complete", "Mark the task as done", "", map[string]any{"id": "{{taskId}}"}},
	{"pr", "pr.create", "Open a draft pull request", "Named after the task", map[string]any{"draft": true, "taskId": "{{taskId}}", "title": "{{taskTitle}}"}},
	{"watch", "pr.babysit", "Watch the checks of the pull request", "Marks it ready when they pass", map[string]any{"readyOnGreen": true}},
}

func (p *Page) changeCommand(c page.Command, s page.Snapshot) ([]page.Effect, bool) {
	target := p.edit.target()
	step, onStep := p.edit.step()
	switch c.Name {
	case "focus":
		p.edit.toSide(!p.edit.onRight())
	case "activate", "space":
		return p.set(s), true
	case "add":
		return []page.Effect{page.Ask{Action: "step.create", Args: map[string]any{"pipelineId": target.id()}}}, true
	case "add-guided", "add-kind", "add-name", "add-text", "add-does":
		return p.addStep(c, target), true
	case "move":
		if to := p.edit.stepAt() + c.N; onStep && to >= 0 && to < len(p.edit.steps()) {
			p.stamp = ""
			p.edit.remember("the move", move(target.id(), step.ID, -c.N))
			return []page.Effect{move(target.id(), step.ID, c.N)}, true
		}
	case "take-out":
		if onStep {
			p.edit.remember("“"+recordName(step)+"” is back", attach(target.id(), step.ID, stepOrder(step, target.id(), s)))
			return []page.Effect{detach(target.id(), step.ID),
				page.Status{Text: "Took out “" + recordName(step) + "”. It is kept: u or A puts it back"}}, true
		}
	case "undo":
		last, ok := p.edit.lastChange()
		if !ok {
			return []page.Effect{page.Bound{Action: "record.undo"}}, true
		}
		p.stamp = ""
		p.edit.goTo(last)
		return []page.Effect{last.effect(), page.Status{Text: "Taken back: " + last.name()}}, true
	case "set-task":
		return p.save(target.record(), map[string]any{"taskId": c.Arg}), true
	default:
		if key, ok := strings.CutPrefix(c.Name, "set-"); ok && onStep {
			return p.setText(key, c.Arg, step), true
		}
		return nil, false
	}
	return nil, true
}

// set does what enter does on the row in focus: it takes the option in focus, or asks for a text.
func (p *Page) set(s page.Snapshot) []page.Effect {
	row, ok := p.edit.focused()
	if !ok {
		if _, onStep := p.edit.step(); onStep {
			p.edit.toSide(true)
			return nil
		}
		if p.edit.writtenInside() {
			return say("These steps are written inside the pipeline. e opens it as text")
		}
		return p.addStep(page.Command{Name: "add-guided"}, p.edit.target())
	}
	value := ""
	if opts := row.options(); len(opts) > 0 {
		at := p.edit.option()
		if at < 0 || at >= len(opts) {
			at = row.chosen()
		}
		if at == row.chosen() && row.id() != "fails" && row.id() != "works-on" {
			return nil
		}
		value = opts[max(0, at)].id()
		p.edit.mark(-1)
	}
	target := p.edit.target().record()
	switch row.id() {
	case "works-on":
		if value == noTask {
			return p.save(target, map[string]any{"taskId": nil})
		}
		return []page.Effect{page.Pick{Title: "Always work on…", Hint: "The task that every run of it works on", Arg: "set-task", Choices: taskChoices(s)}}
	case "works-in":
		return p.save(target, map[string]any{"useWorktree": value == ownCopy})
	}
	step, ok := p.edit.step()
	if !ok {
		return nil
	}
	switch row.id() {
	case "by":
		return p.setDoer(value, step)
	case "agent":
		choices := []page.Choice{{ID: "usual", Label: "The usual one", Detail: "What Mabuchii starts when nothing is said", Color: "muted"}}
		list := page.OffLimits(s)
		for _, h := range s.Find("harness", "") {
			choice := page.Choice{ID: h.ID, Label: upper(h.Title()), Color: "violet"}
			if why := list.Mark(h); why != "" {
				choice.Detail, choice.Color = "⊘ "+why, "rose"
			}
			choices = append(choices, choice)
		}
		return []page.Effect{page.Pick{Title: "Which agent does it?", Hint: recordName(step), Arg: "set-agent", Choices: choices}}
	case "does":
		return pickAction("set-does", recordName(step))
	case "fails":
		return p.setFails(value, step)
	case "times":
		n, _ := strconv.Atoi(value)
		return p.save(step, map[string]any{"maxRetries": n})
	case "clean":
		return p.save(step, map[string]any{"requireCleanTree": value == yes})
	case "commit":
		return p.save(step, map[string]any{"commitAfterStep": value == yes})
	}
	return ask(row.id(), step)
}

func pickAction(arg, hint string) []page.Effect {
	out := page.Pick{Title: "What should Mabuchii do?", Hint: hint, Arg: arg}
	for _, can := range mabuchiiCan {
		out.Choices = append(out.Choices, page.Choice{ID: can.id, Label: can.label, Detail: can.detail, Color: "emerald"})
	}
	return []page.Effect{out}
}

// ask opens the text of a setting. A text of several lines keeps them only in the form.
func ask(key string, step domain.Record) []page.Effect {
	out := page.Prompt{Body: recordName(step), Hint: page.JoinHints(page.Hint("saves", "enter"), page.Hint("leaves it as it was", "esc")), Arg: "set-" + key}
	switch key {
	case "name":
		out.Title, out.Initial = "Name of the step", recordName(step)
	case "command":
		out.Title, out.Initial = "Command to run", step.StringProp("command")
	case "told", "told-agent":
		out.Title, out.Initial = "What should it do?", shown(step.StringProp("prompt"))
		if key == "told" && kindOf(step.StringProp("stepKind")) == kindGate {
			out.Title = "What do you look at?"
		}
	case "expect":
		out.Title, out.Initial = "Which text must be there?", step.StringProp("expect")
		if asksOwner(out.Initial) {
			out.Initial = ""
		}
	case "protect":
		out.Title, out.Initial = "Which files must it not touch?", strings.Join(domain.Strings(step.Props["lockedFiles"]), ", ")
		out.Hint = "Names with commas between them · empty for none"
	}
	if strings.Contains(out.Initial, "\n") {
		return []page.Effect{page.Form{Record: step}}
	}
	return []page.Effect{out}
}

func (p *Page) setDoer(by string, step domain.Record) []page.Effect {
	missing := func(prop string) bool { return strings.TrimSpace(step.StringProp(prop)) == "" }
	switch {
	case by == kindMabuchii && missing("action"):
		return pickAction("set-does", recordName(step))
	case by == kindCommand && missing("command"):
		return ask("command", step)
	case by == kindAgent && missing("prompt"):
		return ask("told-agent", step)
	case by == byCheck:
		return ask("expect", step)
	case by == byYou:
		return p.save(step, map[string]any{"stepKind": kindGate, "expect": askOwner})
	}
	return p.save(step, map[string]any{"stepKind": by})
}

func (p *Page) setFails(value string, step domain.Record) []page.Effect {
	switch value {
	case failStop:
		return p.save(step, map[string]any{"loopBackTo": nil, "maxRetries": nil})
	case failRetry:
		return p.save(step, map[string]any{"loopBackTo": step.ID})
	}
	out := page.Pick{Title: "Go back to which step?", Hint: "When “" + recordName(step) + "” fails", Arg: "set-back"}
	for _, before := range p.edit.steps() {
		if before.ID == step.ID {
			break
		}
		out.Choices = append(out.Choices, page.Choice{ID: before.ID, Label: recordName(before), Color: "cyan",
			Badge: who(before.StringProp("stepKind"), before.StringProp("harness"), before.StringProp("expect"))})
	}
	return []page.Effect{out}
}

// setText saves a text or a pick for the step in focus.
func (p *Page) setText(key, text string, step domain.Record) []page.Effect {
	text = strings.TrimSpace(text)
	switch key {
	case "name":
		if text == "" {
			return sorry("A step needs a name")
		}
		return p.save(step, map[string]any{"name": text, "title": text})
	case "command":
		if text == "" {
			return sorry("Without a command there is nothing to run")
		}
		return p.save(step, map[string]any{"command": text, "stepKind": kindCommand})
	case "told":
		return p.save(step, map[string]any{"prompt": stored(text)})
	case "told-agent":
		return p.save(step, map[string]any{"prompt": stored(text), "stepKind": kindAgent})
	case "expect":
		if asksOwner(text) {
			return sorry("Say which text must be there. For your own check, take “you”")
		}
		return p.save(step, map[string]any{"expect": text, "stepKind": kindGate})
	case "agent":
		if text == "usual" {
			return p.save(step, map[string]any{"harness": nil})
		}
		return p.save(step, map[string]any{"harness": text})
	case "back":
		return p.save(step, map[string]any{"loopBackTo": text})
	case "does":
		for _, can := range mabuchiiCan {
			if can.id == text {
				return p.save(step, map[string]any{"stepKind": kindMabuchii, "action": can.action, "args": can.args})
			}
		}
	case "protect":
		var files []string
		for file := range strings.SplitSeq(text, ",") {
			if file = strings.TrimSpace(file); file != "" {
				files = append(files, file)
			}
		}
		if len(files) == 0 {
			return p.save(step, map[string]any{"lockedFiles": nil})
		}
		return p.save(step, map[string]any{"lockedFiles": files})
	}
	return nil
}

// addStep asks who does the new step, then for its name and what it needs.
func (p *Page) addStep(c page.Command, target pipe) []page.Effect {
	kind, name := p.edit.begun()
	add := func(props map[string]any) []page.Effect {
		props["pipelineId"], props["name"] = target.id(), name
		return []page.Effect{page.Run{Action: "pipeline.add_step", Args: props}}
	}
	switch c.Name {
	case "add-guided":
		if p.edit.writtenInside() {
			return say("These steps are written inside the pipeline. e opens it as text")
		}
		return []page.Effect{page.Pick{Title: "Who does the new step?", Hint: target.name(), Arg: "add-kind", Choices: []page.Choice{
			{ID: kindAgent, Label: "An agent", Detail: "Gets the task and what the steps before it gave", Color: "violet"},
			{ID: kindCommand, Label: "A command", Detail: "Such as the tests", Color: "blue"},
			{ID: kindMabuchii, Label: "Mabuchii", Detail: "Marks the task, or opens a pull request", Color: "emerald"},
			{ID: byYou, Label: "You", Detail: "It waits until you say that it is good", Color: "amber"},
			{ID: byCheck, Label: "A check", Detail: "Looks for a text in what came out before", Color: "cyan"},
		}}}
	case "add-kind":
		p.edit.begin(c.Arg)
		return []page.Effect{page.Prompt{Title: "Name of the new step", Body: target.name(), Hint: page.JoinHints(page.Hint("goes on", "enter"), page.Hint("adds nothing", "esc")), Arg: "add-name"}}
	case "add-name":
		name = strings.TrimSpace(c.Arg)
		if name == "" {
			return sorry("A step needs a name")
		}
		p.edit.named(name)
		out := page.Prompt{Body: name, Hint: page.JoinHints(page.Hint("adds the step", "enter"), page.Hint("adds nothing", "esc")), Arg: "add-text"}
		switch kind {
		case kindMabuchii:
			return pickAction("add-does", name)
		case byYou:
			return add(map[string]any{"stepKind": kindGate, "expect": askOwner})
		case kindCommand:
			out.Title = "Command to run"
		case byCheck:
			out.Title = "Which text must be there?"
		default:
			out.Title = "What should the agent do?"
			out.Initial = "‹the task›"
		}
		return []page.Effect{out}
	case "add-text":
		text := strings.TrimSpace(c.Arg)
		switch {
		case text == "":
			return sorry("Nothing was added: a step needs something to do")
		case kind == kindCommand:
			return add(map[string]any{"stepKind": kindCommand, "command": text})
		case kind == byCheck:
			return add(map[string]any{"stepKind": kindGate, "expect": text})
		}
		return add(map[string]any{"stepKind": kindAgent, "prompt": stored(text)})
	case "add-does":
		for _, can := range mabuchiiCan {
			if can.id == c.Arg {
				return add(map[string]any{"stepKind": kindMabuchii, "action": can.action, "args": can.args})
			}
		}
	}
	return nil
}

// save changes a record at once, and remembers how it was.
func (p *Page) save(rec domain.Record, props map[string]any) []page.Effect {
	was := map[string]any{}
	for key := range props {
		was[key] = rec.Props[key]
	}
	what := recordName(rec)
	p.saved = what
	p.edit.remember("a change of “"+what+"”", page.Patch{Ref: rec.Ref(), Props: was})
	return []page.Effect{page.Patch{Ref: rec.Ref(), Props: props, Status: true, Action: "patch"}}
}

// stepOrder is the place that the link of a pipeline to a step has.
func stepOrder(step domain.Record, pipelineID string, s page.Snapshot) int {
	for _, rel := range s.Relations("has_step") {
		if rel.From.ID == pipelineID && rel.To == step.Ref() {
			if n := (domain.Record{Props: rel.Meta}).IntProp("order"); n > 0 {
				return n
			}
		}
	}
	return step.IntProp("order")
}
