package signals

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/turntext"
	"ofam.dev/o-agentkit/transcript"
)

const followFrom = 10 * time.Minute

func (e *Extractor) AwaitText(ctx context.Context, tr domain.Record, tool, status string, patch map[string]any) (look bool) {
	state := tr.StringProp(domain.TextStateProp)
	if state == "" && e.now().Sub(tr.CreatedAt) > followFrom && !domain.UnfinishedStatus(tr.StringProp("status")) {
		return false
	}
	look = status != "running" && transcript.Saves(tool) && !turntext.ScreenOnly(ctx, e.store)
	switch {
	case state == domain.TextWhole || domain.PromptFromAgent(tr):
	case status == "running", look && state == "":
		patch[domain.TextStateProp] = domain.TextOpen
	case !look:
		patch[domain.TextStateProp] = domain.TextScreen
	}
	return look
}

func (e *Extractor) markWhole(patch map[string]any) {
	patch[domain.TextStateProp], patch["wholeAt"] = domain.TextWhole, e.now().UTC().Format(time.RFC3339Nano)
}

func hasOwnAnswer(turn domain.Record) bool {
	return domain.AnswerFromAgent(turn) && strings.TrimSpace(turn.StringProp("response")) != ""
}

func answeredWith(patch map[string]any, turnID string) {
	patch[domain.AnsweredWithProp], patch["response"] = turnID, ""
}

type ending struct {
	open, final bool
}

func (end *ending) close() { end.open = false }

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

func (e *Extractor) Settle(ctx context.Context, paneID string) {
	defer e.hookPanes.lock(paneID)()
	e.settle(ctx, paneID, nil)
}

func (e *Extractor) settle(ctx context.Context, paneID string, end *ending) {
	ctx = domain.WithBackgroundOrigin(ctx, "Signals")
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
			var splitReplies []string
			if id := owners.of(tr, session, x); id == "" {
				splitReplies = e.keepAnswer(ctx, turns, patch, tr, x)
			} else if !hasOwnAnswer(tr) {
				answeredWith(patch, id)
			}
			e.markWhole(patch)
			last := found.Last()
			switch {
			case over:
				patch[domain.HookOpenProp], patch[domain.OverByProp] = false, domain.OverByPane
			case end != nil || !last:
				cmp.Or(end, &ending{}).write(patch, last)
			case quiet:
				patch[domain.HookOpenProp], patch[domain.OverByProp] = false, domain.OverByQuiet
			default:
				patch[domain.HookOpenProp] = false
			}
			if len(splitReplies) > 0 {
				patch[domain.HookOpenProp] = false
				patch[domain.OverByProp] = domain.OverByNext
				if now, err := e.patchTurn(ctx, tr, patch); err == nil {
					owners.changed(now)
					tr = now
				}
				childEnd := ending{}
				if end != nil {
					childEnd = *end
				}
				if over || quiet {
					childEnd.close()
				}
				_, created := e.appendContinuationTurns(ctx, turns, tr, splitReplies, continuationSpec{
					captureSource: domain.FromTranscript,
					status:        finishedTurnStatus(tr, "answered"),
					end:           childEnd,
					last:          last,
					extra:         patch,
				})
				turns = append(turns, created...)
				continue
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
	pane, err := e.store.Get(ctx, domain.Ref{Kind: "pane", ID: paneID})
	if err != nil {
		return
	}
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

func (e *Extractor) keepAnswer(ctx context.Context, turns []domain.Record, patch map[string]any, turn domain.Record, x transcript.Exchange) []string {
	if turn.StringProp(domain.AnsweredWithProp) != "" && x.Answer() != "" {
		patch[domain.AnsweredWithProp] = ""
	}
	multiSplit := e.splitContinuations(ctx) && len(domain.Replies(x.Answer())) > 1
	if x.Answer() == "" || !readsStored(turn) && !x.ByRest() && !multiSplit {
		return nil
	}
	if e.splitContinuations(ctx) {
		replies := domain.Replies(x.Answer())
		if len(replies) == 0 {
			return nil
		}
		chain := domain.TurnChain(turns, turn)
		if hasOwnAnswer(turn) {
			return filterNewReplies(chain, x.Answer())
		}
		patch["response"] = clipHookText(replies[0])
		patch["captureSource"] = domain.FromTranscript
		patch[domain.ReplyTimesProp] = domain.AddReplyTime(turn, x.End())
		if len(replies) > 1 {
			patch[domain.TurnPhaseProp] = domain.TurnPhaseStart
			var extra []string
			for _, reply := range replies[1:] {
				if !chainHasReply(chain, reply) && reply != replies[0] && !slices.Contains(extra, reply) {
					extra = append(extra, reply)
				}
			}
			return extra
		}
		return nil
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
		return nil
	}
	patch["response"], patch["captureSource"], patch[domain.ReplyTimesProp] = text, domain.FromTranscript, domain.AddReplyTime(turn, x.End())
	return nil
}

func (e *Extractor) quietTooLong(ctx context.Context, turn domain.Record, changed time.Time) bool {
	since, err := time.Parse(time.RFC3339Nano, turn.StringProp("wholeAt"))
	if err != nil || !turn.BoolProp(domain.HookOpenProp) {
		return false
	}
	if changed.After(since) {
		since = changed
	}
	minutes := e.store.SettingInt(ctx, domain.TurnQuietSetting, 60)
	return minutes > 0 && e.now().Sub(since) >= time.Duration(minutes)*time.Minute
}

func waitedLongEnough(turn domain.Record, by string) map[string]any {
	return map[string]any{domain.HookOpenProp: false, domain.OverByProp: by, "updatedAt": turn.UpdatedAt.UTC().Format(time.RFC3339Nano)}
}

func (e *Extractor) PaneEnded(ctx context.Context, turn domain.Record) {
	if domain.TurnIsWhole(turn) && turn.BoolProp(domain.HookOpenProp) {
		_, _ = e.patchTurn(ctx, turn, waitedLongEnough(turn, domain.OverByPane))
	} else if turn.StringProp(domain.TextStateProp) == domain.TextOpen && !transcript.Saves(turn.StringProp("harness")) && !domain.PromptFromAgent(turn) {
		_ = e.store.CorrectStatus(ctx, turn, domain.TextStateProp, domain.TextScreen)
	}
}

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
