package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/turns"
	"ofam.dev/mabuchii/internal/workers"
)

// PaneText is a text for the program in a pane.
type PaneText struct {
	PaneID, Text string
	NoEnter      bool // leave the text in the input box

	// What follows matters only if the text has to wait.
	Title          string // of its turn in the Feed
	TaskID         string
	LaneID         string
	AnswerTo       string // message
	ReplyToTurnID  string
	BatchID        string // questionnaire that it answers
	IdempotencyKey string // optional deduplication key scoped per pane
	InitiatedBy    string // optional override for turn.initiatedBy (e.g. queued message delivery)
	Feed           bool   // make a turn in the Feed once it is sent
	AlsoAtWork     bool   // it does not wait for a free agent, if its program keeps what is typed
	// QuestionPaneID is where a question was seen, if its answer goes to another pane.
	QuestionPaneID string
}

// Sending is what became of a PaneText: it went out, or it is a message that waits.
type Sending struct {
	Sent    bool
	Message domain.Record
	asks    bool   // the message needs the user's okay
	nobody  bool   // no agent is there to get an answer
	pane    string // that got an answer
}

func (s Sending) in(paneID string) Sending { s.pane = paneID; return s }
func (s Sending) gotBy() string            { return s.pane }

// Note tells the sender what happens to a text that did not go out.
func (s Sending) Note() string {
	switch {
	case s.Sent:
		return ""
	case s.nobody:
		return "no agent is running that could get it"
	case s.Message.ID == "":
		return ""
	case s.Message.StringProp("paneId") == "":
		return "it is not certain which agent asked: the owner chooses with g n in Mabuchii"
	case s.Message.StringProp("state") == domain.MessageApproved:
		return fmt.Sprintf("not sent yet: message %s goes by itself when the pane's input box is empty", s.Message.ID)
	case s.held():
		return fmt.Sprintf("message %s is held for the owner. Carry on with other work and do not send it again", s.Message.ID)
	case !s.asks:
		return fmt.Sprintf("message %s goes by itself as soon as that agent is free. Carry on with other work and do not send it again. message.list shows if it went, and what it waits for", s.Message.ID)
	}
	return fmt.Sprintf("not sent yet: message %s is waiting for the owner's okay. Do not send it again; check its state with message.list", s.Message.ID)
}

func (s Sending) result(actionID string) Result {
	note := s.Note()
	return Result{ActionID: actionID, Message: strings.ToUpper(note[:1]) + note[1:], Done: s.Message, Warnings: []string{note}}
}

// deliverer types a text into a pane, unless its input box holds unsent text.
type deliverer interface {
	Deliver(paneID, text string, submit, force bool) (bool, error)
}

// boxReplacer atomically clears a pane's input box before delivering replacement text.
type boxReplacer interface {
	ClearAndDeliver(paneID, text string, submit bool) (bool, error)
}

