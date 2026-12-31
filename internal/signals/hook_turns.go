package signals

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
	turnowner "ofam.dev/mabuchii/internal/turns"
	"ofam.dev/mabuchii/internal/turntext"
	"ofam.dev/o-agentkit/transcript"
)

const (
	// maxHookText bounds a stored prompt or answer. It is far above any normal one.
	maxHookText = 200_000

	// promptSourceHook marks a turn whose prompt came from the tool itself.
	promptSourceHook = domain.FromHook
)

var (
	// typedTurnWait is how long a prompt waits for the turn that the keyboard or
	// pane.send is about to create for it. The tool does not wait for this.
	typedTurnWait = 1200 * time.Millisecond
	typedTurnPoll = 100 * time.Millisecond
)

// paneLocks lets the events of one pane be handled one after the other.
type paneLocks struct {
	mu    sync.Mutex
	panes map[string]*sync.Mutex
}

func (l *paneLocks) lock(paneID string) (unlock func()) {
	l.mu.Lock()
	if l.panes == nil {
		l.panes = map[string]*sync.Mutex{}
	}
	pane := l.panes[paneID]
	if pane == nil {
		pane = &sync.Mutex{}
		l.panes[paneID] = pane
	}
	l.mu.Unlock()
	pane.Lock()
	return pane.Unlock
}

// HookHolds reports what the screen of a pane must leave alone on its newest turn: the
// answer, because the tool gave it or is about to, and the status of a finished turn.
func HookHolds(turn domain.Record) (answer, status bool) {
	fromTool := domain.PromptFromAgent(turn)
	open := turn.BoolProp("hookOpen")
	given := domain.AnswerFromAgent(turn) &&
		(strings.TrimSpace(turn.StringProp("response")) != "" || strings.TrimSpace(turn.StringProp("summary")) != "")
	return given || (fromTool && open) || turn.StringProp(domain.AnsweredWithProp) != "", fromTool && !open && !domain.UnfinishedStatus(turn.StringProp("status"))
}

