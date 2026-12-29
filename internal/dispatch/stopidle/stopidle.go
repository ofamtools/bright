// Package stopidle stops the programs of idle panes and clears those panes from the Agents page.
package stopidle

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/workers"
)

// StopIdleOutcome is the structured result returned by pane.stop_idle. A stopped pane leaves
// the Agents page by being archived.
type StopIdleOutcome struct {
	ArchivedCount    int        `json:"archivedCount"`
	ClosedLiveCount  int        `json:"closedLiveCount,omitempty"`
	ArchivedIDs      []string   `json:"archivedIds,omitempty"`
	ArchivedTitles   []string   `json:"archivedTitles,omitempty"`
	SkippedActive    int        `json:"skippedActive,omitempty"`
	SkippedProtected int        `json:"skippedProtected,omitempty"`
	Window           string     `json:"window"`
	DryRun           bool       `json:"dryRun,omitempty"`
	Kept             []KeptPane `json:"kept,omitempty"`
}

// KeptPane is a pane that was left alone, with the reason in plain words.
type KeptPane struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Reason string `json:"reason"`
	Live   bool   `json:"live,omitempty"` // its program still runs
}

// Archived reports whether the action really archived this pane; a dry run archives none.
func (o StopIdleOutcome) Archived(paneID string) bool {
	return !o.DryRun && slices.Contains(o.ArchivedIDs, paneID)
}

// IdlePaneSelection holds the candidate idle panes and skip counts for preview and execution.
type IdlePaneSelection struct {
	Window           string
	Eligible         []domain.Record
	SkippedActive    int
	SkippedProtected int
	LiveIDs          map[string]bool // every pane the multiplexer lists; true while its program runs
	Kept             []KeptPane
}

// SelectIdlePanes evaluates all non-archived panes against the active window, live PTY
// status, active pipeline runs, unfinished turns, and pinned/starred protections.
func SelectIdlePanes(ctx context.Context, st *store.Store, m mux.Backend, args map[string]any) (IdlePaneSelection, error) {
	now := time.Now()
	window := resolveActiveWindow(ctx, st, strArg(args, "window"))
	since := domain.ActiveSince(window, now)
	includePinned := boolArg(args, "includePinned", false)
	includeStarred := boolArg(args, "includeStarred", false)

	allPanes, err := st.List(ctx, domain.Query{Kind: "pane", Limit: 5000})
	if err != nil {
		return IdlePaneSelection{}, err
	}
	liveByID := map[string]mux.PaneInfo{}
	liveIDs := map[string]bool{}
	if m != nil {
		for _, info := range m.List() {
			liveByID[info.ID] = info
			liveIDs[info.ID] = info.Alive
		}
	}

	lastPromptByPane, activeTurnPane := indexPaneTurns(ctx, st, now)
	activeRunPane := indexActiveRunPanes(ctx, st)

	sel := IdlePaneSelection{Window: window, LiveIDs: liveIDs}
	for _, p := range allPanes {
		if p.BoolProp("archived") {
			continue
		}
		keep := func(count *int, reason string) {
			*count++
			sel.Kept = append(sel.Kept, KeptPane{ID: p.ID, Title: paneDisplayTitle(p), Reason: reason, Live: liveIDs[p.ID]})
		}
		if status := p.StringProp("runStatus"); isActivePaneStatus(status) {
			keep(&sel.SkippedActive, activeStatusReason(status))
			continue
		}
		if live, ok := liveByID[p.ID]; ok && live.Alive {
			if reason := inUseReason(live, since, window); reason != "" {
				keep(&sel.SkippedActive, reason)
				continue
			}
		}
		recent := domain.PaneActive(p, lastPromptByPane[p.ID], since)
		switch {
		case activeRunPane[p.ID]:
			keep(&sel.SkippedActive, "a pipeline run uses it")
			continue
		case activeTurnPane[p.ID]:
			keep(&sel.SkippedActive, "its turn is still open")
			continue
		case recent:
			keep(&sel.SkippedActive, "was used "+withinWindow(window))
			continue
		}
		if p.BoolProp("pinned") && !includePinned {
			keep(&sel.SkippedProtected, "is pinned")
			continue
		}
		if p.BoolProp("starred") && !includeStarred {
			keep(&sel.SkippedProtected, "is starred")
			continue
		}
		sel.Eligible = append(sel.Eligible, p)
	}
	slices.SortFunc(sel.Eligible, func(a, b domain.Record) int {
		at := cmp.Or(a.UpdatedAt, a.CreatedAt)
		bt := cmp.Or(b.UpdatedAt, b.CreatedAt)
		return cmp.Or(at.Compare(bt), cmp.Compare(a.ID, b.ID))
	})
	return sel, nil
}

