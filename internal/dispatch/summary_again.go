package dispatch

import (
	"context"
	"errors"
	"fmt"
	"time"

	"bright/internal/domain"
	"bright/internal/store"
)

// askedTurn is a turn whose summary somebody asked to make again.
type askedTurn struct {
	turn domain.Record
	ask  store.SummaryAsk
}

// asked is the line of those turns, without the ones that the agent works on again.
func (t *turnSummarizer) asked(ctx context.Context, cfg SummaryConfig, now time.Time) ([]askedTurn, error) {
	if cfg.Mode != domain.SummaryModeAgent {
		return nil, nil // without a model the new text would be worse than the old one
	}
	asks, err := t.store.SummaryAsksToTry(ctx, now)
	if err != nil {
		return nil, err
	}
	var out []askedTurn
	quiet := turnQuiet(ctx, t.store)
	for _, ask := range asks {
		turn, err := t.store.Get(ctx, domain.Ref{Kind: "turn", ID: ask.TurnID})
		if err != nil {
			return nil, err
		}
		if domain.TurnIsOver(domain.KnownWhole(turn), now, quiet) { // as in remake, or it waits forever
			out = append(out, askedTurn{turn, ask})
		}
	}
	return out, nil
}

// remakeFirst makes the first of these summaries that can be made. One that somebody edited since
// it was asked for leaves the line. blocked is why a model may not be used; its turn goes on waiting.
func (t *turnSummarizer) remakeFirst(ctx context.Context, cfg SummaryConfig, line []askedTurn, now time.Time) (did bool, blocked, err error) {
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
		err = t.summarize(withAsker(ctx, next.ask.By, next.ask.PaneID), cfg, job.askedFor(next.ask.By))
		if !domain.IsOffLimits(err) {
			return true, nil, err
		}
		blocked = err
	}
	return false, blocked, nil
}

// remake prepares a turn that somebody asked for. An answer that has a summary already is no
// reason against it, as it is when Bright does it by itself. refused says why it cannot be made.
func (t *turnSummarizer) remake(ctx context.Context, turn domain.Record, now time.Time) (j summaryJob, refused, err error) {
	turn = domain.KnownWhole(turn)
	switch {
	case turn.StringProp(domain.AnsweredWithProp) != "":
		return j, errors.New("the agent answered this message together with another one. Its answer and its summary are there"), nil
	case !domain.TurnIsOver(turn, now, turnQuiet(ctx, t.store)):
		return j, errors.New("the agent is still at work on this turn, or stopped only just now"), nil
	case IsSummaryIgnored(ctx, t.store, "turn", turn.ID):
		return j, errors.New("you said that you do not care about summaries of this"), nil
	}
	before := store.SummaryCall{}
	if text := turn.StringProp("summary"); text != "" {
		mine, err := t.store.BrightWrote(ctx, turn.ID, text)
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
		before.TurnID = turn.ID // also when somebody asked for that one
	}
	j, empty := t.read(ctx, turn, before, now)
	if empty {
		return j, errors.New("there is no finished answer from the agent"), nil
	}
	return j, nil, nil
}

// queue puts a turn in the line, or says at once why not. It makes no call: the summarizer next to
// the panes does, and that can be in another process.
func (t *turnSummarizer) queue(ctx context.Context, turn domain.Record, now time.Time) (string, error) {
	cfg := LoadSummaryConfig(ctx, t.store)
	if cfg.Mode != domain.SummaryModeAgent {
		return "", errors.New("no model makes summaries now. The setting Summarization Mode turns that on")
	}
	job, refused, err := t.remake(ctx, turn, now)
	if err = errors.Join(refused, err); err != nil {
		return "", err
	}
	if _, err := t.request(ctx, cfg, job, nil).allowed(ctx, t.store); err != nil {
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
	by := askedBy(ctx)
	if err := t.store.AskForSummary(ctx, store.SummaryAsk{TurnID: turn.ID, By: by.name, PaneID: by.pane, At: now}); err != nil {
		return "", err
	}
	said := "Bright makes this summary again. Until then the old one stays."
	if ahead < len(line) {
		said = "This summary is in the line already."
	}
	calls, err := t.store.SummaryCallTimes(ctx, now.Add(-time.Hour))
	return said + whenItsTurn(calls, most, ahead, now), err
}

// whenItsTurn says when a summary is made that does not come at once. calls are those of the last hour.
func whenItsTurn(calls []time.Time, most, ahead int, now time.Time) string {
	out := ""
	if ahead == 1 {
		out = " One other goes first."
	} else if ahead > 1 {
		out = fmt.Sprintf(" %d others go first.", ahead)
	}
	// Each call of the last hour that ends its hour makes room for one.
	if first := len(calls) - most; first >= 0 {
		at := calls[first].Add(time.Hour)
		out = fmt.Sprintf(" The %d calls of this hour are used, so it goes on at %s.", most, at.In(now.Location()).Format("15:04")) + out
	}
	return out
}

func (d *Dispatcher) summarizeAgain(ctx context.Context, id string, now time.Time) (Result, error) {
	turn, err := d.store.Get(ctx, domain.Ref{Kind: "turn", ID: id})
	if err != nil {
		return Result{}, err
	}
	said, err := newTurnSummarizer(d.store).queue(d.forSender(ctx), turn, now)
	if err != nil {
		return Result{}, fmt.Errorf("not made again: %w", err)
	}
	return Result{Message: said}, nil
}
