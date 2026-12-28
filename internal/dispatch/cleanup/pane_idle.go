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

// IdlePaneSelection holds the candidate idle panes and skip counts for preview and execution.
type IdlePaneSelection struct {
	Window           string
	Eligible         []domain.Record
	SkippedActive    int
	SkippedProtected int
	LiveIDs          map[string]bool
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
			if info.Alive {
				liveIDs[info.ID] = true
			}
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
		if live, ok := liveByID[p.ID]; ok && live.Alive && isActivePaneStatus(live.Status) {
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

// NoIdlePanesMessage returns a friendly message when zero idle panes match.
func NoIdlePanesMessage(sel IdlePaneSelection) string {
	return "No idle panes to archive"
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
	shown := titles[:min(4, len(titles))]
	titleList := strings.Join(shown, ", ")
	if len(titles) > 4 {
		titleList += fmt.Sprintf(" (+%d more)", len(titles)-4)
	}
	label = fmt.Sprintf("%d idle %s", n, paneWord)
	meta = "window " + sel.Window
	if liveCount > 0 {
		meta += fmt.Sprintf(" · %d live PTY", liveCount)
	}
	body = fmt.Sprintf(
		"Close live PTYs and archive %d idle %s (outside %s window): %s.\n\nActive, running, waiting, pinned, and starred panes are untouched. Press u to undo all %d at once.",
		n, paneWord, sel.Window, titleList, n,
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
	if len(sel.Eligible) == 0 {
		return NoIdlePanesMessage(sel), PaneArchiveOutcome{
			SkippedActive:    sel.SkippedActive,
			SkippedProtected: sel.SkippedProtected,
			Window:           sel.Window,
			DryRun:           dryRun,
		}, nil
	}

	titles := make([]string, len(sel.Eligible))
	ids := make([]string, len(sel.Eligible))
	refs := make([]domain.Ref, len(sel.Eligible))
	for i, p := range sel.Eligible {
		titles[i] = paneDisplayTitle(p)
		ids[i] = p.ID
		refs[i] = p.Ref()
	}

	if dryRun {
		shown := titles[:min(4, len(titles))]
		list := strings.Join(shown, ", ")
		if len(titles) > 4 {
			list += fmt.Sprintf(" (+%d more)", len(titles)-4)
		}
		return fmt.Sprintf("Dry run: %d idle %s would be archived (window: %s): %s", len(sel.Eligible), pluralWord(len(sel.Eligible), "pane", "panes"), sel.Window, list),
			PaneArchiveOutcome{
				ArchivedCount:    len(sel.Eligible),
				ArchivedIDs:      ids,
				ArchivedTitles:   titles,
				SkippedActive:    sel.SkippedActive,
				SkippedProtected: sel.SkippedProtected,
				Window:           sel.Window,
				DryRun:           true,
			}, nil
	}

	closedLive := 0
	if m != nil {
		for _, p := range sel.Eligible {
			if err := m.Close(p.ID); err == nil && sel.LiveIDs[p.ID] {
				closedLive++
			}
		}
	}

	archived, err := st.ArchiveBatch(ctx, refs)
	if err != nil {
		return "", PaneArchiveOutcome{}, err
	}
	archivedIDs := make([]string, len(archived))
	archivedTitles := make([]string, len(archived))
	for i, r := range archived {
		archivedIDs[i] = r.ID
		archivedTitles[i] = paneDisplayTitle(r)
	}
	outcome := PaneArchiveOutcome{
		ArchivedCount:    len(archived),
		ClosedLiveCount:  closedLive,
		ArchivedIDs:      archivedIDs,
		ArchivedTitles:   archivedTitles,
		SkippedActive:    sel.SkippedActive,
		SkippedProtected: sel.SkippedProtected,
		Window:           sel.Window,
	}
	return fmt.Sprintf("Archived %d idle %s (window: %s) — u to undo", len(archived), pluralWord(len(archived), "pane", "panes"), sel.Window), outcome, nil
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
