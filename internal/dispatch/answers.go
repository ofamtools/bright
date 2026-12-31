package dispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
)

// An answer has to reach the agent that asked. The pane of a question is only where it was
// seen: that can be a shell that shows the conversation of an agent, or a pane that ended.

// likelyAgents are the panes that can have asked a question, in groups. The first group that
// is not empty counts.
type likelyAgents struct{ sameText, parent, sameTask []string }

func (l likelyAgents) all() []string { return slices.Concat(l.parent, l.sameText, l.sameTask) }

// certain is the one pane that must have asked, or "".
func (l likelyAgents) certain() string {
	if len(l.sameText) > 1 && len(l.parent) == 1 && slices.Contains(l.sameText, l.parent[0]) {
		return l.parent[0]
	}
	for _, group := range [][]string{l.sameText, l.parent, l.sameTask} {
		if len(group) > 0 {
			if len(group) == 1 {
				return group[0]
			}
			return ""
		}
	}
	return ""
}

func isAgent(p mux.PaneInfo) bool { return p.Alive && !strings.EqualFold(p.Harness, "shell") }

// likely looks for who asked. rec is the question, or a message with an answer to it.
func (d *Dispatcher) likely(ctx context.Context, rec domain.Record) likelyAgents {
	if d.mux == nil {
		return likelyAgents{}
	}
	var sameText, parents, sameTask []string
	agents := map[string]mux.PaneInfo{}
	for _, p := range d.mux.List() {
		if isAgent(p) {
			agents[p.ID] = p
		}
	}
	seen := d.paneRecord(ctx, cmp.Or(rec.StringProp("questionPaneId"), rec.StringProp("paneId")))
	filter := map[string]string{"title": rec.Title()}
	same, _ := d.store.List(ctx, domain.Query{Kind: "decision", Filters: filter})
	offScreen, _ := d.store.List(ctx, domain.Query{Kind: "question", Filters: filter})
	for _, q := range append(same, offScreen...) {
		id := q.StringProp("paneId")
		if _, ok := agents[id]; ok && !slices.Contains(sameText, id) {
			sameText = append(sameText, id)
		}
	}
	if parent := seen.StringProp("parentId"); agents[parent].ID != "" {
		parents = []string{parent}
	}
	if task := cmp.Or(rec.StringProp("taskId"), seen.StringProp("taskId")); task != "" {
		for id, p := range agents {
			if cmp.Or(p.TaskID, d.paneRecord(ctx, id).StringProp("taskId")) == task {
				sameTask = append(sameTask, id)
			}
		}
		slices.Sort(sameTask)
	}
	return likelyAgents{sameText: sameText, parent: parents, sameTask: sameTask}
}

// PanesFor are the panes that can take a message, the likely one first. A shell counts if a
// program runs in it, because that can be an agent.
func (d *Dispatcher) PanesFor(ctx context.Context, rec domain.Record) []mux.PaneInfo {
	if d.mux == nil {
		return nil
	}
	first := d.likely(ctx, rec).all()
	rank := func(p mux.PaneInfo) int {
		if at := slices.Index(first, p.ID); at >= 0 {
			return at
		}
		if isAgent(p) {
			return len(first)
		}
		return len(first) + 1
	}
	var out []mux.PaneInfo
	for _, p := range d.mux.List() {
		if (isAgent(p) || p.Alive && p.Shell == mux.ShellProgram) && p.ID != rec.StringProp("paneId") {
			out = append(out, p)
		}
	}
	slices.SortStableFunc(out, func(x, y mux.PaneInfo) int { return cmp.Compare(rank(x), rank(y)) })
	return out
}

// askerOf is the pane that gets the answer to a question. ask means that only the user can
// tell. Both are empty if nobody is there to get it.
func (d *Dispatcher) askerOf(ctx context.Context, q domain.Record) (paneID string, ask bool) {
	seen := q.StringProp("paneId")
	if seen == "" || d.mux == nil {
		return "", false
	}
	p, _ := d.mux.Get(seen)
	// An agent that the user started in a shell can ask too, but not by text on its screen.
	if isAgent(p) || p.Alive && p.Shell == mux.ShellProgram && domain.AskKind(q) != domain.AskOffScreen {
		return seen, false
	}
	if q.StringProp("direction") == "from_user" {
		return "", false // no agent waits for it
	}
	if id := d.likely(ctx, q).certain(); id != "" {
		return id, false
	}
	return "", len(d.PanesFor(ctx, q)) > 0
}

// MetaNoPane is where a result has the ids of the messages that need the user to choose a pane.
const MetaNoPane = "chooseAgentFor"