// NoIdlePanesMessage is what the action says when zero idle panes match.
const NoIdlePanesMessage = "No idle panes to stop"

// NothingIdle is true when the panes could be read and none of them would be stopped. The
// message then names the panes whose programs are kept.
func NothingIdle(ctx context.Context, st *store.Store, m mux.Backend, args map[string]any) (string, bool) {
	sel, err := SelectIdlePanes(ctx, st, m, args)
	return NoIdlePanesMessage + keptNote(sel.Kept), err == nil && len(sel.Eligible) == 0
}

// StopIdleConfirmSummary formats the confirmation modal summary for stopping idle panes.
func StopIdleConfirmSummary(sel IdlePaneSelection) (label, meta, body string) {
	liveCount := 0
	titles := make([]string, 0, len(sel.Eligible))
	for _, p := range sel.Eligible {
		if sel.LiveIDs[p.ID] {
			liveCount++
		}
		titles = append(titles, paneDisplayTitle(p))
	}
	label = stopAndClear(liveCount, len(titles), false)
	meta = "window " + sel.Window
	body = fmt.Sprintf(
		"%s: %s.\n\nPanes that are working, waiting for you, hold unsent text, are pinned or starred, or have an open turn or run are kept. Press u to bring the panes back; their programs are not started again.",
		label, firstTitles(titles),
	)
	return label, meta, body
}

// stopAndClear says how many programs end and how many panes leave the Agents page.
func stopAndClear(programs, panes int, done bool) string {
	stop, clearIt, andClear := "Stop", "Clear", "clear"
	if done {
		stop, clearIt, andClear = "Stopped", "Cleared", "cleared"
	}
	cleared := fmt.Sprintf("%d %s from the Agents page", panes, pluralWord(panes, "pane", "panes"))
	if programs == 0 {
		return clearIt + " " + cleared
	}
	return fmt.Sprintf("%s %d %s and %s %s", stop, programs, pluralWord(programs, "program", "programs"), andClear, cleared)
}

// keptNote names the first few kept panes whose programs still run, each with the reason.
func keptNote(kept []KeptPane) string {
	var live []string
	for _, k := range kept {
		if k.Live {
			live = append(live, k.Title+" ("+k.Reason+")")
		}
	}
	if len(live) == 0 {
		return ""
	}
	note := fmt.Sprintf(". Kept %d running: %s", len(live), strings.Join(live[:min(3, len(live))], ", "))
	if len(live) > 3 {
		note += fmt.Sprintf(", +%d more", len(live)-3)
	}
	return note
}

// StopIdlePanes stops the programs of all eligible idle panes and archives those panes at
// once, so that they leave the Agents page.
func StopIdlePanes(ctx context.Context, st *store.Store, m mux.Backend, args map[string]any) (string, StopIdleOutcome, error) {
	dryRun := boolArg(args, "dryRun", false)
	sel, err := SelectIdlePanes(ctx, st, m, args)
	if err != nil {
		return "", StopIdleOutcome{}, err
	}
	out := StopIdleOutcome{SkippedActive: sel.SkippedActive, SkippedProtected: sel.SkippedProtected, Window: sel.Window, DryRun: dryRun, Kept: sel.Kept}
	if len(sel.Eligible) == 0 {
		return NoIdlePanesMessage + keptNote(sel.Kept), out, nil
	}
	panes := sel.Eligible
	programs := 0
	if dryRun {
		for _, p := range panes {
			if sel.LiveIDs[p.ID] {
				programs++
			}
		}
	} else {
		refs := make([]domain.Ref, len(panes))
		for i, p := range panes {
			refs[i] = p.Ref()
			alive, listed := sel.LiveIDs[p.ID]
			if !listed {
				continue // only a record is left of it: there is nothing to close
			}
			if err := m.Close(p.ID); err == nil && alive {
				out.ClosedLiveCount++
			}
		}
		if panes, err = st.ArchiveBatch(ctx, refs); err != nil {
			return "", StopIdleOutcome{}, err
		}
		programs = out.ClosedLiveCount
	}
	out.ArchivedCount = len(panes)
	for _, p := range panes {
		out.ArchivedIDs = append(out.ArchivedIDs, p.ID)
		out.ArchivedTitles = append(out.ArchivedTitles, paneDisplayTitle(p))
	}
	did := stopAndClear(programs, len(panes), !dryRun)
	if dryRun {
		return fmt.Sprintf("Dry run, would: %s (window: %s): %s%s", did, sel.Window, firstTitles(out.ArchivedTitles), keptNote(sel.Kept)), out, nil
	}
	return fmt.Sprintf("%s (u brings the panes back, not their programs)%s", did, keptNote(sel.Kept)), out, nil
}