// recordToolTurn writes the prompt or the answer of a tool's event to the right turn of
// the pane. ours is false when the event is of another agent, for example one that the
// agent of this pane runs as a command; nothing is written then.
func (e *Extractor) recordToolTurn(ctx context.Context, pane domain.Record, ev *HookEvent) (turnID string, ours bool) {
	if has, tool := hookTool(pane.StringProp("harness")), hookTool(ev.Harness); has != "" && tool != "" && has != tool {
		return "", false
	}
	if turntext.ScreenOnly(ctx, e.store) {
		return "", true
	}
	defer e.hookPanes.lock(pane.ID)()

	turns := e.paneTurns(ctx, pane.ID)
	current, hasCurrent := latestHookTurn(turns)
	otherSession := hasCurrent && ev.SessionID != "" && current.StringProp("sessionId") != "" &&
		current.StringProp("sessionId") != ev.SessionID
	busy := slices.ContainsFunc(turns, func(tr domain.Record) bool { return tr.BoolProp(domain.HookOpenProp) })

	if ev.step == stepPrompt {
		tid, ok := e.recordToolPrompt(ctx, pane, ev, otherSession, busy)
		if ok && tid != "" {
			e.autoResumeSpawnedAgentTasks(ctx, pane, tid)
		}
		return tid, ok
	}
	if otherSession {
		return "", !busy && ev.step == ""
	}
	target, ok := answeredTurn(turns, *ev)
	// A local command has no UserPromptSubmit. Its SessionEnd belongs
	// to the submitted command, not the last prompt the model received.
	if ev.step == stepEnd && ev.goesOn && len(turns) > 0 {
		last := turns[len(turns)-1]
		if domain.LocalCommandMarker(last) != "" && strings.TrimSpace(last.StringProp("prompt")) == "/"+ev.endReason &&
			last.StringProp("status") != "failed" && !last.BoolProp("archived") {
			target, ok = last, true
			ev.State = "done"
		}
	}
	var owners *owners
	var ended *stopped
	known := true
	if ev.step == stepAnswer || ev.step == stepFailure || ev.step == stepInterrupt {
		owners, ended, ok = e.stoppedOn(ctx, turns, *ev)
		target, known = ended.work()
	}
	if !ok {
		if isAgentTaskTransitionState(ev.State) {
			e.autoUpdateSpawnedAgentTasks(ctx, pane, ev.State, strings.TrimSpace(ev.Response), "")
		}
		return "", true
	}
	patch := map[string]any{"hookEvent": ev.Event}
	if ev.State != "" {
		patch["status"] = domain.TurnStatus(target.StringProp("status"), ev.State, 0)
	}
	if ev.step != "" {
		patch[domain.StoppedAtProp] = e.now().UTC().Format(time.RFC3339Nano)
	}
	if owners != nil {
		if id := owners.ownID(target); id != "" {
			patch["promptId"] = id
		}
	}
	switch ev.step {
	case stepAnswer, stepFailure:
		before, last := "", !ended.goesOn()
		if !known {
			ev.Response = "" // a wrong answer is worse than none
		}
		if hasOwnAnswer(target) {
			before = strings.TrimSpace(target.StringProp("response"))
		}
		if ev.step == stepAnswer && ev.Response == "" && known {
			ev.Response, last = e.answerInFile(ctx, turns, target, *ev, patch)
			defer func() { e.settle(ctx, pane.ID, &ending{open: ev.background, final: ev.final}) }()
		}
		ev.Response = clipHookText(ev.Response)
		fullResponse := strings.TrimSpace(ev.Response)
		syncedTurnID := target.ID
		if ev.step == stepAnswer && fullResponse != "" {
			defer e.consumePendingSingleUseHandoff(ctx, pane)
			defer e.autoAnswerSpawnedQuestions(ctx, pane, fullResponse, target.ID)
		}
		if fullResponse != "" || isAgentTaskTransitionState(ev.State) {
			evState := ev.State
			defer func() {
				e.autoUpdateSpawnedAgentTasks(ctx, pane, evState, fullResponse, syncedTurnID)
			}()
		}
		if ev.step == stepFailure && before != "" {
			ev.Response = ""
		}
		splitOn := e.splitContinuations(ctx)
		if ev.Response != "" && splitOn && hasOwnAnswer(target) {
			chain := domain.TurnChain(turns, target)
			if newReplies := filterNewReplies(chain, ev.Response); len(newReplies) > 0 {
				childStatus := finishedTurnStatus(target, "answered")
				if ev.State != "" {
					childStatus = domain.TurnStatus("working", ev.State, 0)
				}
				childID, _ := e.appendContinuationTurns(ctx, turns, target, newReplies, continuationSpec{
					captureSource: domain.FromHook,
					status:        childStatus,
					hookEvent:     ev.Event,
					end:           ending{open: ev.background, final: ev.final},
					last:          last,
					extra:         patch,
				})
				e.settleOtherHookTurns(ctx, turns, target, owners, ended, ev.Response)
				syncedTurnID = cmp.Or(childID, target.ID)
				return syncedTurnID, true
			}
			// Duplicate continuation text: update lifecycle state only without duplicating response.
			ev.Response = ""
		}
		var splitTail []string
		if ev.Response != "" {
			if splitOn && !hasOwnAnswer(target) {
				if replies := domain.Replies(ev.Response); len(replies) > 1 {
					ev.Response = clipHookText(replies[0])
					splitTail = replies[1:]
				}
			}
			patch["response"] = clipHookText(domain.JoinAnswers(before, ev.Response))
			if joined := patch["response"].(string); joined != before {
				patch[domain.ReplyTimesProp] = domain.AddReplyTime(target, e.now())
			}
			patch["captureSource"] = "hook"
			patch["hookAt"] = e.now().UTC().Format(time.RFC3339)
			if target.StringProp(domain.AnsweredWithProp) != "" {
				patch[domain.AnsweredWithProp] = ""
			}
		}
		ending{open: ev.background, final: ev.final}.write(patch, last)
		if domain.PromptFromAgent(target) && (before != "" || ev.Response != "") {
			e.markWhole(patch)
		}
		if len(splitTail) > 0 {
			patch[domain.TurnPhaseProp] = domain.TurnPhaseStart
			patch[domain.HookOpenProp] = false
			patch[domain.OverByProp] = domain.OverByNext
		}
		e.settleOtherHookTurns(ctx, turns, target, owners, ended, ev.Response)
		if len(splitTail) > 0 {
			if updated, err := e.patchTurn(ctx, target, patch); err == nil {
				target = updated
			}
			childStatus := finishedTurnStatus(target, "answered")
			if ev.State != "" {
				childStatus = domain.TurnStatus("working", ev.State, 0)
			}
			childID, _ := e.appendContinuationTurns(ctx, turns, target, splitTail, continuationSpec{
				captureSource: domain.FromHook,
				status:        childStatus,
				hookEvent:     ev.Event,
				end:           ending{open: ev.background, final: ev.final},
				last:          last,
				extra:         patch,
			})
			syncedTurnID = cmp.Or(childID, target.ID)
			return syncedTurnID, true
		}
	case stepInterrupt, stepEnd:
		patch[domain.HookOpenProp], patch[domain.OverByProp] = false, domain.OverByAgent
		if ev.State == "done" || target.StringProp(domain.TextStateProp) == domain.TextOpen && !transcript.Saves(ev.Harness) {
			e.markWhole(patch) // else the saved conversation has what it wrote until then
		}
		if isAgentTaskTransitionState(ev.State) {
			evState, resp := ev.State, strings.TrimSpace(ev.Response)
			defer e.autoUpdateSpawnedAgentTasks(ctx, pane, evState, resp, target.ID)
		}
	default:
		if isAgentTaskTransitionState(ev.State) {
			evState, resp := ev.State, strings.TrimSpace(ev.Response)
			defer e.autoUpdateSpawnedAgentTasks(ctx, pane, evState, resp, target.ID)
		}
	}
	_, _ = e.patchTurn(ctx, target, patch)
	return target.ID, true
}