// ResolveUnsentBox resolves a message blocked by unsent text in a pane's input box.
// When sendNow is true, it clears the pane's box, delivers finalText (updating the message
// text when changed), and marks the message sent. When sendNow is false, it replaces the
// pane's input box with finalText without submitting and holds the message as waiting.
func (d *Dispatcher) ResolveUnsentBox(ctx context.Context, msgID, finalText string, sendNow bool) (domain.Record, error) {
	if !d.byOwner(ctx) {
		return domain.Record{}, errOwnerOnly
	}
	rec, err := d.store.Get(ctx, domain.Ref{Kind: "message", ID: msgID})
	if err != nil {
		return domain.Record{}, err
	}
	if rec.StringProp("state") == domain.MessageSent {
		return rec, nil
	}
	paneID := rec.StringProp("paneId")
	if err := d.canTake(ctx, paneID); err != nil {
		return domain.Record{}, err
	}
	cleaned := cleanText(d.stripPrompt(ctx, finalText))
	if !sendNow {
		if repl, ok := d.mux.(boxReplacer); ok {
			if _, err := repl.ClearAndDeliver(paneID, cleaned, false); err != nil {
				return domain.Record{}, err
			}
		} else if post, ok := d.mux.(deliverer); ok && cleaned != "" {
			if _, err := post.Deliver(paneID, cleaned, false, true); err != nil {
				return domain.Record{}, err
			}
		}
		res, err := d.holdMessage(ctx, rec, "message.wait", domain.MessageWaiting, map[string]any{
			"note": "Draft kept in input box",
		}, "Held: ")
		if err != nil {
			return domain.Record{}, err
		}
		if updated, ok := res.Done.(domain.Record); ok {
			return updated, nil
		}
		return rec, nil
	}

	if strings.TrimSpace(cleaned) == "" {
		return domain.Record{}, errors.New("the message text is empty")
	}
	if cleaned != rec.StringProp("text") {
		updated, err := d.store.Patch(ctx, rec.Ref(), map[string]any{
			"text":  cleaned,
			"title": domain.FirstLine(cleaned),
		})
		if err != nil {
			return domain.Record{}, err
		}
		rec = updated
	}
	if err := d.store.OkayMessage(ctx, rec.ID, store.MessageOkay{Text: cleaned, PaneID: paneID, Urgent: true, Force: true}); err != nil {
		return domain.Record{}, err
	}
	if claimed, err := d.store.ClaimMessage(ctx, rec.ID, cleaned, paneID); err != nil || !claimed {
		if err != nil {
			return domain.Record{}, err
		}
		return domain.Record{}, errors.New("message could not be claimed right now")
	}
	submit := rec.BoolProp("submit")
	var sent bool
	if repl, ok := d.mux.(boxReplacer); ok {
		sent, err = repl.ClearAndDeliver(paneID, cleaned, submit)
	} else if post, ok := d.mux.(deliverer); ok {
		sent, err = post.Deliver(paneID, cleaned, submit, true)
	} else if d.mux != nil {
		err = d.mux.SendLine(paneID, cleaned, submit)
		sent = err == nil
	}
	if err != nil || !sent {
		_ = d.store.ReleaseMessage(ctx, rec.ID)
		if err != nil {
			return domain.Record{}, err
		}
		return domain.Record{}, errors.New("could not deliver message to pane")
	}
	if err := d.messageSent(ctx, rec); err != nil {
		return rec, err
	}
	updated, err := d.store.Get(ctx, rec.Ref())
	if err != nil {
		return rec, nil
	}
	return updated, nil
}

// SetOwner tells the dispatcher how to know that the user is behind an action now. Without it,
// nobody is: the CLI, MCP and the web page look the same for a user and an agent.
func (d *Dispatcher) SetOwner(fn func() bool) {
	d.mu.Lock()
	d.owner = fn
	d.mu.Unlock()
}

func (d *Dispatcher) byOwner(ctx context.Context) bool {
	if domain.Origin(ctx) != "" {
		return false
	}
	d.mu.RLock()
	fn := d.owner
	d.mu.RUnlock()
	return fn != nil && fn()
}

// ownersHand is byOwner, or a click on the web page. That page cannot send messages in the
// owner's name, but what is made or read there is made or read by the owner.
func (d *Dispatcher) ownersHand(ctx context.Context) bool {
	return d.byOwner(ctx) || domain.Origin(ctx) == domain.OriginWebPage
}

// turnInitiatedBy classifies who initiated a turn created from ctx on pane.
func (d *Dispatcher) turnInitiatedBy(ctx context.Context, pane domain.Record) string {
	if d.ownersHand(ctx) && !store.IsByAgent(ctx) {
		return domain.TurnInitiatedByOwner
	}
	origin := domain.Origin(ctx)
	if by := domain.TurnInitiatedByFromOrigin(origin); by == domain.TurnInitiatedByPipeline {
		return domain.TurnInitiatedByPipeline
	}
	if pane.StringProp("runId") != "" || pane.StringProp("pipelineId") != "" || pane.StringProp("stepId") != "" {
		return domain.TurnInitiatedByPipeline
	}
	if by := domain.TurnInitiatedByFromOrigin(origin); by != "" && by != domain.TurnInitiatedByOwner {
		return by
	}
	if d.currentStorePaneID(ctx) != "" || store.IsByAgent(ctx) {
		return domain.TurnInitiatedByAgent
	}
	return domain.TurnInitiatedBySystem
}

