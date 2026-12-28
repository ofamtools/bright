package cleanup

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/mux"
	"bright/internal/store"
	"bright/internal/workers"
)

// PaneArchiveOutcome is the structured result returned by pane.archive_idle.
type PaneArchiveOutcome struct {
	ArchivedCount    int      `json:"archivedCount"`
	ClosedLiveCount  int      `json:"closedLiveCount,omitempty"`
	ArchivedIDs      []string `json:"archivedIds,omitempty"`
	ArchivedTitles   []string `json:"archivedTitles,omitempty"`
	SkippedActive    int      `json:"skippedActive,omitempty"`
	SkippedProtected int      `json:"skippedProtected,omitempty"`
	Window           string   `json:"window"`
	DryRun           bool     `json:"dryRun,omitempty"`
}

// Archived reports whether the action really archived this pane; a dry run archives none.
func (o PaneArchiveOutcome) Archived(paneID string) bool {
	return !o.DryRun && slices.Contains(o.ArchivedIDs, paneID)
}

// IdlePaneSelection holds the candidate idle panes and skip counts for preview and execution.
type IdlePaneSelection struct {
	Window           string
	Eligible         []domain.Record
	SkippedActive    int
	SkippedProtected int
	LiveIDs          map[string]bool // every pane the multiplexer lists; true while its program runs
}

// Run executes a cleanup catalog action through the unified dispatcher entry point.
func Run(ctx context.Context, st *store.Store, m mux.Backend, actionID string, args map[string]any) (string, any, error) {
	switch actionID {
	case "pane.archive_idle":
		return ArchiveIdlePanes(ctx, st, m, args)
	case "task.consolidate_whitespace":
		return ConsolidateTaskWhitespace(ctx, st, args)
	case "checklist.consolidate_whitespace":
		return ConsolidateChecklistWhitespace(ctx, st, args)
	default:
		return "", nil, fmt.Errorf("unknown cleanup action %q", actionID)
	}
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
		if isActivePaneStatus(p.StringProp("runStatus")) {
			sel.SkippedActive++
			continue
		}
		if live, ok := liveByID[p.ID]; ok && live.Alive && livePaneInUse(live, since) {
			sel.SkippedActive++
			continue
		}
		if domain.PaneActive(p, lastPromptByPane[p.ID], since) || activeRunPane[p.ID] || activeTurnPane[p.ID] {
			sel.SkippedActive++
			continue
		}
		if (p.BoolProp("pinned") && !includePinned) || (p.BoolProp("starred") && !includeStarred) {
			sel.SkippedProtected++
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
const NoIdlePanesMessage = "No idle panes to archive"

// NothingIdle is true when the panes could be read and none of them would be archived.
func NothingIdle(ctx context.Context, st *store.Store, m mux.Backend, args map[string]any) bool {
	sel, err := SelectIdlePanes(ctx, st, m, args)
	return err == nil && len(sel.Eligible) == 0
}

// PaneArchiveConfirmSummary formats the confirmation modal summary for idle pane archiving.
func PaneArchiveConfirmSummary(sel IdlePaneSelection) (label, meta, body string) {
	n := len(sel.Eligible)
	paneWord := pluralWord(n, "pane", "panes")
	liveCount := 0
	titles := make([]string, 0, n)
	for _, p := range sel.Eligible {
		if sel.LiveIDs[p.ID] {
			liveCount++
		}
		titles = append(titles, paneDisplayTitle(p))
	}
	label = fmt.Sprintf("%d idle %s", n, paneWord)
	meta = "window " + sel.Window
	if liveCount > 0 {
		meta += fmt.Sprintf(" · %d live PTY", liveCount)
	}
	body = fmt.Sprintf(
		"Close live PTYs and archive %d idle %s (outside %s window): %s.\n\nActive, running, waiting, pinned, and starred panes are untouched. Press u to bring all %d back at once; closed programs are not started again.",
		n, paneWord, sel.Window, firstTitles(titles), n,
	)
	return label, meta, body
}

// ArchiveIdlePanes closes eligible live PTYs and archives all eligible idle panes atomically.
func ArchiveIdlePanes(ctx context.Context, st *store.Store, m mux.Backend, args map[string]any) (string, PaneArchiveOutcome, error) {
	dryRun := boolArg(args, "dryRun", false)
	sel, err := SelectIdlePanes(ctx, st, m, args)
	if err != nil {
		return "", PaneArchiveOutcome{}, err
	}
	out := PaneArchiveOutcome{SkippedActive: sel.SkippedActive, SkippedProtected: sel.SkippedProtected, Window: sel.Window, DryRun: dryRun}
	if len(sel.Eligible) == 0 {
		return NoIdlePanesMessage, out, nil
	}
	panes := sel.Eligible
	if !dryRun {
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
			return "", PaneArchiveOutcome{}, err
		}
	}
	out.ArchivedCount = len(panes)
	for _, p := range panes {
		out.ArchivedIDs = append(out.ArchivedIDs, p.ID)
		out.ArchivedTitles = append(out.ArchivedTitles, paneDisplayTitle(p))
	}
	word := pluralWord(len(panes), "pane", "panes")
	if dryRun {
		return fmt.Sprintf("Dry run: %d idle %s would be archived (window: %s): %s", len(panes), word, sel.Window, firstTitles(out.ArchivedTitles)), out, nil
	}
	return fmt.Sprintf("Archived %d idle %s (window: %s) — u to undo", len(panes), word, sel.Window), out, nil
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

// livePaneInUse says whether a running program is at work, was started inside the window, or has
// text in its input that nobody sent yet.
func livePaneInUse(live mux.PaneInfo, since time.Time) bool {
	return isActivePaneStatus(live.Status) ||
		(!live.StartedAt.IsZero() && !live.StartedAt.Before(since)) ||
		strings.TrimSpace(live.Unsent) != ""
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
