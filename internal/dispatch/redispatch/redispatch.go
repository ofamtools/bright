// Package redispatch builds prompts, identifies new/pending subtasks, and owns
// store-backed helpers for re-dispatching active tasks and prompt/dictation bank delivery.
package redispatch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/ondone"
	"ofam.dev/mabuchii/internal/promptbank"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/turns"
)

// ActivePane returns the primary live non-shell agent pane attached to tree.
func ActivePane(
	ctx context.Context,
	st *store.Store,
	m mux.Backend,
	tree []domain.Record,
	enrich func(context.Context, []domain.Record, []mux.PaneInfo) []mux.PaneInfo,
	pick func([]domain.Record, []mux.PaneInfo) string,
) (mux.PaneInfo, bool) {
	if m == nil || len(tree) == 0 {
		return mux.PaneInfo{}, false
	}
	var live []mux.PaneInfo
	for _, p := range m.List() {
		if p.Alive && !strings.EqualFold(p.Harness, "shell") {
			live = append(live, p)
		}
	}
	enriched := enrich(ctx, tree, live)
	targetID := pick(tree, enriched)
	if targetID == "" {
		return mux.PaneInfo{}, false
	}
	for _, p := range enriched {
		if p.ID == targetID {
			if st != nil {
				if rec, err := st.Get(ctx, domain.Ref{Kind: "pane", ID: p.ID}); err == nil {
					p.Title, p.Harness = cmp.Or(rec.Title(), p.Title), cmp.Or(p.Harness, rec.StringProp("harness"))
				}
			}
			return p, true
		}
	}
	return mux.PaneInfo{}, false
}

// PendingOrNew returns subtasks created after dispatchedAt or still todo/pending,
// falling back to the root task when none are open.
func PendingOrNew(tree []domain.Record, dispatchedAt string) []domain.Record {
	if len(tree) == 0 {
		return nil
	}
	since, hasSince := time.Time{}, false
	if ts := strings.TrimSpace(dispatchedAt); ts != "" {
		if parsed, err := time.Parse(time.RFC3339, ts); err == nil {
			since, hasSince = parsed, true
		}
	}
	var fresh, pending []domain.Record
	for _, t := range tree[1:] {
		st := t.StringProp("status")
		if t.BoolProp("archived") || st == "done" || st == "cancelled" {
			continue
		}
		pending = append(pending, t)
		if (hasSince && t.CreatedAt.After(since)) || st == "todo" {
			fresh = append(fresh, t)
		}
	}
	if len(fresh) > 0 {
		return fresh
	}
	if len(pending) > 0 {
		return pending
	}
	return tree[:1]
}

// Summarize formats a bullet list of tasks and collects their IDs.
func Summarize(tasks []domain.Record) (string, []string) {
	ids := make([]string, 0, len(tasks))
	var b strings.Builder
	for _, t := range tasks {
		ids = append(ids, t.ID)
		fmt.Fprintf(&b, "- %s (`%s`, %s)\n", t.Title(), t.ID, cmp.Or(t.StringProp("status"), "todo"))
	}
	return strings.TrimRight(b.String(), "\n"), ids
}

const defaultTaskStartPrompt = "Work through the current task and all of its subtasks and mark each subtask done via Mabuchii/MCP as you finish it:"

