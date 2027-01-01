package queues

import (
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/pipelineactions"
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
	if len(all) < manyQueues {
		return say("There is only one queue")
	}
	at := slices.IndexFunc(all, func(q domain.Record) bool { return q.ID == p.queue().ID })
	p.toQueue(all[(at+step+len(all))%len(all)].ID)
	return nil
}

func (p *Page) command(in page.Command, s page.Snapshot) []page.Effect {
	switch in.Name {
	case "open":
		return p.enterOn(p.now.on(), s)
	case "back", "esc":
		p.back()
		return nil
	case "next_queue":
		return p.stepQueue(1)
	case "previous_queue":
		return p.stepQueue(-1)
	case "start_now", "hold":
		return p.steer(in.Name, s)
	case "output":
		if r, ok := p.run(); ok {
			return []page.Effect{page.Open{Ref: r.record().Ref()}}
		}
		return say("Nothing has run with this yet")
	case "steps":
		return p.steps()
	}
	e := p.entry()
	if e.ID == "" {
		if in.Name == "its_agent" {
			return say("Put the cursor on an entry: a opens the agent that works on it")
		}
		return nil
	}
	return p.onEntry(in.Name, e, s)
}

func (p *Page) steer(what string, s page.Snapshot) []page.Effect {
	q := p.queue()
	if q.ID == "" {
		return say("There is no queue yet")
	}
	if what == "hold" {
		hold := !q.BoolProp("held")
		key := "queue.hold"
		if !hold {
			key = "queue.resume"
		}
		return pipelineactions.Confirm(s, key, pipelineactions.Title(q), "", page.Run{Action: "queue.hold", Args: map[string]any{"id": q.ID, "on": hold}})
	}
	action := page.Run{Action: "queue.start", Args: map[string]any{"id": q.ID}}
	key := action.Action
	var ready []string
	if isTagWorkQueue(q) {
		key = "queue.check"
		for _, r := range (view{b: p.data, s: s}).tagQueueWaitingRecords(q) {
			ready = append(ready, pipelineactions.Title(r))
		}
	} else {
		for _, e := range p.data.allEntries() {
			if e.StringProp("queueId") == q.ID && e.StringProp("state") == domain.EntryReady {
				label := pipelineactions.Title(e)
				if branch := e.StringProp("branch"); branch != "" {
					label += " · " + branch
				}
				ready = append(ready, label)
			}
		}
	}
	return pipelineactions.Confirm(s, key, pipelineactions.Title(q), "", action, len(ready), strings.Join(ready, "\n"))
}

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

func (p *Page) onEntry(what string, e domain.Record, s page.Snapshot) []page.Effect {
	confirm := func(action string, args map[string]any) []page.Effect {
		return pipelineactions.Confirm(s, action, pipelineactions.Title(e), e.StringProp("branch"), page.Run{Action: action, Args: args})
	}
	switch what {
	case "answer":
		if d, ok := (view{b: p.data, s: s}).decision(e); ok {
			return []page.Effect{page.Open{Ref: d.Ref()}}
		}
		if r, ok := p.run(); ok {
			return []page.Effect{page.Open{Ref: r.record().Ref()}}
		}
		return say("Mabuchii finds no question for it. b gives it back")
	case "give_back":
		if g := groupOf(e); g == groupBack || g == "" {
			return say("It is not in the queue any more")
		}
		return []page.Effect{page.Prompt{
			Title: "Give it back", Body: e.Title(), Hint: page.JoinHints("Why? Its agent gets these words", page.Hint("leaves it", "esc")),
			Action: "queue.give_back", Arg: "reason", Args: map[string]any{"id": e.ID},
		}}
	case "close_entry":
		if groupOf(e) == "" {
			return say("It is closed already")
		}
		return confirm("queue.close", map[string]any{"id": e.ID})
	case "hand_in_again":
		if g := p.data.group(e); g == groupWaits {
			if (view{b: p.data, s: s}).answerFirst(e) {
				return say("It waits for your answer. Answer the open question first")
			}
			return confirm("queue.put_back", map[string]any{"id": e.ID})
		} else if g != groupBack && g != groupStopped {
			return say("It is in the queue already")
		}
		return confirm("queue.add", p.again(e, s))
	case "its_agent":
		if id, ok := (view{b: p.data, s: s}).agentOn(e); ok {
			return []page.Effect{page.Attach{Pane: id, OnAgents: true}}
		}
		return sorry("No agent is at work on it now")
	case "diff":
		args := map[string]any{}
		if repo := orElse(e.StringProp("repoId"), p.queue().StringProp("repoId")); repo != "" {
			args["repoId"] = repo
		}
		if path := folderOf(e, s); path != "" {
			args = map[string]any{"path": path}
		}
		if len(args) == 0 {
			return say("Mabuchii does not know the repo of it")
		}
		return []page.Effect{page.Run{Action: "ui.page.branches", Args: args}}
	}
	return nil
}

func folderOf(e domain.Record, s page.Snapshot) string {
	lane, _ := s.Record(domain.Ref{Kind: "lane", ID: e.StringProp("laneId")})
	tree, _ := s.Record(domain.Ref{Kind: "worktree", ID: lane.StringProp("worktreeId")})
	return tree.StringProp("path")
}

func (p *Page) again(e domain.Record, s page.Snapshot) map[string]any {
	args := map[string]any{"queueId": e.StringProp("queueId"), "title": e.Title()}
	for _, name := range []string{"branch", "text", "handoff", "laneId", "paneId", "checklistId", "taskId", "values", "repairOf", "repairRoot", "repairAttempt"} {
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

func (to target) recordRef() (domain.Ref, bool) {
	switch to.Kind {
	case onStep:
		id, _ := cutStep(to.ID)
		return domain.Ref{Kind: onRun, ID: id}, true
	case onMade:
		kind, id, _ := strings.Cut(to.ID, "/")
		return domain.Ref{Kind: kind, ID: id}, true
	}
	return domain.Ref{}, false
}

func (p *Page) enterOn(to target, s page.Snapshot) []page.Effect {
	if ref, ok := to.recordRef(); ok {
		return []page.Effect{page.Open{Ref: ref}}
	}
	switch to.Kind {
	case onEntry, onRun:
		p.enter(place(to))
	case onDo:
		return p.command(page.Command{Name: to.ID}, s)
	case onKey:
		if at := slices.IndexFunc(p.keys, func(k startKey) bool { return k.id == to.ID }); at >= 0 {
			b, ok := s.Record(domain.Ref{Kind: "binding", ID: to.ID})
			if !ok || b.StringProp("action") != "pipeline.run" || b.StringProp("mode") != "normal" {
				return nil
			}
			args := map[string]any{}
			readJSON(b, "args", &args)
			if domain.FormatValue(args["id"]) != p.keys[at].pipeline {
				return nil
			}
			return pipelineactions.Start(s, args)
		}
	}
	return nil
}

func said(in page.Finished) []page.Effect {
	if in.Err != nil {
		return nil
	}
	if msg := map[string]string{"queue.start": "It starts with what is ready", "queue.add": "Handed in again", "queue.put_back": "Retried in the queue", "queue.close": "Closed. Its branch stays"}[in.Action]; msg != "" {
		return say(msg)
	}
	return nil
}