func initiatedByForMessage(rec, pane domain.Record) string {
	if rec.StringProp("fromPaneId") != "" {
		return domain.TurnInitiatedByAgent
	}
	if by := domain.TurnInitiatedByFromOrigin(rec.StringProp("from")); by != "" {
		return by
	}
	if pane.StringProp("runId") != "" || pane.StringProp("pipelineId") != "" || pane.StringProp("stepId") != "" {
		return domain.TurnInitiatedByPipeline
	}
	return domain.TurnInitiatedBySystem
}

func (d *Dispatcher) queueMode(ctx context.Context, paneID string) string {
	return domain.QueueMode(d.store.SettingString(ctx, domain.MessageQueueSetting, ""), d.paneRecord(ctx, paneID).StringProp("messageQueue"))
}

// asksOwner reports whether a message to this pane waits for the user's okay.
func (d *Dispatcher) asksOwner(ctx context.Context, paneID string) bool {
	return d.queueMode(ctx, paneID) == domain.QueueAsk && !d.store.SettingBool(ctx, domain.LetMessagesSetting, false)
}

func (d *Dispatcher) stripPrompt(ctx context.Context, text string) string {
	if text == "" {
		return text
	}
	phrases := domain.ParsePromptStripPhrases(d.store.SettingString(ctx, domain.PromptStripPhrasesSetting, ""))
	return domain.StripPromptPhrases(text, phrases)
}

func (d *Dispatcher) paneRecord(ctx context.Context, paneID string) domain.Record {
	rec, _ := d.store.Get(ctx, domain.Ref{Kind: "pane", ID: paneID})
	return rec
}

// paneClosed reports whether the record of a pane that is not here says that it ended or was archived.
func (d *Dispatcher) paneClosed(ctx context.Context, paneID string) bool {
	rec := d.paneRecord(ctx, paneID)
	status := rec.StringProp("runStatus")
	return rec.BoolProp("archived") || status == "exited" || status == "archived"
}

// SendToPane is the one way for a text to get into a running pane. The user's own text goes at
// once, unless it would mix with unsent text. Every other text
// waits until the agent is free, and in the mode ask also for the okay.
func (d *Dispatcher) SendToPane(ctx context.Context, t PaneText) (Sending, error) {
	t.Text = d.stripPrompt(ctx, t.Text)
	if d.mux == nil {
		return Sending{Sent: true}, nil // nothing runs here; the caller only records the turn
	}
	post, ok := d.mux.(deliverer)
	if !ok || d.queueMode(ctx, t.PaneID) == domain.QueueOff {
		return Sending{Sent: true}, d.mux.SendLine(t.PaneID, t.Text, !t.NoEnter)
	}
	if info, ok := d.mux.Get(t.PaneID); !ok || !info.Alive {
		return Sending{}, fmt.Errorf("pane %q is not running", t.PaneID)
	}
	if !d.byOwner(ctx) {
		rec, err := d.queueText(ctx, t, domain.MessageWaiting)
		return Sending{Message: rec, asks: d.asksOwner(ctx, t.PaneID)}, err
	}
	ahead, err := d.approvedAhead(ctx, t.PaneID)
	if err != nil {
		return Sending{}, err
	}
	if !ahead {
		if sent, err := post.Deliver(t.PaneID, t.Text, !t.NoEnter, false); sent || err != nil {
			return Sending{Sent: sent}, err
		}
	}
	rec, err := d.queueText(ctx, t, domain.MessageApproved)
	return Sending{Message: rec}, err
}