// MetaUnsentBox is where a result has the id of an approved message blocked by unsent box text.
const MetaUnsentBox = "unsentBoxMessageId"

func noPane(sendings ...Sending) map[string]any {
	var ids []string
	var blocked string
	for _, s := range sendings {
		if s.Message.ID == "" {
			continue
		}
		if s.Message.StringProp("paneId") == "" {
			ids = append(ids, s.Message.ID)
		} else if blocked == "" && s.Message.StringProp("state") == domain.MessageApproved {
			blocked = s.Message.ID
		}
	}
	if ids == nil && blocked == "" {
		return nil
	}
	meta := map[string]any{}
	if ids != nil {
		meta[MetaNoPane] = ids
	}
	if blocked != "" {
		meta[MetaUnsentBox] = blocked
	}
	return meta
}

// answerQuestion sends the answer to a question to the agent that asked. Without a certain
// one, the answer becomes a message without a pane, and the user chooses.
func (d *Dispatcher) answerQuestion(ctx context.Context, q domain.Record, t PaneText) (Sending, error) {
	t.Text = d.stripPrompt(ctx, t.Text)
	paneID, ask := d.askerOf(ctx, q)
	switch {
	case ask:
		rec, err := d.queueText(ctx, withQuestion(q, t), domain.MessageWaiting)
		return Sending{Message: rec, asks: true}, err
	case paneID == "":
		return Sending{nobody: q.StringProp("direction") != "from_user"}, nil
	case paneID != q.StringProp("paneId"):
		t = withQuestion(q, t)
	}
	t.PaneID = paneID
	sending, err := d.SendToPane(ctx, t)
	return sending.in(paneID), err
}

// withQuestion is for a pane that may not know what the answer is about.
func withQuestion(q domain.Record, t PaneText) PaneText {
	t.PaneID, t.QuestionPaneID = "", q.StringProp("paneId")
	if t.Title == "" {
		t.Title = q.Title()
	}
	if !strings.Contains(t.Text, q.Title()) {
		t.Text = fmt.Sprintf("About the question “%s”: %s", q.Title(), t.Text)
	}
	return t
}

// moveMessage sends a message to another pane. Choosing the pane is the okay.
func (d *Dispatcher) moveMessage(ctx context.Context, rec domain.Record, args map[string]any) (Result, error) {
	paneID := strArg(args, "paneId")
	if paneID == "" {
		return Result{}, errors.New("paneId is required")
	}
	if err := d.canTake(ctx, paneID); err != nil {
		return Result{}, err
	}
	// First the old okay goes, then the pane changes, and only then the new okay comes. The
	// message is not approved in between, so nobody misses an okay there.
	if err := d.store.TakeBackOkay(ctx, rec.ID); err != nil {
		return Result{}, err
	}
	from, text := rec.StringProp("paneId"), cleanText(rec.StringProp("text"))
	rec, err := d.store.Patch(ctx, rec.Ref(), map[string]any{
		"paneId": paneID, "toShell": false, "text": text, "state": domain.MessageWaiting, "approvedAt": "", "note": domain.NoteOkayed,
	})
	if err != nil {
		return Result{}, err
	}
	name := d.paneName(ctx, paneID)
	if err := d.store.OkayMessage(ctx, rec.ID, store.MessageOkay{Text: text, PaneID: paneID}); err != nil {
		okay, _, _ := d.store.MessageOkayFor(ctx, rec.ID)
		if errors.Is(err, store.ErrMessageSent) && okay.PaneID == paneID { // when away, it can go at once
			return Result{ActionID: "message.move", Message: "Sent to " + name, Done: rec}, nil
		}
		if errors.Is(err, store.ErrMessageSent) { // it went out just before the move
			_, _ = d.store.Patch(ctx, rec.Ref(), map[string]any{"paneId": from, "state": domain.MessageSent, "note": ""})
		}
		return Result{}, err
	}
	rec, err = d.store.Patch(ctx, rec.Ref(), map[string]any{
		"state": domain.MessageApproved, "approvedAt": time.Now().UTC().Format(time.RFC3339),
	})
	return Result{ActionID: "message.move", Message: "Goes to " + name + " as soon as it is free", Done: rec}, err
}

// canTake refuses a pane that can never get a message, so that an okay is not lost.
func (d *Dispatcher) canTake(ctx context.Context, paneID string) error {
	if paneID == "" {
		return errors.New("choose which agent gets it first")
	}
	if d.mux == nil {
		return nil
	}
	if p, ok := d.mux.Get(paneID); ok && !p.Alive || !ok && d.paneClosed(ctx, paneID) {
		return errors.New("that pane has ended; send the message to another pane")
	}
	return nil
}
