package runs

import (
	"strings"

	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/pipelineactions"
)

func say(text string) []page.Effect { return []page.Effect{page.Status{Text: text}} }
func sorry(text string) []page.Effect {
	return []page.Effect{page.Status{Text: text, IsErr: true}}
}

func (p *Page) command(c page.Command, s page.Snapshot) []page.Effect {
	if p.view == viewChange {
		if out, ok := p.changeCommand(c, s); ok {
			return out
		}
	}
	switch c.Name {
	case "activate":
		return p.enter(s)
	case "space":
		if p.view == viewList {
			p.fold()
			return nil
		}
		return p.enter(s)
	case "back", "esc":
		p.back()
	case "focus":
		if p.view == viewList {
			if target, ok := p.onPipe(); ok {
				p.openChange(target.id(), s)
				p.edit.toStep(0)
			}
			return nil
		}
		p.toSide(p.side == sideSteps, s)
	case "change":
		if target, ok := p.onPipe(); ok {
			p.openChange(target.id(), s)
			return nil
		}
		return sorry("The pipeline of this run is gone")
	case "again":
		return p.again(s)
	case "start-on":
		id := c.Arg
		if id == withoutTask {
			id = ""
		}
		return []page.Effect{page.Bound{Action: "pipeline.run", Args: startArgs(p.asked, id)}}
	case "output":
		if r, ok := p.onRun(); ok {
			p.showOutput(p.partIdx(r))
		}
	case "pipeline": // the shell picked one by its place in the list
		if target, ok := p.data.pipeAt(c.N); ok {
			p.reveal(target.record())
		}
	case "yes", "stop", "agent", "pause", "resume", "note", "before", "away":
		if r, ok := p.steered(); ok {
			return p.steer(c.Name, r, s)
		}
		if g, ok := p.onBundle(); ok {
			if g.busy() {
				return say("This works on one run: space shows those in it")
			}
			return say("Nothing runs here any more")
		}
		return sorry("Nothing of this pipeline is running")
	}
	return nil
}

func (p *Page) enter(s page.Snapshot) []page.Effect {
	switch p.view {
	case viewList:
		l, _ := p.current()
		if idx, ok := l.ofStep(); ok {
			if r, ok := l.stepOwnerRun(); ok {
				p.openRunAtStep(r.id(), idx, s)
				return nil
			}
			if target, ok := l.stepOwnerPipe(); ok {
				p.openChange(target.id(), s)
				p.edit.toStep(idx)
				return nil
			}
		}
		if g, ok := l.ofBundle(); ok {
			return []page.Effect{page.Open{Ref: g.meta().Record.Ref()}}
		}
		if r, ok := l.ofRun(); ok {
			p.openRun(r.id(), s)
		} else if target, ok := l.ofPipe(); ok {
			p.openChange(target.id(), s)
		} else {
			p.fold()
		}
	case viewRun:
		r, _ := p.onRun()
		if choices := r.choices(); p.side == sideRight && p.marked < len(choices) {
			return p.command(page.Command{Name: choices[p.marked].id()}, s)
		}
		p.showOutput(p.partIdx(r))
	}
	return nil
}

func (p *Page) fold() {
	if l, ok := p.current(); ok {
		if _, isStep := l.ofStep(); isStep {
			if parent := l.parent(); parent != "" {
				p.open[parent] = false
				p.focus, p.stamp = parent, ""
			}
			return
		}
		p.open[l.id()] = !p.open[l.id()]
	}
}

func (p *Page) showOutput(step int) {
	p.out.show(step)
	p.enterView(viewOutput)
}

// steered is the run that a key works on: the one in focus, or the one of the pipeline in
// focus that is busy. A row for several runs never means a run of something else.
func (p *Page) steered() (run, bool) {
	if r, ok := p.onRun(); ok {
		return r, true
	}
	if _, ok := p.onBundle(); ok {
		return run{}, false
	}
	target, _ := p.onPipe()
	for _, r := range p.data.all() {
		if r.live() && r.pipelineID() == target.id() {
			return r, true
		}
	}
	return run{}, false
}

