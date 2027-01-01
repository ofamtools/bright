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

// child is the subagent that a child pane is. An open pane alone is not listed. parent and what
// is above it are not below the pane, so that a circle ends.
func (j *join) child(parent, paneID string) (domain.Subagent, bool) {
	p := j.panes[paneID]
	state, since := j.paneState(p)
	under := j.below(paneID, map[string]bool{parent: true})
	state, since = under.holds(state, since)
	if state == "" {
		return domain.Subagent{}, false
	}
	active, needs := under.counts()
	return domain.Subagent{
		ID:              PanePrefix + p.ID,
		PaneID:          parent,
		Name:            cmp.Or(strings.TrimSpace(j.in.Names[p.ID]), strings.TrimSpace(p.Title), p.ID),
		Source:          PaneSource,
		ChildPaneID:     p.ID,
		StartedAt:       p.StartedAt,
		State:           state,
		Since:           since,
		LastOutput:      p.LastOutput,
		Below:           active,
		BelowNeedsInput: needs,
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

// below is what is at work below a pane.
type below struct {
	active, needs int
	oldest        time.Time // the oldest start of an active one
}

// counts are how many are at work, and how many of them wait for a person.
func (b below) counts() (active, needs int) { return b.active, b.needs }

// anyActive reports whether anything is at work.
func (b below) anyActive() bool { return b.active > 0 }

// waiting counts one pane that waits for its own.
func (b *below) waiting() { b.active++ }

// holds is the state of a pane with this below it: one that does not work itself waits for its
// own, so that a question below it is never lost. A failed one is listed anyway, and stays so.
func (b below) holds(state domain.SubagentState, since time.Time) (domain.SubagentState, time.Time) {
	if b.active == 0 || state.Active() || state == domain.SubagentFailed {
		return state, since
	}
	return domain.SubagentBackground, b.oldest
}

func (b *below) add(state domain.SubagentState, started time.Time) {
	if !state.Active() {
		return
	}
	b.active++
	if state == domain.SubagentNeedsInput {
		b.needs++
	}
	if !started.IsZero() && (b.oldest.IsZero() || started.Before(b.oldest)) {
		b.oldest = started
	}
}

// reach are the panes below a pane, each once, without those in seen. seen ends a circle.
func (j *join) reach(paneID string, seen map[string]bool) []string {
	seen = maps.Clone(seen)
	seen[paneID] = true
	var out []string
	for from := []string{paneID}; len(from) > 0; from = from[1:] {
		for _, child := range j.children[from[0]] {
			if !seen[child] {
				seen[child] = true
				from, out = append(from, child), append(out, child)
			}
		}
	}
	return out
}

// working is what works below a pane by itself: own subagents, and panes that are at work.
func (j *join) working(paneID string, panes []string) below {
	var b below
	for _, s := range j.own[paneID] {
		b.add(s.State, cmp.Or(s.StartedAt, s.Since))
	}
	for _, id := range panes {
		state, _ := j.paneState(j.panes[id])
		b.add(state, j.panes[id].StartedAt)
		for _, s := range j.own[id] {
			b.add(s.State, cmp.Or(s.StartedAt, s.Since))
		}
	}
	return b
}

// below counts the active subagents below a pane. A pane between that waits for its own is one
// of them, as in the list of its parent.
func (j *join) below(paneID string, above map[string]bool) below {
	panes := j.reach(paneID, above)
	b := j.working(paneID, panes)
	seen := maps.Clone(above)
	seen[paneID] = true
	for _, id := range panes {
		state, _ := j.paneState(j.panes[id])
		if !state.Active() && state != domain.SubagentFailed && j.working(id, j.reach(id, seen)).anyActive() {
			b.waiting()
		}
	}
	return b
}
