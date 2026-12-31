package workers

import (
	"context"
	"errors"
	"fmt"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// askedTurn is a turn whose summary somebody asked to make again.
type askedTurn struct {
	turn domain.Record
	ask  store.SummaryAsk
}

func (t *TurnSummarizer) asked(ctx context.Context, cfg SummaryConfig, now time.Time) ([]askedTurn, error) {
	if cfg.Mode != domain.SummaryModeAgent {
		return nil, nil
	}
	asks, err := t.store.SummaryAsksToTry(ctx, now)
	if err != nil {
		return nil, err
	}
	var out []askedTurn
	quiet := TurnQuiet(ctx, t.store)
	for _, ask := range asks {
		turn, err := t.store.Get(ctx, domain.Ref{Kind: "turn", ID: ask.TurnID})
		if err != nil {
			return nil, err
		}
		if domain.TurnIsOver(domain.KnownWhole(turn), now, quiet) {
			out = append(out, askedTurn{turn, ask})
		}
	}
	return out, nil
}

func (t *TurnSummarizer) remakeFirst(ctx context.Context, cfg SummaryConfig, line []askedTurn, now time.Time) (did bool, blocked, err error) {
	for _, next := range line {
		job, refused, err := t.remake(ctx, next.turn, now)
		if err != nil {
			return false, nil, err
		}
		if refused != nil {
			if err := t.store.DropSummaryAsk(ctx, next.turn.ID); err != nil {
				return false, nil, err
			}
			continue
		}
		err = t.summarize(WithAsker(ctx, next.ask.By, next.ask.PaneID), cfg, job.askedFor(next.ask.By))
		if !domain.IsOffLimits(err) {
			return true, nil, err
		}
		blocked = err
	}
	return false, blocked, nil
}

func (t *TurnSummarizer) remake(ctx context.Context, turn domain.Record, now time.Time) (j summaryJob, refused, err error) {
	turn = domain.KnownWhole(turn)
	switch {
	case turn.StringProp(domain.AnsweredWithProp) != "":
		return j, errors.New("the agent answered this message together with another one. Its answer and its summary are there"), nil
	case !domain.TurnIsOver(turn, now, TurnQuiet(ctx, t.store)):
		return j, errors.New("the agent is still at work on this turn, or stopped only just now"), nil
	case IsSummaryIgnored(ctx, t.store, "turn", turn.ID):
		return j, errors.New("you said that you do not care about summaries of this"), nil
	}
	before := store.SummaryCall{}
	if text := turn.StringProp("summary"); text != "" {
		mine, err := t.store.MabuchiiWrote(ctx, turn.ID, text)
		if err != nil {
			return j, nil, err
		}
		if !mine {
			return j, errors.New("this summary was written or edited by hand, so it stays. Clear it first if you want a new one"), nil
		}
	}
	if err := t.store.FillLastSummary(ctx, turn.ID); err != nil {
		return j, nil, err
	}
	if before, err = t.store.LastSummary(ctx, turn.ID); err != nil {
		return j, nil, err
	}
	if before.Summary = turn.StringProp("summary"); before.Summary != "" {
		before.TurnID = turn.ID
	}
	j, empty := t.read(ctx, turn, before, now)
	if empty {
		return j, errors.New("there is no finished answer from the agent"), nil
	}
	return j, nil, nil
}

// Queue puts a turn in the line, or says at once why not. It makes no call: the summarizer next to
// the panes does, and that can be in another process.
func (t *TurnSummarizer) Queue(ctx context.Context, turn domain.Record, now time.Time) (string, error) {
	cfg := LoadSummaryConfig(ctx, t.store)
	if cfg.Mode != domain.SummaryModeAgent {
		return "", errors.New("no model makes summaries now. The setting Summarization Mode turns that on")
	}
	job, refused, err := t.remake(ctx, turn, now)
	if err = errors.Join(refused, err); err != nil {
		return "", err
	}
	if _, err := t.request(ctx, cfg, job, nil).Allowed(ctx, t.store); err != nil {
		return "", err
	}
	_, most, err := t.since(ctx)
	if err != nil {
		return "", err
	}
	if most <= 0 {
		return "", errors.New("the setting Summary Calls per Hour allows none")
	}
	line, err := t.store.SummaryAsks(ctx)
	if err != nil {
		return "", err
	}
	ahead := 0
	for ahead < len(line) && line[ahead].TurnID != turn.ID {
		ahead++
	}
	by := AskedBy(ctx)
	if err := t.store.AskForSummary(ctx, store.SummaryAsk{TurnID: turn.ID, By: by.Name, PaneID: by.Pane, At: now}); err != nil {
		return "", err
	}
	said := "Mabuchii makes this summary again. Until then the old one stays."
	if ahead < len(line) {
		said = "This summary is in the line already."
	}
	calls, err := t.store.SummaryCallTimes(ctx, now.Add(-time.Hour))
	return said + whenItsTurn(calls, most, ahead, now), err
}

func whenItsTurn(calls []time.Time, most, ahead int, now time.Time) string {
	out := ""
	if ahead == 1 {
		out = " One other goes first."
	} else if ahead > 1 {
		out = fmt.Sprintf(" %d others go first.", ahead)
	}
	if first := len(calls) - most; first >= 0 {
		at := calls[first].Add(time.Hour)
		out = fmt.Sprintf(" The %d calls of this hour are used, so it goes on at %s.", most, at.In(now.Location()).Format("15:04")) + out
	}
	return out
}