// steer asks the engine for something about a run, or says why that makes no sense now.
func (p *Page) steer(what string, r run, s page.Snapshot) []page.Effect {
	args := map[string]any{"runId": r.id()}
	confirm := func(action string) []page.Effect {
		target := r.name()
		if r.pipeline() != "" {
			target = r.pipeline() + " · " + target
		}
		step := stepName(r.step().Name)
		if step == "" {
			step = stepName(r.record().StringProp("currentStep"))
		}
		return pipelineactions.Steer(s, page.Run{Action: action, Args: args}, target, r.record().StringProp("branch"), step)
	}
	switch what {
	case "yes":
		agentWorks := r.state() == working && kindOf(r.step().Kind) == kindAgent
		if r.state() == asking || r.state() == stuck || agentWorks {
			return confirm("pipeline.advance")
		}
		return say("Nothing waits for your word here")
	case "note":
		return []page.Effect{page.Prompt{Title: "Go on, with a note", Body: r.name(), Hint: page.JoinHints(page.Hint("goes on", "enter"), page.Hint("leaves it waiting", "esc")), Action: "pipeline.advance", Arg: "note", Args: args}}
	case "stop":
		if r.live() {
			return confirm("pipeline.cancel")
		}
		return say("Nothing runs here any more. d puts it away")
	case "agent":
		if r.agentOpen() {
			return []page.Effect{page.Bound{Action: "pipeline.open_pane", Args: args}}
		}
		return say("No agent of this run is open")
	case "pause":
		if r.state() == paused {
			return []page.Effect{page.Run{Action: "pipeline.resume", Args: args}}
		}
		if r.live() {
			return []page.Effect{page.Run{Action: "pipeline.pause", Args: args}}
		}
		return say("Only a run at work can be paused")
	case "resume":
		if r.state() == paused {
			return []page.Effect{page.Run{Action: "pipeline.resume", Args: args}}
		}
		return say("This run is not paused")
	case "before":
		p.showOutput(max(0, r.at()-1))
	case "away":
		return []page.Effect{page.Bound{Action: "record.delete", Args: map[string]any{"kind": "run", "id": r.id()}}}
	}
	return nil
}

const withoutTask = "none"

func startArgs(pipelineID, taskID string) map[string]any {
	args := map[string]any{"id": pipelineID}
	if taskID != "" {
		args["taskId"] = taskID
	}
	return args
}

// again starts the pipeline of the run in focus on the same task, or the pipeline in focus on
// a task to pick, unless it always works on the same one.
func (p *Page) again(s page.Snapshot) []page.Effect {
	if _, ok := p.onBundle(); ok {
		return say("r works on one run: space shows those in it")
	}
	if r, ok := p.onRun(); ok {
		if r.live() {
			return say("It is not done yet. x stops it")
		}
		if _, ok := p.onPipe(); !ok {
			return sorry("The pipeline of this run is gone")
		}
		return pipelineactions.Start(s, startArgs(r.pipelineID(), r.taskID()))
	}
	target, ok := p.onPipe()
	if !ok {
		return nil
	}
	if target.worksOn() != "" {
		return pipelineactions.Start(s, startArgs(target.id(), ""))
	}
	p.asked = target.id()
	first := page.Choice{ID: withoutTask, Label: "Without a task", Detail: "Its steps are not told about any task", Color: "muted"}
	return []page.Effect{page.Pick{
		Title: "Start " + target.name(), Hint: "Which task should it work on?", Arg: "start-on",
		Choices: append([]page.Choice{first}, taskChoices(s)...),
	}}
}

func taskChoices(s page.Snapshot) []page.Choice {
	var out []page.Choice
	for _, task := range s.TaskTree() {
		if status := task.StringProp("status"); status != "done" && status != "cancelled" {
			out = append(out, page.Choice{ID: task.ID, Label: task.Title(), Badge: strings.ReplaceAll(status, "_", " "), Color: "cyan"})
		}
	}
	return out
}

// finished puts what came of a request in plain words.
func (p *Page) finished(in page.Finished) []page.Effect {
	gone := "Mabuchii no longer follows this run. r runs it again"
	switch in.Action {
	case "pipeline.advance":
		if in.Err != nil {
			return sorry(gone)
		}
		return say("It goes on")
	case "patch":
		if in.Err == nil {
			return say(page.JoinHints("Saved “"+p.saved+"”", page.Hint("takes it back", "u")))
		}
	case "pipeline.pause":
		if in.Err == nil {
			return say("It holds before the next step. P goes on")
		}
	case "pipeline.resume":
		if in.Err == nil {
			return say("It goes on")
		}
	case "pipeline.add_step":
		if in.Err == nil {
			p.stamp = ""
			p.edit.toAdded()
		}
	}
	return nil
}