// FormatSpawnPrompt builds the exact initial prompt for fresh or peer-coordinated task dispatch
// without store I/O, prepending saved project context instructions when projectID is non-empty
// and appending optional on-done guidance when non-empty.
func FormatSpawnPrompt(taskRec domain.Record, tree []domain.Record, existing mux.PaneInfo, hasActive bool, customPrompt, projectID, projectTitle, onDoneGuidance string) (prompt, newSummary string, newIDs []string) {
	treeBlock := store.FormatTaskTreePrompt(tree)
	newSummary, newIDs = Summarize(PendingOrNew(tree, taskRec.StringProp("dispatchedAt")))
	switch {
	case hasActive:
		prompt = SpawnCoordPrompt(taskRec, existing.ID, existing.Title, existing.Harness, newSummary, treeBlock, customPrompt)
	case customPrompt == "":
		prompt = defaultTaskStartPrompt + "\n\n" + treeBlock
	default:
		prompt = defaultTaskStartPrompt + "\n\n" + customPrompt + "\n\n" + treeBlock
	}
	if projectID != "" {
		prompt = fmt.Sprintf("Project: %s (`%s`) — run `mabu project context --id %s` (or MCP `project.context`) to fetch important saved project context.\n\n%s",
			cmp.Or(projectTitle, projectID), projectID, projectID, prompt)
	}
	if guidance := strings.TrimSpace(onDoneGuidance); guidance != "" {
		prompt += "\n\nWhen done: " + guidance
	}
	return prompt, newSummary, newIDs
}

// BuildSpawnPrompt builds the initial prompt for fresh or peer-coordinated task dispatch,
// prepending saved project context instructions when a project is linked and appending
// optional resolved on-done guidance when configured.
func BuildSpawnPrompt(ctx context.Context, st *store.Store, taskRec domain.Record, tree []domain.Record, existing mux.PaneInfo, hasActive bool, customPrompt string, projIDs []string) (prompt, newSummary string, newIDs []string) {
	var projID, projTitle string
	if len(projIDs) > 0 && st != nil {
		if projRec, err := st.Get(ctx, domain.Ref{Kind: "project", ID: projIDs[0]}); err == nil {
			projID, projTitle = projRec.ID, projRec.Title()
		}
	}
	od := ondone.Resolve(ctx, st, ondone.Query{
		TaskID:    taskRec.ID,
		LaneID:    taskRec.StringProp("laneId"),
		ProjectID: projID,
		Cwd:       taskRec.StringProp("cwd"),
	})
	return FormatSpawnPrompt(taskRec, tree, existing, hasActive, customPrompt, projID, projTitle, od.Guidance)
}

// NotifyPrompt builds the message sent to an already-active agent pane in notify mode.
func NotifyPrompt(taskRec domain.Record, newSummary, treeBlock, customPrompt string) string {
	msg := fmt.Sprintf("New or updated tasks were dispatched on %q (`%s`). Review the updated task tree (`mabu task tree --id %s` or MCP `data.task_tree`) and pick up the new/pending tasks:\n\n%s\n\n%s",
		taskRec.Title(), taskRec.ID, taskRec.ID, newSummary, treeBlock)
	if customPrompt != "" {
		return customPrompt + "\n\n" + msg
	}
	return msg
}

// SpawnCoordPrompt builds the initial prompt for a newly spawned peer agent pane
// orchestrating new tasks while coordinating with an already-active pane.
func SpawnCoordPrompt(taskRec domain.Record, peerID, peerTitle, peerHarness, newSummary, treeBlock, customPrompt string) string {
	peerLabel := cmp.Or(peerTitle, peerID)
	coord := fmt.Sprintf("You are being dispatched to orchestrate the new/updated tasks on %q (`%s`).\n"+
		"Another agent pane is already active on this task: %s (pane ID: `%s`, harness: %s). "+
		"Coordinate with it via `mabu message send --pane-id %s --text \"...\"` (or MCP `message.send`) so you do not duplicate work or conflict.\n\n"+
		"New/pending tasks to orchestrate:\n%s",
		taskRec.Title(), taskRec.ID, peerLabel, peerID, cmp.Or(peerHarness, "agent"), peerID, newSummary)
	if customPrompt != "" {
		return customPrompt + "\n\n" + coord + "\n\n" + treeBlock
	}
	return coord + "\n\n" + treeBlock
}

