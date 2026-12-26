package queues

import (
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
)

func say(text string) []page.Effect   { return []page.Effect{page.Status{Text: text}} }
func sorry(text string) []page.Effect { return []page.Effect{page.Status{Text: text, IsErr: true}} }

func (p *Page) click(in page.Click, s page.Snapshot) []page.Effect {
	if in.Kind == onQueue {
		p.toQueue(in.ID)
		return nil
	}
	if to := (target{in.Kind, in.ID}); p.now.find(to) && in.Double {
		return p.enterOn(to, s)
	}
	return nil
}

func (p *Page) toQueue(id string) {
	if id != p.queueID {
		p.queueID, p.drawn = id, ""
		p.now.move(target{}, 0)
	}
}

func (p *Page) stepQueue(step int) []page.Effect {
	all := p.data.allQueues()
	n := len(all)
	if n < manyQueues {
		return say("There is only one queue")
	}
	at := slices.IndexFunc(all, func(q domain.Record) bool { return q.ID == p.queue().ID })
	p.toQueue(all[(at+step+n)%n].ID)
	return nil
}

func (p *Page) command(in page.Command, s page.Snapshot) []page.Effect {
	switch in.Name {
	case "open":
		return p.enterOn(p.now.on(), s)
	case "back":
		p.back()
		return nil
	case "next_queue":
		return p.stepQueue(1)
	case "previous_queue":
		return p.stepQueue(-1)
	case "start_now", "hold":
		return p.steer(in.Name)
	case "output":
		if r, ok := p.run(); ok {
			return []page.Effect{page.Open{Ref: r.record().Ref()}}
		}
		return say("Nothing has run with this yet")
	case "steps":
		return p.steps()
	}
	e := p.entry()
	if in.Name == "its_agent" && e.ID == "" {
		return say("Put the cursor on an entry: a opens the agent that works on it")
	}
	if e.ID == "" {
		return nil
	}
	return p.onEntry(in.Name, e, s)
}

// steer starts the queue now, or holds it.
func (p *Page) steer(what string) []page.Effect {
	q := p.queue()
	if q.ID == "" {
		return say("There is no queue yet")
	}
	if what == "hold" {
		return []page.Effect{page.Run{Action: "queue.hold", Args: map[string]any{"id": q.ID, "on": !q.BoolProp("held")}}}
	}
	return []page.Effect{page.Run{Action: "queue.start", Args: map[string]any{"id": q.ID}}}
}

// steps opens the pipeline whose steps are in front, to change them.
func (p *Page) steps() []page.Effect {
	id := p.queue().StringProp("runPipelineId")
	if e := p.entry(); e.ID != "" && groupOf(e) != groupTaken {
		id = orElse(p.queue().StringProp("readyPipelineId"), id)
	}
	if k := p.now.on().Kind; k == onStep || k == onRun || p.open.Kind == onRun {
		if r, ok := p.run(); ok {
			id = r.record().StringProp("pipelineId")
		}
	}
	if id == "" {
		return say("This queue has no pipeline yet")
	}
	return []page.Effect{page.Open{Ref: domain.Ref{Kind: "pipeline", ID: id}}}
}