// recordToolPrompt corrects the turn that Mabuchii made for this prompt from the keyboard
// or pane.send, or makes one. A message that the tool wrote itself goes on with the
// current turn.
func (e *Extractor) recordToolPrompt(ctx context.Context, pane domain.Record, ev *HookEvent, otherSession, busy bool) (string, bool) {
	text := clipHookText(typedPrompt(ev.Prompt))
	ev.Prompt = text
	turns := e.paneTurns(ctx, pane.ID)
	current, hasCurrent := latestHookTurn(turns)
	resume := func() (string, bool) {
		_, _ = e.patchTurn(ctx, current, map[string]any{"status": "working", domain.HookOpenProp: true, domain.OverByProp: "", domain.StoppedAtProp: "", "hookEvent": ev.Event, domain.TextStateProp: domain.TextOpen})
		return current.ID, true
	}
	if text == "" {
		if otherSession || !hasCurrent {
			return "", !busy
		}
		return resume()
	}
	currentPrompt, _ := domain.StripContinuedPrefix(current.StringProp("prompt"))
	repeated := hasCurrent && !otherSession && currentPrompt == text
	typed, found := typedTurn(turns, text, e.now())
	for waited := time.Duration(0); !found && waited < typedTurnWait; waited += typedTurnPoll {
		time.Sleep(typedTurnPoll)
		typed, found = typedTurn(e.paneTurns(ctx, pane.ID), text, e.now())
	}
	switch {
	case !found && otherSession && busy:
		return "", false // nobody typed it here: an agent run by the agent of this pane
	case repeated && ev.PromptID != "" && ev.PromptID == current.StringProp("promptId") && !(found && typedPrompt(typed.StringProp("prompt")) == text):
		return resume() // the same event a second time, not the same words sent again
	case !found && repeated && ev.PromptID == "":
		return resume() // Antigravity repeats the last prompt when it wakes itself up
	}

	props := map[string]any{
		"prompt":        text,
		"promptSource":  promptSourceHook,
		"status":        "working",
		"captureSource": "hook",
		"hookOpen":      true,
		"textState":     domain.TextOpen,
		"hookEvent":     ev.Event,
		"hookAt":        e.now().UTC().Format(time.RFC3339),
	}
	// The agent has begun with this message. What its helpers bring later belongs to it, so an
	// earlier turn that waited for them is over, also when they never end.
	for _, tr := range turns {
		if tr.BoolProp(domain.HookOpenProp) && domain.TurnIsWhole(tr) {
			_, _ = e.patchTurn(ctx, tr, map[string]any{domain.HookOpenProp: false, domain.OverByProp: domain.OverByNext})
		}
	}
	if ev.SessionID != "" {
		props["sessionId"] = ev.SessionID
	}
	if ev.PromptID != "" {
		props["promptId"] = ev.PromptID
	}
	if ev.TranscriptPath != "" {
		props["transcriptPath"] = ev.TranscriptPath
	}
	if hasCurrent && !otherSession && !(found && domain.TurnIsWhole(typed)) { // else it goes on with that one
		e.runBegan(ctx, current, *ev)
	}
	if found {
		// What the screen showed until now belongs to the turn before.
		props["response"] = ""
		for _, key := range []string{domain.AnsweredWithProp, domain.OverByProp, domain.StoppedAtProp} {
			if typed.StringProp(key) != "" {
				props[key] = ""
			}
		}
		if typed.StringProp("harness") == "" { // without it nobody can read the file
			props["harness"] = ev.Harness
		}
		if strings.TrimSpace(typed.StringProp("initiatedBy")) == "" {
			props["initiatedBy"] = domain.TurnInitiatedByForPane(pane)
		}
		if lid := cmp.Or(strings.TrimSpace(pane.StringProp("laneId")), strings.TrimSpace(ev.LaneID)); lid != "" && strings.TrimSpace(typed.StringProp("laneId")) == "" {
			props["laneId"] = lid
		}
		if typed.StringProp("prompt") != text {
			if _, titled := typed.Props["title"]; titled {
				props["title"] = promptTitle(text)
			}
			if typed.StringProp("promptSummary") != "" {
				props["promptSummary"] = domain.BuildOutgoingPromptSummary(text)
			}
			if typed.StringProp("summary") != "" {
				props["summary"] = ""
			}
		}
		_, err := e.patchTurn(ctx, typed, props)
		return typed.ID, err == nil
	}

	props["title"] = promptTitle(text)
	props["role"] = "user"
	props["unread"] = true
	props["paneId"] = pane.ID
	props["initiatedBy"] = domain.TurnInitiatedByForPane(pane)
	if harness := strings.TrimSpace(pane.StringProp("harness")); harness != "" && harness != "shell" {
		props["harness"] = harness
	} else {
		props["harness"] = ev.Harness
	}
	for key, given := range map[string]string{"taskId": ev.TaskID, "laneId": ev.LaneID} {
		if v := strings.TrimSpace(pane.StringProp(key)); v != "" {
			props[key] = v
		} else if given != "" {
			props[key] = given
		}
	}
	made, err := turnowner.For(e.store).BeginProps(ctx, props)
	return made.ID, err == nil
}

