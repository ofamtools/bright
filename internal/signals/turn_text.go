package signals

import (
	"cmp"
	"context"
	"slices"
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
// if it did. It also looks at whole turns that wait for helpers: nobody may have told Bright that
// the agent went on, or that it ended.
func (e *Extractor) settle(ctx context.Context, paneID string, end *ending) {
	pane, _ := e.paneRecord(ctx, paneID)
	over := pane.StringProp("runStatus") == "exited"
	finder := turntext.NewFinder(ctx, e.store, transcript.Tail)
	if end != nil {
		finder.AtRest()
	}
	turns := e.paneTurns(ctx, paneID)
	owners := newOwners(finder, turns)
	for _, tr := range slices.Clone(turns) {
		open, waits := tr.StringProp(domain.TextStateProp) == domain.TextOpen, domain.TurnIsWhole(tr) && tr.BoolProp(domain.HookOpenProp)
		if !open && !waits {
			continue
		}
		patch := map[string]any{}
		found, err := finder.Find(tr)
		x := found.Exchange()
		quiet := e.quietTooLong(ctx, tr, found.Changed())
		switch wentOn := err == nil && x.Done() && !beforeItWentOn(tr, x); {
		case wentOn, open && err == nil && x.Done() && (over || quiet):
			patch = found.Pointer()
			e.mirrorPaneSession(ctx, paneID, patch)
			session := patch["sessionId"].(string)
			owners.note(session, x.ID(), tr.ID)
			if id := owners.of(tr, session, x); id == "" {
				e.keepAnswer(patch, tr, x)
			} else if !hasOwnAnswer(tr) {
				answeredWith(patch, id)
			}
			e.markWhole(patch)
			switch last := found.Last(); {
			case over:
				patch[domain.HookOpenProp], patch[domain.OverByProp] = false, domain.OverByPane
			case end != nil || !last:
				cmp.Or(end, &ending{}).write(patch, last)
			case quiet:
				patch[domain.HookOpenProp], patch[domain.OverByProp] = false, domain.OverByQuiet
			default:
				patch[domain.HookOpenProp] = false
			}
		case waits && over:
			patch = waitedLongEnough(tr, domain.OverByPane)
		case waits && err == nil && !found.Last():
			patch = waitedLongEnough(tr, domain.OverByNext)
		case waits && quiet:
			patch = waitedLongEnough(tr, domain.OverByQuiet)
		case open && over && err != nil && domain.PromptFromAgent(tr) && hasOwnAnswer(tr):
			// The conversation is longer than what is read of it here, but a hook gave both texts.
			e.markWhole(patch)
			patch[domain.HookOpenProp], patch[domain.OverByProp] = false, domain.OverByPane
		case open && (over || err != nil && !tr.BoolProp(domain.HookOpenProp) && !domain.UnfinishedStatus(tr.StringProp("status"))):
			patch[domain.TextStateProp], patch[domain.HookOpenProp] = domain.TextScreen, false
		default:
			continue // it is still at work
		}
		if now, err := e.patchTurn(ctx, tr, patch); err == nil {
			owners.changed(now)
		}
	}
}

func (e *Extractor) mirrorPaneSession(ctx context.Context, paneID string, ptr map[string]any) {
	if e.store == nil || paneID == "" {
		return
	}
	if pane, err := e.store.Get(ctx, domain.Ref{Kind: "pane", ID: paneID}); err == nil {
		patch := map[string]any{}
		for _, k := range []string{"sessionId", "transcriptPath"} {
			if v, _ := ptr[k].(string); strings.TrimSpace(v) != "" && pane.StringProp(k) != strings.TrimSpace(v) {
				patch[k] = strings.TrimSpace(v)
			}
		}
		if len(patch) > 0 {
			_, _ = e.store.Patch(ctx, pane.Ref(), patch)
		}
	}
}

// keepAnswer stores the answer of the file when nobody would read it there: readers take what is
// stored, or the file does not say that its last text is the answer. No reply that a hook gave is
// lost.
func (e *Extractor) keepAnswer(patch map[string]any, turn domain.Record, x transcript.Exchange) {
	if turn.StringProp(domain.AnsweredWithProp) != "" && x.Answer() != "" {
		patch[domain.AnsweredWithProp] = ""
	}
	if x.Answer() == "" || !readsStored(turn) && !x.ByRest() {
		return
	}
	before := ""
	if hasOwnAnswer(turn) {
		before = strings.TrimSpace(turn.StringProp("response"))
	}
	text := before
	for _, reply := range domain.Replies(x.Answer()) {
		if !strings.Contains(text, reply) {
			text = domain.JoinAnswers(text, reply)
		}
	}
	if text = clipHookText(text); text == before {
		return
	}
	patch["response"], patch["captureSource"] = text, domain.FromTranscript
	patch[domain.ReplyTimesProp] = domain.AddReplyTime(turn, x.End())
}

// quietTooLong reports whether a turn waited for helpers of its agent as long as the setting
// says, and the agent wrote nothing to its file in that time.
func (e *Extractor) quietTooLong(ctx context.Context, turn domain.Record, changed time.Time) bool {
	since, err := time.Parse(time.RFC3339Nano, turn.StringProp("wholeAt"))
	if err != nil || !turn.BoolProp(domain.HookOpenProp) {
		return false
	}
	if changed.After(since) {
		since = changed
	}
	minutes := 60
	if rec, err := e.store.Get(ctx, domain.Ref{Kind: "setting", ID: domain.TurnQuietSetting}); err == nil {
		minutes = rec.IntProp("value")
	}
	return minutes > 0 && e.now().Sub(since) >= time.Duration(minutes)*time.Minute
}

// waitedLongEnough ends the wait of a turn whose text is known. Nothing happened in the turn, so
// it keeps its place in lists: updatedAt stays the same.
func waitedLongEnough(turn domain.Record, by string) map[string]any {
	return map[string]any{domain.HookOpenProp: false, domain.OverByProp: by, "updatedAt": turn.UpdatedAt.UTC().Format(time.RFC3339Nano)}
}

// PaneEnded closes a turn that waits for helpers of its agent, or an open screen-only turn,
// because the pane is gone.
func (e *Extractor) PaneEnded(ctx context.Context, turn domain.Record) {
	if domain.TurnIsWhole(turn) && turn.BoolProp(domain.HookOpenProp) {
		_, _ = e.patchTurn(ctx, turn, waitedLongEnough(turn, domain.OverByPane))
		return
	}
	if turn.StringProp(domain.TextStateProp) == domain.TextOpen && !transcript.Saves(turn.StringProp("harness")) && !domain.PromptFromAgent(turn) {
		_ = e.store.CorrectStatus(ctx, turn, domain.TextStateProp, domain.TextScreen)
	}
}

// CloseSupersededOpenScreenTurns transitions older textState="open" turns on panes whose
// harness does not save transcripts (e.g. shell) to textState="screen" so they never stay
// permanently open after a newer turn supersedes them. newest has the newest turn of each pane;
// turns of a pane that is not in it, and turns without a pane, are left alone.
func (e *Extractor) CloseSupersededOpenScreenTurns(ctx context.Context, paneID, tool string, newest map[string]domain.Record) {
	if len(newest) == 0 || transcript.Saves(tool) {
		return
	}
	q := domain.Query{Kind: "turn", IncludeArchived: true}
	if paneID != "" {
		q.Filters = map[string]string{"paneId": paneID}
	}
	turns, err := e.store.List(ctx, q)
	if err != nil {
		return
	}
	for _, tr := range turns {
		if tr.StringProp(domain.TextStateProp) != domain.TextOpen || domain.PromptFromAgent(tr) || transcript.Saves(tr.StringProp("harness")) {
			continue
		}
		if last, ok := newest[tr.StringProp("paneId")]; ok && last.ID != tr.ID {
			_ = e.store.CorrectStatus(ctx, tr, domain.TextStateProp, domain.TextScreen)
		}
	}
}

// waitingPanes are the panes with a turn that was whole and waits for helpers of its agent.
func (e *Extractor) waitingPanes(ctx context.Context) (out []string) {
	if turntext.ScreenOnly(ctx, e.store) {
		return nil
	}
	turns, _ := e.store.List(ctx, domain.Query{Kind: "turn"})
	for _, tr := range turns {
		if pane := tr.StringProp("paneId"); pane != "" && tr.BoolProp(domain.HookOpenProp) && tr.StringProp("wholeAt") != "" && !slices.Contains(out, pane) {
			out = append(out, pane)
		}
	}
	return out
}