// approvedAhead keeps the user's texts in order.
func (d *Dispatcher) approvedAhead(ctx context.Context, paneID string) (bool, error) {
	open, err := d.store.OpenMessages(ctx)
	if err != nil {
		return false, err
	}
	for _, rec := range open {
		if rec.StringProp("paneId") != paneID || rec.StringProp("state") != domain.MessageApproved {
			continue
		}
		if okay, has, err := d.store.MessageOkayFor(ctx, rec.ID); err != nil || has && okay.Urgent {
			return true, err
		}
	}
	return false, nil
}

func (d *Dispatcher) queueText(ctx context.Context, t PaneText, state string) (domain.Record, error) {
	text := cleanText(t.Text)
	if strings.TrimSpace(text) == "" {
		return domain.Record{}, errors.New("the text is empty")
	}
	from, fromPane := d.sender(ctx)
	if state == domain.MessageWaiting && t.IdempotencyKey == "" {
		// An agent that sends the same text again gets the message that is already there.
		open, err := d.store.OpenMessages(ctx)
		if err != nil {
			return domain.Record{}, err
		}
		for _, rec := range open {
			if rec.StringProp("paneId") == t.PaneID && rec.StringProp("from") == from && rec.StringProp("text") == text && rec.StringProp("idempotencyKey") == "" {
				return rec, nil
			}
		}
	}
	pane := d.paneRecord(ctx, t.PaneID)
	now := time.Now().UTC().Format(time.RFC3339)
	props := map[string]any{
		"title": cmp.Or(t.Title, domain.FirstLine(text)), "text": text, "state": state,
		"from": from, "paneId": t.PaneID, "submit": !t.NoEnter, "feed": t.Feed,
		"taskId": cmp.Or(t.TaskID, pane.StringProp("taskId")), "arrivedAt": now,
	}
	for key, value := range map[string]string{
		"fromPaneId": fromPane, "laneId": t.LaneID, "answerTo": t.AnswerTo,
		"replyToTurnId": t.ReplyToTurnID, "batchId": t.BatchID, "questionPaneId": t.QuestionPaneID,
		"idempotencyKey": t.IdempotencyKey,
	} {
		if value != "" {
			props[key] = value
		}
	}
	if t.AlsoAtWork {
		props[domain.AlsoAtWork] = true
	}
	if t.PaneID == "" {
		props["note"] = domain.NoteNoPane
	}
	if state == domain.MessageApproved {
		props["approvedAt"] = now
		props["note"] = "Waits for an empty input box"
	}
	// The okay comes first: a record that says approved without one goes back to waiting.
	id := domain.NewID("message")
	if state == domain.MessageApproved {
		if err := d.store.OkayMessage(ctx, id, store.MessageOkay{Text: text, PaneID: t.PaneID, Urgent: true}); err != nil {
			return domain.Record{}, err
		}
	}
	rec, err := d.store.Create(ctx, "message", id, props)
	if err != nil {
		return rec, fmt.Errorf("queue message: %w", err)
	}
	d.applyInheritedProjects(ctx, rec, nil, domain.Ref{Kind: "pane", ID: t.PaneID}, domain.Ref{Kind: "task", ID: rec.StringProp("taskId")})
	return rec, nil
}

// ownerName is the person who uses Mabuchii, where the name of a sender stands.
const ownerName = "You"

// sender names who sends, in the user's words. It never comes from the arguments.
func (d *Dispatcher) sender(ctx context.Context) (name, paneID string) {
	if d.byOwner(ctx) {
		return ownerName, ""
	}
	if origin := domain.Origin(ctx); origin != "" {
		return origin, ""
	}
	if id := d.currentStorePaneID(ctx); id != "" {
		return cmp.Or(d.paneRecord(ctx, id).Title(), "Another pane"), id
	}
	return "Command line", ""
}

// cleanText leaves out control characters: in a terminal they are keys, not text.
func cleanText(s string) string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}

var errOwnerOnly = errors.New("only the owner can do this, in Mabuchii itself. The message keeps waiting; do not send it again")