// LockTurns keeps hooks from writing the turns of a pane until unlock, so that the reader
// of the screen does not write over an answer that came in since it looked.
func (e *Extractor) LockTurns(paneID string) (unlock func()) {
	return turnowner.For(e.store).LockPane(paneID)
}

// consumePendingSingleUseHandoff verifies consumption of any unconsumed singleUse handoff
// linked to pane once the agent completes a turn with a real response.
func (e *Extractor) consumePendingSingleUseHandoff(ctx context.Context, pane domain.Record) {
	if e.store == nil {
		return
	}
	handoffID := strings.TrimSpace(pane.StringProp("handoffId"))
	if handoffID == "" {
		return
	}
	rec, err := e.store.Get(ctx, domain.Ref{Kind: domain.HandoffKind, ID: handoffID})
	if err != nil || rec.BoolProp("archived") {
		return
	}
	if !domain.IsSingleUseHandoff(rec) || domain.HandoffStatus(rec) == domain.HandoffStatusConsumed {
		return
	}
	_, _ = store.ConsumeHandoff(store.Automatic(ctx), e.store, handoffID, pane.ID)
}

// autoAnswerSpawnedQuestions populates answer & status on any open My Question linked to
// pane (via paneId or a relation) once the spawned #ask agent finishes a turn with a reply.
func (e *Extractor) autoAnswerSpawnedQuestions(ctx context.Context, pane domain.Record, response, turnID string) {
	response = strings.TrimSpace(response)
	if e.store == nil || pane.ID == "" || response == "" {
		return
	}
	if !e.store.SettingBool(ctx, domain.AutoAnswerSpawnedQuestionsSetting, true) {
		return
	}
	seen := map[string]bool{}
	var candidates []domain.Record
	add := func(rec domain.Record) {
		if rec.Kind != "question" || rec.ID == "" || seen[rec.ID] || rec.BoolProp("archived") {
			return
		}
		seen[rec.ID] = true
		candidates = append(candidates, rec)
	}
	if byPane, err := e.store.List(ctx, domain.Query{Kind: "question", Filters: map[string]string{"paneId": pane.ID}}); err == nil {
		for _, q := range byPane {
			add(q)
		}
	}
	if rels, err := e.store.Related(ctx, domain.Ref{Kind: "pane", ID: pane.ID}, ""); err == nil {
		for _, rel := range rels {
			other := rel.To
			if other.Kind == "pane" && other.ID == pane.ID {
				other = rel.From
			}
			if other.Kind != "question" || other.ID == "" || seen[other.ID] {
				continue
			}
			if q, gerr := e.store.Get(ctx, other); gerr == nil {
				add(q)
			}
		}
	}
	autoCtx := store.Automatic(ctx)
	for _, q := range candidates {
		if q.StringProp("questionKind") != "my_question" {
			continue
		}
		if strings.TrimSpace(q.StringProp("status")) != "open" {
			continue
		}
		if strings.TrimSpace(q.StringProp("answer")) != "" {
			continue
		}
		patch := map[string]any{
			"answer": response,
			"status": "answered",
			"unread": true,
		}
		if turnID != "" && strings.TrimSpace(q.StringProp("turnId")) == "" {
			patch["turnId"] = turnID
		}
		_, _ = e.store.Patch(autoCtx, q.Ref(), patch)
	}
}

