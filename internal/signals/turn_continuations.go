package signals

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	turnowner "ofam.dev/mabuchii/internal/turns"
)

type continuationSpec struct {
	captureSource string
	status        string
	hookEvent     string
	end           ending
	last          bool
	extra         map[string]any
}

func (e *Extractor) splitContinuations(ctx context.Context) bool {
	if e.store == nil {
		return true
	}
	return e.store.SettingBool(ctx, domain.TurnSplitContinuationsSetting, true)
}

func chainHasReply(chain []domain.Record, reply string) bool {
	reply = strings.TrimSpace(reply)
	if reply == "" {
		return true
	}
	for _, tr := range chain {
		if !hasOwnAnswer(tr) {
			continue
		}
		resp := strings.TrimSpace(tr.StringProp("response"))
		if resp == reply || domain.JoinAnswers(resp, reply) == resp {
			return true
		}
		if slices.Contains(domain.Replies(resp), reply) {
			return true
		}
	}
	return false
}

func filterNewReplies(chain []domain.Record, raw string) []string {
	var out []string
	for _, reply := range domain.Replies(raw) {
		if chainHasReply(chain, reply) || slices.Contains(out, reply) {
			continue
		}
		out = append(out, reply)
	}
	return out
}

func finishedTurnStatus(turn domain.Record, fallback string) string {
	if st := strings.TrimSpace(turn.StringProp("status")); st != "" && !domain.UnfinishedStatus(st) {
		return st
	}
	return cmp.Or(fallback, "answered")
}

// appendContinuationTurns upgrades the root turn to turnPhase="start", demotes any prior
// child turn from "end" to "update", and appends one child turn per reply in newReplies
// with parentId pointing directly to rootID (flat chain, never nested grandchildren).
func (e *Extractor) appendContinuationTurns(
	ctx context.Context,
	turns []domain.Record,
	target domain.Record,
	newReplies []string,
	spec continuationSpec,
) (lastID string, created []domain.Record) {
	if len(newReplies) == 0 {
		return "", nil
	}
	rootID := domain.TurnRootID(target)
	root := target
	if rootID != target.ID {
		if idx := slices.IndexFunc(turns, func(tr domain.Record) bool { return tr.ID == rootID }); idx >= 0 {
			root = turns[idx]
		} else if e.store != nil {
			if rec, err := e.store.Get(ctx, domain.Ref{Kind: "turn", ID: rootID}); err == nil {
				root = rec
			}
		}
	}
	origPrompt, _ := domain.StripContinuedPrefix(root.StringProp("prompt"))
	chain := domain.TurnChain(turns, root)
	childStatus := cmp.Or(spec.status, finishedTurnStatus(root, "answered"))

	// Upgrade root to turnPhase="start" and close its hookOpen window.
	rootPatch := map[string]any{}
	if phase := domain.TurnPhase(root); phase == "" || phase == domain.TurnPhaseSingle {
		rootPatch[domain.TurnPhaseProp] = domain.TurnPhaseStart
	}
	if root.BoolProp(domain.HookOpenProp) {
		rootPatch[domain.HookOpenProp] = false
		rootPatch[domain.OverByProp] = domain.OverByNext
	}
	if root.StringProp(domain.TextStateProp) == domain.TextOpen {
		e.markWhole(rootPatch)
	}
	if domain.UnfinishedStatus(root.StringProp("status")) {
		rootPatch["status"] = childStatus
	}
	if len(rootPatch) > 0 {
		_, _ = e.patchTurn(ctx, root, rootPatch)
	}

	// Demote every existing sibling child to turnPhase="update" and close hookOpen.
	maxIdx := max(0, len(chain)-1)
	for _, tr := range chain {
		if idx := domain.TurnReplyIndex(tr); idx > maxIdx {
			maxIdx = idx
		}
		if tr.ID == rootID {
			continue
		}
		sibPatch := map[string]any{}
		if domain.TurnPhase(tr) != domain.TurnPhaseUpdate {
			sibPatch[domain.TurnPhaseProp] = domain.TurnPhaseUpdate
		}
		if tr.BoolProp(domain.HookOpenProp) {
			sibPatch[domain.HookOpenProp] = false
			sibPatch[domain.OverByProp] = domain.OverByNext
		}
		if tr.StringProp(domain.TextStateProp) == domain.TextOpen {
			e.markWhole(sibPatch)
		}
		if domain.UnfinishedStatus(tr.StringProp("status")) {
			sibPatch["status"] = childStatus
		}
		if len(sibPatch) > 0 {
			_, _ = e.patchTurn(ctx, tr, sibPatch)
		}
	}

	now := e.now().UTC()
	nextIdx := maxIdx + 1
	captureSrc := cmp.Or(spec.captureSource, domain.FromHook)
	for i, reply := range newReplies {
		isLast := i == len(newReplies)-1
		phase := domain.TurnPhaseUpdate
		if isLast {
			phase = domain.TurnPhaseEnd
		}
		props := map[string]any{
			domain.TurnParentIDProp:   rootID,
			domain.TurnPhaseProp:      phase,
			domain.TurnReplyIndexProp: nextIdx + i,
			"prompt":                  domain.FormatContinuedPrompt(origPrompt),
			"title":                   promptTitle(origPrompt),
			"response":                clipHookText(reply),
			"status":                  childStatus,
			"unread":                  true,
			"role":                    cmp.Or(root.StringProp("role"), target.StringProp("role"), "user"),
			"captureSource":           captureSrc,
			domain.TextStateProp:      domain.TextWhole,
			"wholeAt":                 now.Format(time.RFC3339Nano),
			domain.StoppedAtProp:      now.Format(time.RFC3339Nano),
		}
		for _, key := range []string{
			"initiatedBy", "paneId", "taskId", "laneId", "harness",
			"promptId", "sessionId", "transcriptPath", "source", "promptSource",
		} {
			if v := cmp.Or(strings.TrimSpace(root.StringProp(key)), strings.TrimSpace(target.StringProp(key))); v != "" {
				props[key] = v
			}
		}
		for _, key := range []string{"promptId", "sessionId", "transcriptPath"} {
			if v, _ := spec.extra[key].(string); strings.TrimSpace(v) != "" {
				props[key] = strings.TrimSpace(v)
			}
		}
		if captureSrc == domain.FromHook {
			props["hookAt"] = now.Format(time.RFC3339)
		}
		if spec.hookEvent != "" {
			props["hookEvent"] = spec.hookEvent
		}
		if isLast {
			spec.end.write(props, spec.last)
		} else {
			props[domain.HookOpenProp] = false
			props[domain.OverByProp] = domain.OverByNext
		}
		if made, err := turnowner.For(e.store).BeginProps(ctx, props); err == nil {
			lastID = made.ID
			created = append(created, made)
		}
	}
	return lastID, created
}