func (d *Dispatcher) lockIdempotencyKey(paneID, key string) func() {
	if key == "" {
		return func() {}
	}
	k := paneID + "\x00" + key
	for {
		d.mu.Lock()
		if ch, busy := d.sendInFlight[k]; busy {
			d.mu.Unlock()
			<-ch
			continue
		}
		if d.sendInFlight == nil {
			d.sendInFlight = map[string]chan struct{}{}
		}
		ch := make(chan struct{})
		d.sendInFlight[k] = ch
		d.mu.Unlock()
		return func() {
			d.mu.Lock()
			delete(d.sendInFlight, k)
			close(ch)
			d.mu.Unlock()
		}
	}
}

func (d *Dispatcher) findIdempotentSend(ctx context.Context, paneID, key string, kinds ...string) (domain.Record, bool, error) {
	if key == "" || d.store == nil {
		return domain.Record{}, false, nil
	}
	for _, kind := range kinds {
		recs, err := d.store.List(ctx, domain.Query{
			Kind:            kind,
			Filters:         map[string]string{"paneId": paneID, "idempotencyKey": key},
			IncludeArchived: true,
		})
		if err != nil {
			return domain.Record{}, false, err
		}
		for _, rec := range recs {
			if rec.StringProp("paneId") == paneID && rec.StringProp("idempotencyKey") == key {
				return rec, true, nil
			}
		}
	}
	return domain.Record{}, false, nil
}

func idempotentDuplicateResult(actionID, key string, existing domain.Record) Result {
	return Result{
		ActionID: actionID,
		Message:  fmt.Sprintf("Already sent (idempotencyKey=%s)", key),
		Done:     existing,
		Data:     existing,
		Meta:     map[string]any{"deduped": true, "idempotencyKey": key},
	}
}

func (d *Dispatcher) dispatchMessageAction(ctx context.Context, actionID string, args map[string]any) (Result, error) {
	switch actionID {
	case "message.send":
		idemKey := strings.TrimSpace(strArg(args, "idempotencyKey"))
		t := PaneText{
			PaneID: strArg(args, "paneId"), Text: d.stripPrompt(ctx, strArg(args, "text")), NoEnter: !boolArg(args, "submit", true),
			TaskID: strArg(args, "taskId"), LaneID: strArg(args, "laneId"), AnswerTo: strArg(args, "answerTo"),
			IdempotencyKey: idemKey, Feed: true,
		}
		if t.PaneID == "" || t.Text == "" {
			return Result{}, errors.New("paneId and text are required")
		}
		if d.mux == nil {
			return Result{}, errors.New("no running pane: Mabuchii's daemon is not running")
		}
		if idemKey != "" {
			defer d.lockIdempotencyKey(t.PaneID, idemKey)()
			existing, found, err := d.findIdempotentSend(ctx, t.PaneID, idemKey, "message", "turn")
			if err != nil {
				return Result{}, err
			}
			if found {
				return idempotentDuplicateResult(actionID, idemKey, existing), nil
			}
		}
		sending, err := d.SendToPane(ctx, t)
		if err != nil {
			return Result{}, err
		}
		if !sending.Sent {
			return sending.result(actionID), nil
		}
		turn, err := d.recordTurn(ctx, t)
		return Result{ActionID: actionID, Message: "Sent to " + d.paneName(ctx, t.PaneID), Done: turn}, err

	case "message.list":
		filters := map[string]string{}
		for _, key := range []string{"paneId", "state"} {
			if v := strArg(args, key); v != "" {
				filters[key] = v
			}
		}
		recs, err := d.store.List(ctx, domain.Query{Kind: "message", Filters: filters, Limit: intArg(args, "limit")})
		msg := fmt.Sprintf("%d message(s)", len(recs))
		for _, rec := range recs {
			state := rec.StringProp("state")
			if note := rec.StringProp("note"); note != "" && (state == domain.MessageApproved || state == domain.MessageWaiting) {
				msg += fmt.Sprintf("\n%s: %s", rec.ID, note)
			}
		}
		return Result{ActionID: actionID, Message: msg, Data: recs}, err

	case "message.let_through":
		if !d.byOwner(ctx) {
			return Result{}, errOwnerOnly
		}
		on := !d.store.SettingBool(ctx, domain.LetMessagesSetting, false)
		if want := strArg(args, "on"); want != "" {
			on = want == "true"
		}
		rec, err := d.store.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.LetMessagesSetting}, "value", on)
		msg := "Messages wait for your okay again"
		if on {
			msg = "Messages go through without your okay until you are back"
		}
		return Result{ActionID: actionID, Message: msg, Done: rec}, err
	}

	rec, err := d.store.Get(ctx, domain.Ref{Kind: "message", ID: strArg(args, "id")})
	if err != nil {
		return Result{}, err
	}
	if rec.StringProp("state") == domain.MessageSent {
		return Result{}, store.ErrMessageSent
	}
	switch actionID {
	case "message.approve":
		if !d.byOwner(ctx) {
			return Result{}, errOwnerOnly
		}
		return d.approveMessage(ctx, rec, args)
	case "message.move":
		if !d.byOwner(ctx) {
			return Result{}, errOwnerOnly
		}
		return d.moveMessage(ctx, rec, args)
	case "message.wait":
		return d.holdMessage(ctx, rec, actionID, domain.MessageWaiting, nil, "Waits: ")
	case "message.drop":
		return d.holdMessage(ctx, rec, actionID, domain.MessageDropped, nil, "Dropped: ")
	case "message.edit":
		text := cleanText(strArg(args, "text"))
		if strings.TrimSpace(text) == "" {
			return Result{}, errors.New("text is required; use message.drop to not send it")
		}
		from, _ := d.sender(ctx)
		return d.holdMessage(ctx, rec, actionID, domain.MessageWaiting, map[string]any{
			"text": text, "title": domain.FirstLine(text), "note": "Edited by " + strings.ToLower(from[:1]) + from[1:],
		}, "Changed, and waits: ")
	}
	return Result{}, fmt.Errorf("unknown message action %q", actionID)
}

