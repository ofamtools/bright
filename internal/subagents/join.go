// Package subagents makes the one list of active subagents: those inside an agent (hooks and
// transcripts) and the child panes. The daemon runs it; a window without one runs the same.
package subagents

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
)

// PaneSource is the source of a subagent that is a child pane; PanePrefix begins its ID.
const (
	PaneSource = "pane"
	PanePrefix = "pane:"
)

// shellHarness is a plain shell. It is no agent, also when it has a parent.
const shellHarness = "shell"

// Link says that one pane was started or is led by another one.
type Link struct{ Parent, Child string }

// Input is all that Join looks at. Join reads nothing else.
type Input struct {
	Own   []domain.Subagent        // from hooks and transcripts
	Panes []mux.PaneInfo           // the live panes
	Links []Link                   // of any kind; a pair can be in it more than once
	Turns map[string]domain.Record // the newest turn of each child pane
	Names map[string]string        // the title of the record of a child pane
	Now   time.Time
	// DoneFor is how long a finished or failed one stays.
	DoneFor time.Duration
}

// Output is the list, and when it changes by time alone (zero: never).
type Output struct {
	List []domain.Subagent
	Next time.Time
}

type join struct {
	in       Input
	panes    map[string]mux.PaneInfo
	own      map[string][]domain.Subagent // by parent pane
	children map[string][]string          // child panes by parent pane
	next     time.Time
}

// Join makes the list of subagents of all panes, ordered by pane, state and age.
func Join(in Input) Output {
	j := &join{in: in, panes: map[string]mux.PaneInfo{}, own: map[string][]domain.Subagent{}, children: map[string][]string{}}
	return j.run()
}

func (j *join) run() Output {
	for _, p := range j.in.Panes {
		j.panes[p.ID] = p
	}
	j.takeOwn()
	j.takeLinks()

	parents := slices.Collect(maps.Keys(j.own))
	parents = append(parents, slices.Collect(maps.Keys(j.children))...)
	slices.Sort(parents)
	var out []domain.Subagent
	for _, parent := range slices.Compact(parents) {
		if j.gone(parent) {
			continue
		}
		out = append(out, j.own[parent]...)
		for _, child := range j.children[parent] {
			sub, listed := j.child(parent, child)
			if !listed {
				continue
			}
			sub.Below, sub.BelowNeedsInput = j.below(child, map[string]bool{parent: true})
			out = append(out, sub)
		}
	}
	slices.SortFunc(out, domain.CompareSubagents)
	return Output{List: out, Next: j.next}
}

// gone reports whether a pane has exited, so that it has no subagents any more.
func (j *join) gone(paneID string) bool {
	p, live := j.panes[paneID]
	return live && !p.Alive
}

// lasts reports whether an ended one is still shown, and notes when it no longer is.
func (j *join) lasts(since time.Time) bool {
	until := since.Add(j.in.DoneFor)
	if since.IsZero() || !j.in.Now.Before(until) {
		return false
	}
	j.changesAt(until)
	return true
}

func (j *join) changesAt(at time.Time) {
	if j.next.IsZero() || at.Before(j.next) {
		j.next = at
	}
}

func (j *join) takeOwn() {
	seen := map[[3]string]bool{}
	for _, s := range j.in.Own {
		if s.ID == "" || s.PaneID == "" || s.Source == PaneSource {
			continue
		}
		s.State = cmp.Or(s.State, domain.SubagentRunning)
		if s.Since.IsZero() {
			s.Since = s.StartedAt
		}
		byID, byPath := [3]string{s.PaneID, "id", s.ID}, [3]string{s.PaneID, "path", s.TranscriptPath}
		if seen[byID] || s.TranscriptPath != "" && seen[byPath] {
			continue
		}
		if s.State.Over() && !j.lasts(s.Since) {
			continue
		}
		seen[byID], seen[byPath] = true, true
		j.own[s.PaneID] = append(j.own[s.PaneID], s)
	}
}

// takeLinks keeps the links between a pane and a live agent pane other than itself, each once.
func (j *join) takeLinks() {
	seen := map[Link]bool{}
	for _, l := range j.in.Links {
		child, live := j.panes[l.Child]
		if l.Parent == "" || l.Parent == l.Child || seen[l] || !live || !child.Alive || child.Harness == shellHarness {
			continue
		}
		if p, ok := j.panes[l.Parent]; !ok || !p.Alive {
			continue
		}
		seen[l] = true
		j.children[l.Parent] = append(j.children[l.Parent], l.Child)
	}
	for _, list := range j.children {
		slices.Sort(list)
	}
}

// child is the subagent that a child pane is. An open pane alone is not listed.
func (j *join) child(parent, paneID string) (domain.Subagent, bool) {
	p := j.panes[paneID]
	state, since := j.paneState(p)
	if state == "" {
		return domain.Subagent{}, false
	}
	return domain.Subagent{
		ID:          PanePrefix + p.ID,
		PaneID:      parent,
		Name:        cmp.Or(strings.TrimSpace(j.in.Names[p.ID]), strings.TrimSpace(p.Title), p.ID),
		Source:      PaneSource,
		ChildPaneID: p.ID,
		StartedAt:   p.StartedAt,
		State:       state,
		Since:       since,
		LastOutput:  p.LastOutput,
	}, true
}

// paneState is "" for a pane with nothing to show.
func (j *join) paneState(p mux.PaneInfo) (domain.SubagentState, time.Time) {
	turn, has := j.in.Turns[p.ID]
	switch p.Status {
	case "needs_input":
		if has && turn.UpdatedAt.After(p.StartedAt) {
			return domain.SubagentNeedsInput, turn.UpdatedAt
		}
		return domain.SubagentNeedsInput, p.StartedAt
	case "running":
		if has && turn.CreatedAt.After(p.StartedAt) {
			return domain.SubagentRunning, turn.CreatedAt
		}
		return domain.SubagentRunning, p.StartedAt
	}
	if !has {
		return "", time.Time{}
	}
	if since, until, said := domain.TurnBackgroundWork(turn); said {
		if j.in.Now.Before(until) {
			j.changesAt(until)
			return domain.SubagentBackground, since
		}
		return domain.SubagentUnknown, since // it said so long ago; a server it left never ends
	}
	stopped := domain.TurnStoppedAt(turn)
	if turn.BoolProp(domain.HookOpenProp) && turn.StringProp("status") != "failed" {
		return "", time.Time{}
	}
	var state domain.SubagentState
	switch turn.StringProp("status") {
	case "failed":
		state = domain.SubagentFailed
	case "done", "answered":
		state = domain.SubagentDone
	default:
		return "", time.Time{}
	}
	if !j.lasts(stopped) {
		return "", time.Time{}
	}
	return state, stopped
}

// below counts the active subagents below a pane. seen ends a circle of parents.
func (j *join) below(paneID string, seen map[string]bool) (active, needs int) {
	if seen[paneID] {
		return 0, 0
	}
	seen[paneID] = true
	count := func(state domain.SubagentState) {
		if state.Active() {
			active++
		}
		if state == domain.SubagentNeedsInput {
			needs++
		}
	}
	for _, s := range j.own[paneID] {
		count(s.State)
	}
	for _, child := range j.children[paneID] {
		if seen[child] {
			continue
		}
		state, _ := j.paneState(j.panes[child])
		count(state)
		a, n := j.below(child, seen)
		active, needs = active+a, needs+n
	}
	return active, needs
}