// PeerHeadsUpPrompt builds the message sent to the already-active agent pane when
// a new peer agent pane is spawned in spawn mode.
func PeerHeadsUpPrompt(taskRec domain.Record, newPaneID, newPaneTitle, harness, newSummary string) string {
	return fmt.Sprintf("Heads-up: a new peer agent pane %q (pane ID: `%s`, harness: %s) was dispatched to orchestrate the new/pending tasks on %q (`%s`).\n"+
		"New/pending tasks:\n%s\n\nPlease coordinate with `%s` via `mabu message send --pane-id %s --text \"...\"` (or MCP `message.send`) if you are still active on this task.",
		cmp.Or(newPaneTitle, newPaneID), newPaneID, harness, taskRec.Title(), taskRec.ID, newSummary, newPaneID, newPaneID)
}

// MarkDispatched updates dispatchedAt (and moves todo -> in_progress) on taskRec.
func MarkDispatched(ctx context.Context, st *store.Store, taskRec domain.Record, forceInProgress bool) {
	patch := map[string]any{"dispatchedAt": time.Now().UTC().Format(time.RFC3339)}
	if forceInProgress || taskRec.StringProp("status") == "todo" {
		patch["status"] = "in_progress"
	}
	_, _ = st.Patch(ctx, taskRec.Ref(), patch)
}

// RecordNotifyTurn records a user turn linked to taskRec when a notify message was sent.
func RecordNotifyTurn(ctx context.Context, st *store.Store, taskRec domain.Record, existing mux.PaneInfo, msg, initiatedBy string) (domain.Record, bool) {
	turn, err := turns.For(st).Begin(ctx, turns.BeginInput{
		Role: "user", Status: "working", Prompt: msg,
		Harness: cmp.Or(existing.Harness, taskRec.StringProp("harness"), st.DefaultHarness(ctx)),
		PaneID:  existing.ID, TaskID: taskRec.ID,
		InitiatedBy: cmp.Or(initiatedBy, domain.TurnInitiatedBySystem),
	})
	if err != nil {
		return domain.Record{}, false
	}
	_, _ = st.Relate(ctx, turn.Ref(), "about", taskRec.Ref(), nil)
	return turn, true
}

// MirrorDictation creates a linked saved prompt record for a saved dictation and
// patches promptId onto the dictation record.
func MirrorDictation(ctx context.Context, st *store.Store, rec domain.Record, transcript, projectID string) domain.Record {
	promptRec, err := st.Create(ctx, "prompt", "", promptbank.DictationPromptProps(rec, transcript, projectID))
	if err != nil {
		return rec
	}
	_, _ = st.Relate(ctx, promptRec.Ref(), "from_dictation", rec.Ref(), nil)
	if projectID != "" {
		_, _ = st.Relate(ctx, promptRec.Ref(), "belongs_to", domain.Ref{Kind: "project", ID: projectID}, nil)
	}
	if patched, perr := st.Patch(ctx, rec.Ref(), map[string]any{"promptId": promptRec.ID}); perr == nil {
		return patched
	}
	return rec
}

// ResolvePromptSource resolves the source record, text, and label for prompt.send.
func ResolvePromptSource(ctx context.Context, st *store.Store, promptID, dictID, directText string) (domain.Record, string, string, error) {
	text := strings.TrimSpace(directText)
	for _, ref := range []domain.Ref{{Kind: "prompt", ID: promptID}, {Kind: domain.DictationKind, ID: dictID}} {
		if ref.ID == "" {
			continue
		}
		found, err := st.Get(ctx, ref)
		if err != nil {
			return domain.Record{}, "", "", err
		}
		return found, cmp.Or(text, domain.PromptText(found)), found.Title(), nil
	}
	if text == "" {
		return domain.Record{}, "", "", errors.New("provide --id, --dictation-id, or --text")
	}
	return domain.Record{}, text, domain.DictationTitle(text), nil
}

// Warnings formats optional Sending/error warnings for a dispatch Result.
func Warnings(sent bool, note string, err error, prefix string) []string {
	if err != nil {
		return []string{prefix + err.Error()}
	}
	if !sent && note != "" {
		return []string{note}
	}
	return nil
}