func (d *Dispatcher) approveMessage(ctx context.Context, rec domain.Record, args map[string]any) (Result, error) {
	text := rec.StringProp("text")
	if read := strArg(args, "text"); read != "" && read != text {
		return Result{}, errors.New("the message changed after you read it; read it again")
	}
	if err := d.canTake(ctx, rec.StringProp("paneId")); err != nil {
		return Result{}, err
	}
	now := boolArg(args, "now", false)
	// What the user okays is what is sent, so no control character may be left in it.
	text = cleanText(text)
	if err := d.store.OkayMessage(ctx, rec.ID, store.MessageOkay{Text: text, PaneID: rec.StringProp("paneId"), Urgent: now, Force: now}); err != nil {
		return Result{}, err
	}
	rec, err := d.store.Patch(ctx, rec.Ref(), map[string]any{
		"state": domain.MessageApproved, "text": text, "approvedAt": time.Now().UTC().Format(time.RFC3339), "note": domain.NoteOkayed,
	})
	msg := "Goes when the input box is empty and the agent is done: "
	if now {
		msg = "Sends now: "
	}
	return Result{ActionID: "message.approve", Message: msg + rec.Title(), Done: rec}, err
}

// holdMessage takes the okay back, so the courier leaves the message alone.
func (d *Dispatcher) holdMessage(ctx context.Context, rec domain.Record, actionID, state string, more map[string]any, done string) (Result, error) {
	if err := d.store.TakeBackOkay(ctx, rec.ID); err != nil {
		return Result{}, err
	}
	patch := map[string]any{"state": state, "approvedAt": "", "note": ""}
	for k, v := range more {
		patch[k] = v
	}
	rec, err := d.store.Patch(ctx, rec.Ref(), patch)
	return Result{ActionID: actionID, Message: done + rec.Title(), Done: rec}, err
}

func (d *Dispatcher) paneName(ctx context.Context, paneID string) string {
	if d.mux != nil {
		if info, ok := d.mux.Get(paneID); ok && info.Title != "" {
			return info.Title
		}
	}
	return cmp.Or(d.paneRecord(ctx, paneID).Title(), "the pane")
}

