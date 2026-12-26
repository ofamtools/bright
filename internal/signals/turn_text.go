package signals

import (
	"context"
	"slices"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/store"
	"bright/internal/transcript"
)

// screenOnly reads the setting that keeps turns to what the screen shows.
func (e *Extractor) screenOnly(ctx context.Context) bool {
	rec, err := e.store.Get(ctx, domain.Ref{Kind: "setting", ID: domain.TurnTextSetting})
	return err == nil && strings.EqualFold(strings.TrimSpace(rec.StringProp("value")), domain.TurnTextScreen)
}

// followFrom is how old a turn can be when Bright first says how whole its texts are. Older
// ones are left to `bright turns fill`.
const followFrom = 10 * time.Minute

// AwaitText adds to a patch how far the texts of a turn are, and reports whether it is time
// to look for them in what the tool saved.
func (e *Extractor) AwaitText(ctx context.Context, tr domain.Record, tool, status string, patch map[string]any) (look bool) {
	state := tr.StringProp(domain.TextStateProp)
	if state == "" && e.now().Sub(tr.CreatedAt) > followFrom && !domain.UnfinishedStatus(tr.StringProp("status")) {
		return false
	}
	if state == domain.TextWhole || domain.PromptFromAgent(tr) {
		return status != "running" && transcript.Saves(tool)
	}
	patch[domain.TextStateProp] = domain.TextOpen
	if status == "running" {
		return false
	}
	if transcript.Saves(tool) && !e.screenOnly(ctx) {
		if state == domain.TextScreen {
			delete(patch, domain.TextStateProp) // the search came to an end
			return false
		}
		return true
	}
	patch[domain.TextStateProp] = domain.TextScreen
	return false
}

// markWhole says in the same write as the text that a turn is finished and complete.
func (e *Extractor) markWhole(patch map[string]any) {
	patch[domain.TextStateProp] = domain.TextWhole
	patch["wholeAt"] = e.now().UTC().Format(time.RFC3339Nano)
}

// catchUp writes what a saved conversation has and the turns of a pane do not: the texts of
// turns that no hook gave, and prompts that nobody saw. since keeps it away from older work.
// It returns the turns that are in the conversation.
func (e *Extractor) catchUp(ctx context.Context, pane domain.Record, talk *transcript.Reader, since time.Time) map[string]bool {
	defer e.hookPanes.lock(pane.ID)()
	turns := slices.DeleteFunc(e.paneTurns(ctx, pane.ID), func(tr domain.Record) bool { return tr.CreatedAt.Before(since) })
	all := slices.DeleteFunc(talk.Exchanges(), func(x transcript.Exchange) bool {
		return x.At().Before(since.Add(-atOnce)) || x.Local()
	})
	id := talkID{tool: talk.Tool(), session: talk.Session(), path: talk.Path()}
	found := matchTurns(turns, all, id.session)
	byExchange, known := map[string]string{}, map[string]bool{}
	if len(found) == 0 {
		return known
	}
	for j, x := range all {
		with := byExchange[x.With()]
		if i, ok := found[j]; ok {
			tr := turns[i]
			byExchange[x.ID()], known[tr.ID] = tr.ID, true
			if patch := textPatch(tr, x, id, with, e.now()); !settled(tr, x) && len(patch) > 0 {
				_, _ = e.patchTurn(ctx, tr, patch)
			}
			continue
		}
		if !x.Done() || copied(turns, x) {
			continue // it gets its turn when it is typed or answered
		}
		if made, err := e.addTurn(ctx, pane, x, id, with); err == nil {
			byExchange[x.ID()] = made.ID
		}
	}
	return known
}

// openTurns are the turns of a pane that wait for their texts, and the time of the first
// turn of the last day that this version of Bright followed.
func (e *Extractor) openTurns(ctx context.Context, paneID string) (open []domain.Record, since time.Time) {
	from := e.now().Add(-24 * time.Hour)
	for _, tr := range e.paneTurns(ctx, paneID) {
		state := tr.StringProp(domain.TextStateProp)
		if state == "" || tr.CreatedAt.Before(from) {
			continue
		}
		if since.IsZero() {
			since = tr.CreatedAt
		}
		if state == domain.TextOpen {
			open = append(open, tr)
		}
	}
	return open, since
}

// giveUp marks turns whose texts nobody but the screen has. A turn that a hook opened is
// still at work, unless its pane is over.
func (e *Extractor) giveUp(ctx context.Context, turns []domain.Record, over bool) {
	for _, tr := range turns {
		if !over && tr.BoolProp("hookOpen") || domain.UnfinishedStatus(tr.StringProp("status")) {
			continue
		}
		_, _ = e.patchTurn(ctx, tr, map[string]any{domain.TextStateProp: domain.TextScreen})
	}
}

// copied reports an exchange that has a turn from another file: a tool that resumes a
// conversation under a new name takes the old lines along, with their times.
func copied(turns []domain.Record, x transcript.Exchange) bool {
	return slices.ContainsFunc(turns, func(tr domain.Record) bool {
		apart := x.At().Sub(tr.CreatedAt).Abs()
		return apart < sameTextBefore && domain.PromptFromAgent(tr) && tr.StringProp("prompt") == clipHookText(x.Prompt()) &&
			(tr.StringProp("promptId") == x.ID() || apart < atOnce)
	})
}

// settled reports a turn that has nothing to gain: it is at work again, and the
// conversation has only what the turn had when it was whole the last time.
func settled(tr domain.Record, x transcript.Exchange) bool {
	return tr.StringProp(domain.TextStateProp) == domain.TextOpen && tr.StringProp("wholeAt") != "" &&
		tr.StringProp("response") == clipHookText(x.Answer())
}

// addTurn makes the turn of an exchange that Bright did not see.
func (e *Extractor) addTurn(ctx context.Context, pane domain.Record, x transcript.Exchange, talk talkID, with string) (domain.Record, error) {
	return e.store.Create(store.CreatedAt(ctx, x.At()), "turn", "", newTurnProps(pane, x, talk, with, e.now()))
}

func newTurnProps(pane domain.Record, x transcript.Exchange, talk talkID, with string, now time.Time) map[string]any {
	prompt := clipHookText(x.Prompt())
	props := map[string]any{
		"title": promptTitle(prompt), "role": "user", "paneId": pane.ID, "harness": talk.tool, "unread": false,
	}
	for _, key := range []string{"taskId", "laneId"} {
		if v := strings.TrimSpace(pane.StringProp(key)); v != "" {
			props[key] = v
		}
	}
	for key, value := range textPatch(domain.Record{Kind: "turn", Props: map[string]any{"status": "working"}}, x, talk, with, now) {
		props[key] = value
	}
	return props
}