// firstTitles names the first four panes and says how many more there are.
func firstTitles(titles []string) string {
	list := strings.Join(titles[:min(4, len(titles))], ", ")
	if len(titles) > 4 {
		list += fmt.Sprintf(" (+%d more)", len(titles)-4)
	}
	return list
}

func resolveActiveWindow(ctx context.Context, st *store.Store, explicit string) string {
	if explicit != "" {
		return explicit
	}
	if st != nil {
		if rec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: domain.ActivePanesWindowSetting}); err == nil {
			if v := strings.TrimSpace(rec.StringProp("value")); v != "" {
				return v
			}
		}
	}
	return domain.DefaultActivePanesWindow
}

// inUseReason says why a running program is in use: it is at work, has text in its input that
// nobody sent yet, or was started inside the window. It is "" when the program is idle.
func inUseReason(live mux.PaneInfo, since time.Time, window string) string {
	switch {
	case isActivePaneStatus(live.Status):
		return activeStatusReason(live.Status)
	case strings.TrimSpace(live.Unsent) != "":
		return "has unsent text"
	case !live.StartedAt.IsZero() && !live.StartedAt.Before(since):
		return "was started " + withinWindow(window)
	}
	return ""
}

func activeStatusReason(status string) string {
	if strings.EqualFold(strings.TrimSpace(status), "needs_input") {
		return "is waiting for you"
	}
	return "is still working"
}

func withinWindow(window string) string {
	if strings.EqualFold(strings.TrimSpace(window), "today") {
		return "today"
	}
	return "within the last " + window
}

func isActivePaneStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "running", "needs_input", "working":
		return true
	default:
		return false
	}
}

func indexPaneTurns(ctx context.Context, st *store.Store, now time.Time) (lastPrompt map[string]time.Time, active map[string]bool) {
	lastPrompt = map[string]time.Time{}
	active = map[string]bool{}
	turns, err := st.List(ctx, domain.Query{Kind: "turn", Limit: 10000})
	if err != nil {
		return lastPrompt, active
	}
	quiet := workers.TurnQuiet(ctx, st)
	for _, tr := range turns {
		if tr.BoolProp("archived") {
			continue
		}
		pid := strings.TrimSpace(tr.StringProp("paneId"))
		if pid == "" {
			continue
		}
		if tr.CreatedAt.After(lastPrompt[pid]) {
			lastPrompt[pid] = tr.CreatedAt
		}
		if !domain.TurnIsOver(domain.KnownWhole(tr), now, quiet) || domain.TurnWaitsForBackground(tr, now) {
			active[pid] = true
		}
	}
	return lastPrompt, active
}

func indexActiveRunPanes(ctx context.Context, st *store.Store) map[string]bool {
	active := map[string]bool{}
	runs, err := st.List(ctx, domain.Query{Kind: "run", Limit: 5000})
	if err != nil {
		return active
	}
	for _, run := range runs {
		if run.BoolProp("archived") || isRunFinished(run) {
			continue
		}
		if pid := strings.TrimSpace(run.StringProp("paneId")); pid != "" {
			active[pid] = true
		}
		for _, step := range domain.ParseStepLogs(run) {
			if pid := strings.TrimSpace(step.PaneID); pid != "" {
				active[pid] = true
			}
		}
	}
	return active
}

func isRunFinished(run domain.Record) bool {
	if domain.RunEnded(run) {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(run.StringProp("status"))) {
	case "done", "completed", "canceled":
		return true
	default:
		return false
	}
}

func paneDisplayTitle(r domain.Record) string {
	return cmp.Or(strings.TrimSpace(r.Title()), "Untitled pane")
}

func pluralWord(n int, singular, plural string) string {
	if n == 1 {
		return singular
	}
	return plural
}

func strArg(args map[string]any, key string) string {
	v, ok := args[key]
	if !ok || v == nil {
		return ""
	}
	return strings.TrimSpace(domain.FormatValue(v))
}

func boolArg(args map[string]any, key string, def bool) bool {
	v, ok := args[key]
	if !ok || v == nil {
		return def
	}
	switch t := v.(type) {
	case bool:
		return t
	case string:
		switch strings.ToLower(strings.TrimSpace(t)) {
		case "true", "1", "yes":
			return true
		case "false", "0", "no":
			return false
		}
	}
	return def
}
