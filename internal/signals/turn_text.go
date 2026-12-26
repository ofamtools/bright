package signals

import (
	"cmp"
	"context"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/transcript"
	"bright/internal/turntext"
)

// followFrom is how old a finished turn can be when Bright first says how whole its texts
// are. Older ones stay as they are; their text is read when they are shown.
const followFrom = 10 * time.Minute

// AwaitText adds to a patch how far the texts of a turn are, and reports whether it is time
// to look for the turns of this pane in what the tool saved.
func (e *Extractor) AwaitText(ctx context.Context, tr domain.Record, tool, status string, patch map[string]any) (look bool) {
	state := tr.StringProp(domain.TextStateProp)
	if state == "" && e.now().Sub(tr.CreatedAt) > followFrom && !domain.UnfinishedStatus(tr.StringProp("status")) {
		return false
	}
	look = status != "running" && transcript.Saves(tool) && !turntext.ScreenOnly(ctx, e.store)
	switch {
	case state == domain.TextWhole || domain.PromptFromAgent(tr): // a hook says it
	case status == "running", look && state == "":
		patch[domain.TextStateProp] = domain.TextOpen
	case !look:
		patch[domain.TextStateProp] = domain.TextScreen
	}
	return look
}

// markWhole says in the same write as the text that a turn is finished and complete.
func (e *Extractor) markWhole(patch map[string]any) {
	patch[domain.TextStateProp] = domain.TextWhole
	patch["wholeAt"] = e.now().UTC().Format(time.RFC3339Nano)
}

// hasOwnAnswer reports whether the agent itself gave an answer to this turn.
func hasOwnAnswer(turn domain.Record) bool {
	return domain.AnswerFromAgent(turn) && strings.TrimSpace(turn.StringProp("response")) != ""
}

// answeredWith says that the answer to a message is with another turn. What the screen showed is
// part of that answer, or none.
func answeredWith(patch map[string]any, turnID string) {
	patch[domain.AnsweredWithProp], patch["response"] = turnID, ""
}

// ending is what a tool said when the agent stopped.
type ending struct {
	open  bool // helpers that the agent started still run
	final bool // it said that none do
}

// write says in a patch how a turn ended. The helpers of an agent bring their results to the last
// message, so an earlier turn is over.
func (end ending) write(patch map[string]any, last bool) {
	by := ""
	switch {
	case !last:
		end.open, by = false, domain.OverByNext
	case end.final:
		by = domain.OverByAgent
	}
	patch[domain.HookOpenProp], patch[domain.OverByProp] = end.open, by
}

// Settle looks for the turns of a pane that no hook finished in what the tool saved. A turn
// keeps where its text is, not the text.
func (e *Extractor) Settle(ctx context.Context, paneID string) {
	defer e.hookPanes.lock(paneID)()
	e.settle(ctx, paneID, nil)
}

// settle is Settle with the pane locked. end is what the tool just said about its last message,
// if it did.
func (e *Extractor) settle(ctx context.Context, paneID string, end *ending) {
	pane, _ := e.paneRecord(ctx, paneID)
	over := pane.StringProp("runStatus") == "exited"
	finder := turntext.NewFinder(ctx, e.store, transcript.Tail)
	if end != nil {
		finder.AtRest()
	}
	turns := e.paneTurns(ctx, paneID)
	place := func(session, prompt string) string { return session + "/" + prompt }
	asked := map[string]string{} // the turn of each prompt, for those sent into its work
	for _, tr := range turns {
		if id := tr.StringProp("promptId"); id != "" {
			asked[place(tr.StringProp("sessionId"), id)] = tr.ID
		}
	}
	// turnOf is the turn of a prompt. A turn that a hook made may not know its place yet.
	turnOf := func(session, prompt string) string {
		for _, tr := range turns {
			if asked[place(session, prompt)] != "" {
				break
			}
			if tr.StringProp("promptId") != "" || tr.StringProp("sessionId") != session || tr.StringProp("transcriptPath") == "" {
				continue
			}
			if found, err := finder.Find(tr); err == nil {
				x := found.Exchange()
				asked[place(session, x.ID())] = tr.ID
			}
		}
		return asked[place(session, prompt)]
	}
	for _, tr := range turns {
		if tr.StringProp(domain.TextStateProp) != domain.TextOpen {
			if over && domain.TurnIsWhole(tr) && tr.BoolProp(domain.HookOpenProp) {
				_, _ = e.patchTurn(ctx, tr, paneEnded())
			}
			continue
		}
		patch := map[string]any{}
		found, err := finder.Find(tr)
		x := found.Exchange()
		switch {
		case err == nil && x.Done() && (over || !beforeItWentOn(tr, x)):
			patch = found.Pointer()
			session := patch["sessionId"].(string)
			asked[place(session, x.ID())] = tr.ID
			if with := x.With(); with != "" && !hasOwnAnswer(tr) {
				if id := turnOf(session, with); id != "" && id != tr.ID {
					answeredWith(patch, id)
				}
			}
			e.markWhole(patch)
			switch last := found.Last(); {
			case over:
				patch[domain.HookOpenProp], patch[domain.OverByProp] = false, domain.OverByPane
			case end != nil || !last:
				cmp.Or(end, &ending{}).write(patch, last)
			default:
				patch[domain.HookOpenProp] = false
			}
		case over, err != nil && !tr.BoolProp(domain.HookOpenProp) && !domain.UnfinishedStatus(tr.StringProp("status")):
			patch[domain.TextStateProp], patch[domain.HookOpenProp] = domain.TextScreen, false
		default:
			continue // it is still at work
		}
		_, _ = e.patchTurn(ctx, tr, patch)
	}
}

func paneEnded() map[string]any {
	return map[string]any{domain.HookOpenProp: false, domain.OverByProp: domain.OverByPane}
}

// PaneEnded closes a turn that waits for helpers of its agent, because the pane is gone.
func (e *Extractor) PaneEnded(ctx context.Context, turn domain.Record) {
	if domain.TurnIsWhole(turn) && turn.BoolProp(domain.HookOpenProp) {
		_, _ = e.patchTurn(ctx, turn, paneEnded())
	}
}
