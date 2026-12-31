package agenttasks

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/searchbox"
)

const (
	filterAll    = "all"
	filterActive = "active"
	filterNeeds  = "needs"
	filterReview = "review"
	filterDone   = "done"
	filterUnread = "unread"
	filterStar   = "starred"

	sortRecent = "recent"
	sortStatus = "status"
	sortUnread = "unread"
)

var sorts = []string{sortRecent, sortStatus, sortUnread}

// filter is one chip. figure is its name in the strip of numbers, or empty when it is not there.
type filter struct{ id, label, figure, tone string }

var filters = []filter{
	{filterAll, "All", "TOTAL", "teal"},
	{filterActive, "Active", "WORKING", "cyan"},
	{filterNeeds, "Needs you", "NEEDS YOU", "amber"},
	{filterReview, "In review", "HANDED IN", "violet"},
	{filterDone, "Done", "DONE", "emerald"},
	{filterUnread, "Unread", "UNREAD", "gold"},
	{filterStar, "Starred", "", "amber"},
}

// task is one record with what is written in it.
type task struct {
	rec      domain.Record
	evidence []domain.AgentTaskEvidence
	updates  []domain.AgentTaskUpdate
	last     domain.AgentTaskStatus
	at       time.Time
	starred  bool
	words    []string // what the search looks through, besides the request
}

func newTask(rec domain.Record, s page.Snapshot) task {
	evidence, updates, last := domain.ParseAgentTaskEvidence(rec), domain.ParseAgentTaskUpdates(rec), domain.AgentTaskStatusOf(rec)
	words := []string{rec.Title(), last.Label()}
	panes := []string{rec.StringProp("paneId")}
	for _, e := range evidence {
		panes, words = append(panes, e.PaneID), append(words, e.Prompt, e.Quote)
	}
	for _, u := range updates {
		panes, words = append(panes, u.PaneID), append(words, u.Status.Label(), u.Summary)
	}
	slices.Sort(panes)
	for _, id := range slices.Compact(panes) {
		if id != "" {
			words = append(words, s.PaneTitle(id))
		}
	}
	return task{rec: rec, evidence: evidence, updates: updates, last: last, words: words,
		at: domain.AgentTaskAt(rec, evidence, updates), starred: s.Starred(rec)}
}

func (t task) id() string                       { return t.rec.ID }
func (t task) record() domain.Record            { return t.rec }
func (t task) unread() bool                     { return t.rec.BoolProp("unread") }
func (t task) star() bool                       { return t.starred }
func (t task) since() time.Time                 { return t.at }
func (t task) status() domain.AgentTaskStatus   { return t.last }
func (t task) said() []domain.AgentTaskUpdate   { return t.updates }
func (t task) from() []domain.AgentTaskEvidence { return t.evidence }

// request is what the owner wants, in their own terms.
func (t task) request() string {
	return cmp.Or(strings.TrimSpace(domain.ShowControls(t.rec.StringProp("request"))), t.rec.Title())
}

func (t task) in(filter string) bool {
	switch filter {
	case filterActive:
		return !t.last.WaitsForOwner() && !t.last.UnderReview() && !t.last.Finished()
	case filterNeeds:
		return t.last.WaitsForOwner()
	case filterReview:
		return t.last.UnderReview()
	case filterDone:
		return t.last.Finished()
	case filterUnread:
		return t.unread()
	case filterStar:
		return t.starred
	}
	return true
}

func (t task) found(match domain.FilterMatcher, search string) bool {
	return searchbox.Matches(match, search, t.request(), t.words...)
}

// stops is how many rows the cursor has on a side beside the list.
func (t task) stops(side int) int {
	if side == sideContext {
		return len(t.evidence)
	}
	return len(t.updates)
}

// pane is where an answer goes: to the pane of the task, or else to the last one that spoke of it.
func (t task) pane() string {
	if id := t.rec.StringProp("paneId"); id != "" {
		return id
	}
	if n := len(t.updates); n > 0 && t.updates[n-1].PaneID != "" {
		return t.updates[n-1].PaneID
	}
	if n := len(t.evidence); n > 0 {
		return t.evidence[n-1].PaneID
	}
	return ""
}

// turn is the exchange of a row beside the list. From the list it is the last one.
func (t task) turn(side, at int) string {
	switch {
	case side == sideContext && at < len(t.evidence):
		return t.evidence[at].TurnID
	case side == sideUpdates && at < len(t.updates):
		return t.updates[at].TurnID
	}
	return t.rec.StringProp("lastTurnId")
}

// rank puts first what the owner has to do something about.
func (t task) rank() int {
	switch {
	case t.last.WaitsForOwner():
		return 0
	case t.last.UnderReview():
		return 2
	case t.last.Finished():
		return 3
	}
	return 1
}

func ordering(by string) func(a, b task) int {
	return func(a, b task) int {
		first := 0
		switch by {
		case sortStatus:
			first = cmp.Compare(a.rank(), b.rank())
		case sortUnread:
			first = -cmp.Compare(btoi(a.unread()), btoi(b.unread()))
		}
		return cmp.Or(first, b.since().Compare(a.since()), cmp.Compare(a.id(), b.id()))
	}
}

func btoi(on bool) int {
	if on {
		return 1
	}
	return 0
}
