package pipeline

import (
	"context"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// silentFor is how long an agent is silent before its step waits for the owner.
var silentFor = 10 * time.Second

// backgroundEvery is how often a silent agent is looked at for work that it left running.
const backgroundEvery = 2 * time.Second

// silence is how long the agent of a step has been silent, and whether work that it started in the
// background still runs then. It knows that from the agent's own word at the end of its turn.
type silence struct {
	since, looked time.Time
	works         bool
}

// ended is for an agent that shows signs of work.
func (s *silence) ended() { *s = silence{} }

// goesOn is for an agent that shows none.
func (s *silence) goesOn(now time.Time) {
	if s.since.IsZero() {
		s.since = now
	}
}

// look asks still, now and then, whether background work of the agent runs. It does so from the start
// of the silence, so that it also sees work which is over before the owner would be called. When the
// work is over, the agent gets the usual time to go on by itself.
func (s *silence) look(now time.Time, still func() bool) {
	if s.since.IsZero() || now.Sub(s.looked) < backgroundEvery {
		return
	}
	before := s.works
	s.looked, s.works = now, still()
	if before && !s.works {
		s.since = now
	}
}

func (s *silence) long(now time.Time) bool { return !s.since.IsZero() && now.Sub(s.since) >= silentFor }

// atWork reports that the agent is silent only because its background work still runs.
func (s *silence) atWork() bool { return s.works }

// callsOwner reports whether the agent is silent for so long that the owner has to look.
func (s *silence) callsOwner(now time.Time) bool { return s.long(now) && !s.works }

// backgroundRuns reports whether the agent in a pane ended its last turn and said that work which it
// started still runs. An agent whose program does not say so has none.
func (e *Engine) backgroundRuns(ctx context.Context, paneID string) bool {
	if e.store == nil {
		return false
	}
	turns, err := e.store.List(ctx, domain.Query{Kind: "turn", IncludeArchived: true, Filters: map[string]string{"paneId": paneID}})
	if err != nil {
		return false
	}
	var last domain.Record
	for _, tr := range turns {
		if domain.PromptFromAgent(tr) && !tr.CreatedAt.Before(last.CreatedAt) {
			last = tr
		}
	}
	return domain.TurnWaitsForBackground(last, time.Now())
}