func (e *Extractor) patchTurn(ctx context.Context, turn domain.Record, patch map[string]any) (domain.Record, error) {
	return turnowner.For(e.store).Patch(ctx, turn, patch)
}

// paneTurns are the turns of a pane, oldest first.
func (e *Extractor) paneTurns(ctx context.Context, paneID string) []domain.Record {
	turns, _ := e.store.List(ctx, domain.Query{Kind: "turn", IncludeArchived: true, Filters: map[string]string{"paneId": paneID}})
	slices.SortStableFunc(turns, func(a, b domain.Record) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return turns
}

// latestHookTurn is the last turn whose prompt came from the tool.
func latestHookTurn(turns []domain.Record) (domain.Record, bool) {
	for _, tr := range slices.Backward(turns) {
		if domain.PromptFromAgent(tr) {
			return tr, true
		}
	}
	return domain.Record{}, false
}

// answeredTurn is the turn that an event after a prompt is about: the one with its
// prompt ID, else the one with its prompt, else the last one the tool started. Prompts
// that are typed but still queued are newer, and are not it.
func answeredTurn(turns []domain.Record, ev HookEvent) (domain.Record, bool) {
	asked := typedPrompt(ev.Prompt)
	for _, same := range []func(domain.Record) bool{
		func(tr domain.Record) bool { return ev.PromptID != "" && tr.StringProp("promptId") == ev.PromptID },
		func(tr domain.Record) bool {
			prompt, _ := domain.StripContinuedPrefix(tr.StringProp("prompt"))
			return asked != "" && prompt == asked
		},
	} {
		for _, tr := range slices.Backward(turns) {
			if domain.PromptFromAgent(tr) && same(tr) {
				return tr, true
			}
		}
	}
	if tr, ok := latestHookTurn(turns); ok {
		return tr, true
	}
	if len(turns) == 0 {
		return domain.Record{}, false
	}
	return turns[len(turns)-1], true
}

// typedTurn finds the turn that Mabuchii made for a prompt before the tool reported it. The
// keyboard's text can be wrong (keys of an editor mode, completions, history), so after
// an equal text a similar one counts, and then the turn made at this very moment.
func typedTurn(turns []domain.Record, text string, now time.Time) (domain.Record, bool) {
	last, hasLast := latestHookTurn(turns)
	var open []domain.Record
	for _, tr := range turns {
		switch {
		case domain.PromptFromAgent(tr), domain.CompletedCommand(tr) != "",
			domain.AnswerFromAgent(tr) && strings.TrimSpace(tr.StringProp("response")) != "",
			hasLast && tr.CreatedAt.Before(last.CreatedAt.Add(-2*time.Second)),
			!hasLast && !domain.UnfinishedStatus(tr.StringProp("status")) && now.Sub(tr.CreatedAt) > 10*time.Minute:
			continue
		}
		open = append(open, tr)
	}
	want := strings.Join(strings.Fields(text), " ")
	best, bestScore := domain.Record{}, 0.6
	for _, tr := range open {
		got := strings.Join(strings.Fields(typedPrompt(tr.StringProp("prompt"))), " ")
		if got == want {
			return tr, true
		}
		if score := turntext.Likeness(got, want); score > bestScore {
			best, bestScore = tr, score
		}
	}
	if best.ID != "" {
		return best, true
	}
	if n := len(open); n > 0 && now.Sub(open[n-1].CreatedAt) < 3*time.Second {
		return open[n-1], true
	}
	return domain.Record{}, false
}

func promptTitle(text string) string {
	text, _ = domain.StripContinuedPrefix(text)
	line, _, _ := strings.Cut(text, "\n")
	if r := []rune(strings.TrimSpace(line)); len(r) > 64 {
		return string(r[:63]) + "…"
	} else {
		return string(r)
	}
}

// settleOtherHookTurns closes or links earlier turns that ran alongside target, skipping
// sibling turns in target's own continuation chain.
func (e *Extractor) settleOtherHookTurns(ctx context.Context, turns []domain.Record, target domain.Record, owners *owners, ended *stopped, response string) {
	rootID := domain.TurnRootID(target)
	for _, tr := range turns {
		if tr.ID == target.ID || domain.TurnRootID(tr) == rootID {
			continue
		}
		lost := owners.lost(tr)
		if ended.before(tr) && !lost {
			continue // it has its own answer, or none yet
		}
		patch := map[string]any{}
		if lost {
			patch["status"], patch[domain.TextStateProp] = "idle", domain.TextScreen
		}
		if tr.BoolProp(domain.HookOpenProp) {
			patch[domain.HookOpenProp], patch[domain.OverByProp] = false, domain.OverByNext
		}
		open := tr.StringProp(domain.TextStateProp) == domain.TextOpen
		switch {
		case hasOwnAnswer(tr):
			if open && len(patch) > 0 {
				e.markWhole(patch)
			}
		case !lost && owners.sameRun(tr, target) && tr.StringProp(domain.AnsweredWithProp) == "" && response != "":
			answeredWith(patch, target.ID)
			patch[domain.OverByProp] = domain.OverByNext
			e.markWhole(patch)
		}
		if len(patch) > 0 {
			_, _ = e.patchTurn(ctx, tr, patch)
		}
	}
}

func clipHookText(s string) string { return turntext.Clip(s, maxHookText) }

// isTurnEndHook reports whether a hook event finished an agent turn and should trigger
// worktree git state refresh and active file clash detection.
func isTurnEndHook(ev HookEvent, res HookIngestResult) bool {
	if ev.subagent {
		return false
	}
	if ev.tool {
		return res.EndedTurn
	}
	if ev.State == "done" || ev.State == "idle" {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(ev.Event)) {
	case "turn_end", "turn_complete", "turn.done", "agent-turn-complete", "stop":
		return true
	}
	return false
}