// onEntry does something with an entry.
func (p *Page) onEntry(what string, e domain.Record, s page.Snapshot) []page.Effect {
	switch what {
	case "answer":
		if d, ok := (view{b: p.data, s: s}).decision(e); ok {
			return []page.Effect{page.Open{Ref: d.Ref()}}
		}
		if r, ok := p.data.run(e.StringProp("readyRunId")); ok {
			return []page.Effect{page.Open{Ref: r.record().Ref()}}
		}
		return say("Bright finds no question for it. b gives it back")
	case "give_back":
		if g := groupOf(e); g == groupBack || g == "" {
			return say("It is not in the queue any more")
		}
		return []page.Effect{page.Prompt{
			Title: "Give it back", Body: e.Title(), Hint: "Why? Its agent gets these words · esc leaves it",
			Action: "queue.give_back", Arg: "reason", Args: map[string]any{"id": e.ID},
		}}
	case "close_entry":
		if groupOf(e) == "" {
			return say("It is closed already")
		}
		return []page.Effect{page.Run{Action: "queue.close", Args: map[string]any{"id": e.ID}}}
	case "hand_in_again":
		if g := p.data.group(e); g != groupBack && g != groupStopped {
			return say("It is in the queue already")
		}
		return []page.Effect{page.Run{Action: "queue.add", Args: p.again(e, s)}}
	case "its_agent":
		id, ok := (view{b: p.data, s: s}).agentOn(e)
		if !ok {
			return sorry("No agent is at work on it now")
		}
		return []page.Effect{page.Attach{Pane: id, OnAgents: true}}
	case "diff":
		args := map[string]any{}
		if repo := orElse(e.StringProp("repoId"), p.queue().StringProp("repoId")); repo != "" {
			args["repoId"] = repo
		}
		if path := folderOf(e, s); path != "" {
			args = map[string]any{"path": path}
		}
		if len(args) == 0 {
			return say("Bright does not know the repo of it")
		}
		return []page.Effect{page.Run{Action: "ui.page.branches", Args: args}}
	}
	return nil
}

// folderOf is the folder that the lane of an entry works in.
func folderOf(e domain.Record, s page.Snapshot) string {
	lane, _ := s.Record(domain.Ref{Kind: "lane", ID: e.StringProp("laneId")})
	tree, _ := s.Record(domain.Ref{Kind: "worktree", ID: lane.StringProp("worktreeId")})
	return tree.StringProp("path")
}

// again is what hands the same thing in once more, with the last commit of its branch.
func (p *Page) again(e domain.Record, s page.Snapshot) map[string]any {
	args := map[string]any{"queueId": e.StringProp("queueId"), "title": e.Title()}
	for _, name := range []string{"branch", "text", "handoff", "laneId", "paneId", "taskId", "values"} {
		if v := e.Props[name]; v != nil && v != "" {
			args[name] = v
		}
	}
	path := folderOf(e, s)
	if repo, ok := s.Record(domain.Ref{Kind: "repo", ID: e.StringProp("repoId")}); ok && path == "" {
		path = repo.StringProp("path")
	}
	if path != "" {
		args["path"] = path
	}
	return args
}

// enterOn opens what the cursor is on, or does it.
func (p *Page) enterOn(to target, s page.Snapshot) []page.Effect {
	switch to.Kind {
	case onEntry:
		p.enter(place{onEntry, to.ID})
	case onRun:
		p.enter(place{onRun, to.ID})
	case onStep:
		id, _ := cutStep(to.ID)
		return []page.Effect{page.Open{Ref: domain.Ref{Kind: onRun, ID: id}}}
	case onMade:
		kind, id, _ := strings.Cut(to.ID, "/")
		return []page.Effect{page.Open{Ref: domain.Ref{Kind: kind, ID: id}}}
	case onDo:
		return p.command(page.Command{Name: to.ID}, s)
	case onKey:
		if i := slices.IndexFunc(p.keys, func(k startKey) bool { return k.id == to.ID }); i >= 0 {
			b, _ := s.Record(domain.Ref{Kind: "binding", ID: to.ID})
			args := map[string]any{}
			readJSON(b, "args", &args)
			return []page.Effect{page.Bound{Action: b.StringProp("action"), Args: args}}
		}
	}
	return nil
}

// said puts what came of a request in plain words.
func said(in page.Finished) []page.Effect {
	if in.Err != nil {
		return nil // the shell shows why
	}
	switch in.Action {
	case "queue.start":
		return say("It starts with what is ready")
	case "queue.add":
		return say("Handed in again")
	case "queue.close":
		return say("Closed. Its branch stays")
	}
	return nil
}