// recordTurn puts a text that went out into the Feed.
func (d *Dispatcher) recordTurn(ctx context.Context, t PaneText) (domain.Record, error) {
	pane := d.paneRecord(ctx, t.PaneID)
	var extra map[string]any
	if t.BatchID != "" || t.IdempotencyKey != "" {
		extra = map[string]any{}
		if t.BatchID != "" {
			extra["batchId"] = t.BatchID
		}
		if t.IdempotencyKey != "" {
			extra["idempotencyKey"] = t.IdempotencyKey
		}
	}
	turn, err := turns.For(d.store).Begin(ctx, turns.BeginInput{
		Role: "user", Status: "working", Prompt: t.Text, Unread: true,
		Harness: pane.StringProp("harness"), PaneID: t.PaneID, TaskID: cmp.Or(t.TaskID, pane.StringProp("taskId")),
		Title: t.Title, LaneID: t.LaneID, InitiatedBy: cmp.Or(t.InitiatedBy, d.turnInitiatedBy(ctx, pane)), Extra: extra,
	})
	if err != nil {
		return turn, fmt.Errorf("record feed turn: %w", err)
	}
	parents := []domain.Ref{{Kind: "pane", ID: t.PaneID}}
	if t.TaskID != "" {
		parents = append(parents, domain.Ref{Kind: "task", ID: t.TaskID})
		_, _ = d.store.Relate(ctx, turn.Ref(), "about", domain.Ref{Kind: "task", ID: t.TaskID}, nil)
	}
	if t.LaneID != "" {
		parents = append(parents, domain.Ref{Kind: "lane", ID: t.LaneID})
		_, _ = d.store.Relate(ctx, turn.Ref(), "about", domain.Ref{Kind: "lane", ID: t.LaneID}, nil)
	}
	if t.ReplyToTurnID != "" {
		_, _ = d.store.Relate(ctx, turn.Ref(), "replies_to", domain.Ref{Kind: "turn", ID: t.ReplyToTurnID}, nil)
	}
	d.applyInheritedProjects(ctx, turn, nil, parents...)
	if t.BatchID == "" {
		workers.AutoTagAndSummarizeOutgoing(ctx, d.store, turn.ID, turn.StringProp("taskId"), t.PaneID)
	}
	return turn, nil
}

// messageSent does what the sender would have done if the text had gone at once.
func (d *Dispatcher) messageSent(ctx context.Context, rec domain.Record) error {
	now := time.Now().UTC().Format(time.RFC3339)
	patch := map[string]any{"state": domain.MessageSent, "sentAt": now, "note": ""}
	var problem error
	if rec.BoolProp("feed") {
		t := PaneText{
			PaneID: rec.StringProp("paneId"), Text: rec.StringProp("text"), TaskID: rec.StringProp("taskId"),
			LaneID: rec.StringProp("laneId"), ReplyToTurnID: rec.StringProp("replyToTurnId"), BatchID: rec.StringProp("batchId"),
			IdempotencyKey: rec.StringProp("idempotencyKey"),
			InitiatedBy:    initiatedByForMessage(rec, d.paneRecord(ctx, rec.StringProp("paneId"))),
		}
		if t.BatchID != "" {
			t.Title = rec.Title()
		}
		turn, err := d.recordTurn(ctx, t)
		problem = err
		if err == nil {
			patch["turnId"] = turn.ID
		}
	}
	if batch := rec.StringProp("batchId"); batch != "" {
		questions, err := d.store.List(ctx, domain.Query{Kind: "decision", Filters: map[string]string{"batchId": batch, "status": "answered"}})
		problem = errors.Join(problem, err)
		for _, q := range questions {
			_, _ = d.store.Patch(ctx, q.Ref(), map[string]any{"deliveredAt": now})
		}
	}
	_, err := d.store.Patch(ctx, rec.Ref(), patch)
	return errors.Join(problem, err)
}
