// Package nightly safely shuts down and archives panes that are done working
// and dispatches both pane.archive_done and report.daily_sessions.
package nightly

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/dailysessions"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/workers"
	"ofam.dev/mabuchii/internal/workers/panesum"
)

// ArchiveOptions configures a pane.archive_done run. Nil pointer overrides fall back to store settings.
type ArchiveOptions struct {
	IdleMinutes    *int
	KeepPinned     *bool
	IncludeShells  *bool
	GenerateReport *bool
	DryRun, Force  bool
	WebBase        string
	Now            time.Time
}

// ArchivedPane records a pane archived (or eligible under dryRun).
type ArchivedPane struct {
	PaneID         string `json:"paneId"`
	Title          string `json:"title"`
	SessionID      string `json:"sessionId,omitempty"`
	TranscriptPath string `json:"transcriptPath,omitempty"`
	ReusedSummary  bool   `json:"reusedSummary"`
}

// SkippedPane explains why an active pane was intentionally kept open.
type SkippedPane struct {
	PaneID string `json:"paneId"`
	Title  string `json:"title"`
	Reason string `json:"reason"`
}

// ArchiveResult summarizes the outcome of pane.archive_done.
type ArchiveResult struct {
	DryRun          bool                        `json:"dryRun"`
	SkippedDisabled bool                        `json:"skippedDisabled,omitempty"`
	Archived        []ArchivedPane              `json:"archived"`
	Skipped         []SkippedPane               `json:"skipped"`
	Report          *dailysessions.ReportResult `json:"report,omitempty"`
}

// Outcome is what an action made, and what the window does with it.
type Outcome struct {
	Message, UIEffect string
	Done              any
	Meta              map[string]any
}

// RunAction executes report.daily_sessions or pane.archive_done from raw catalog args.
func RunAction(ctx context.Context, st *store.Store, m mux.Backend, actionID string, args map[string]any) (Outcome, error) {
	return RunActionWithWebBase(ctx, st, m, actionID, args, "")
}

// RunActionWithWebBase executes report.daily_sessions or pane.archive_done with an explicit active Web base URL.
func RunActionWithWebBase(ctx context.Context, st *store.Store, m mux.Backend, actionID string, args map[string]any, webBase string) (Outcome, error) {
	webBase = strings.TrimSpace(webBase)
	if webBase == "" {
		if wp, ok := m.(interface{ WebURL() string }); ok {
			webBase = strings.TrimSpace(wp.WebURL())
		}
	}
	if actionID == "report.daily_sessions" {
		res, rerr := dailysessions.GenerateReport(ctx, st, m, dailysessions.ReportOptions{
			Date: strArg(args, "date"), SummarizeMissing: boolArg(args, "summarizeMissing", true), Slug: strArg(args, "slug"), WebBase: webBase,
		})
		if rerr != nil {
			return Outcome{}, rerr
		}
		return Outcome{
			Message: fmt.Sprintf("Daily sessions report %s: %d session(s) (%d reused, %d generated)", res.Slug, res.SessionCount, res.ReusedSummaries, res.GeneratedSummaries),
			Done:    res, UIEffect: "page.open", Meta: map[string]any{"pageId": res.Page.ID},
		}, nil
	}
	opts := ArchiveOptions{
		IdleMinutes: optIntArg(args, "idleMinutes"), KeepPinned: optBoolArg(args, "keepPinned"),
		IncludeShells: optBoolArg(args, "includeShells"), GenerateReport: optBoolArg(args, "generateReport"),
		DryRun: boolArg(args, "dryRun", false), Force: boolArg(args, "force", false), WebBase: webBase,
	}
	res, aerr := ArchiveDone(ctx, st, m, opts)
	if aerr != nil {
		return Outcome{}, aerr
	}
	if res.SkippedDisabled {
		return Outcome{Message: "Nightly pane archive disabled (panes.nightly_archive_enabled=false)", Done: res}, nil
	}
	return Outcome{Message: fmt.Sprintf("Archived %d pane(s), skipped %d (dryRun=%v)", len(res.Archived), len(res.Skipped), res.DryRun), Done: res}, nil
}

// ArchiveDone evaluates every pane with strict safety checks, stamps session info and
// reuse-first summaries onto eligible done panes, closes live PTYs, archives them,
// and optionally generates the Daily Sessions report.
func ArchiveDone(ctx context.Context, st *store.Store, m mux.Backend, opts ArchiveOptions) (ArchiveResult, error) {
	if st == nil {
		return ArchiveResult{}, fmt.Errorf("store is required")
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	if !opts.Force && !workers.SettingBool(ctx, st, "panes.nightly_archive_enabled", true) {
		return ArchiveResult{DryRun: opts.DryRun, SkippedDisabled: true}, nil
	}

	idleMinutes := resolveOptInt(opts.IdleMinutes, settingInt(ctx, st, "panes.nightly_archive_idle_minutes", 30))
	keepPinned := resolveOptBool(opts.KeepPinned, workers.SettingBool(ctx, st, "panes.nightly_archive_keep_pinned", true))
	includeShells := resolveOptBool(opts.IncludeShells, workers.SettingBool(ctx, st, "panes.nightly_archive_include_shells", false))
	generateReport := resolveOptBool(opts.GenerateReport, workers.SettingBool(ctx, st, "panes.nightly_daily_report", true))

	allPanes, err := st.List(ctx, domain.Query{Kind: "pane", IncludeArchived: true})
	if err != nil {
		return ArchiveResult{}, err
	}
	allTurns, _ := st.List(ctx, domain.Query{Kind: "turn", IncludeArchived: true})
	allReports, _ := st.List(ctx, domain.Query{Kind: "summary_report", IncludeArchived: true})
	turnsByPane, liveByID := dailysessions.IndexTurnsByPane(allTurns), dailysessions.IndexLivePanes(m)
	rules := archiveRules{
		keepPinned: keepPinned, includeShells: includeShells, now: now,
		idleWindow: time.Duration(max(0, idleMinutes)) * time.Minute, quiet: workers.TurnQuiet(ctx, st),
	}
	busy := collectBusyPanes(ctx, st)

	res := ArchiveResult{DryRun: opts.DryRun}
	for _, pane := range allPanes {
		paneTurns := turnsByPane[pane.ID]
		live, hasLive := liveByID[pane.ID]
		if reason := skipArchiveReason(pane, paneTurns, live, hasLive, busy, rules); reason != "" {
			res.Skipped = append(res.Skipped, SkippedPane{PaneID: pane.ID, Title: pane.Title(), Reason: reason})
			continue
		}
		sid, tp := domain.PaneSessionInfo(pane, paneTurns)
		reusedSum, fresh := workers.PaneSummaryFresh(pane, paneTurns, panesum.LatestReport(allReports, pane.ID))
		if opts.DryRun {
			res.Archived = append(res.Archived, ArchivedPane{PaneID: pane.ID, Title: pane.Title(), SessionID: sid, TranscriptPath: tp, ReusedSummary: fresh})
			continue
		}
		if !fresh && len(paneTurns) > 0 {
			_, _ = workers.Summarize(ctx, st, workers.SummaryRequest{Scope: domain.SummaryScopePane, TargetID: pane.ID})
		}
		// A summary can take most of a minute, for this pane or for one before it. Look again.
		current, reason := recheckPane(ctx, st, m, pane.Ref(), rules)
		if reason != "" {
			res.Skipped = append(res.Skipped, SkippedPane{PaneID: pane.ID, Title: pane.Title(), Reason: reason})
			continue
		}
		pane = current
		patch := map[string]any{"archived": true, "archivedAt": now.UTC().Format(time.RFC3339), "runStatus": "archived"}
		if sid != "" && strings.TrimSpace(pane.StringProp("sessionId")) == "" {
			patch["sessionId"] = sid
		}
		if tp != "" && strings.TrimSpace(pane.StringProp("transcriptPath")) == "" {
			patch["transcriptPath"] = tp
		}
		if fresh && reusedSum != "" {
			if strings.TrimSpace(pane.StringProp("summary")) == "" {
				patch["summary"] = reusedSum
			}
			if strings.TrimSpace(pane.StringProp("summarizedAt")) == "" {
				patch["summarizedAt"] = now.UTC().Format(time.RFC3339Nano)
			}
		}
		if _, perr := st.Patch(ctx, pane.Ref(), patch); perr != nil {
			res.Skipped = append(res.Skipped, SkippedPane{PaneID: pane.ID, Title: pane.Title(), Reason: "patch_error: " + perr.Error()})
			continue
		}
		if m != nil {
			_ = m.Close(pane.ID)
		}
		res.Archived = append(res.Archived, ArchivedPane{PaneID: pane.ID, Title: pane.Title(), SessionID: sid, TranscriptPath: tp, ReusedSummary: fresh})
	}
	if generateReport && !opts.DryRun && (len(res.Archived) > 0 || dailysessions.HasActivityOnDay(allPanes, turnsByPane, liveByID, now)) {
		if rep, rerr := dailysessions.GenerateReport(ctx, st, m, dailysessions.ReportOptions{Date: now.Local().Format("2006-01-02"), SummarizeMissing: true, WebBase: opts.WebBase, Now: now}); rerr == nil {
			res.Report = &rep
		}
	}
	return res, nil
}

// archiveRules are the settings and the time of one run.
type archiveRules struct {
	keepPinned, includeShells bool
	idleWindow, quiet         time.Duration
	now                       time.Time
}

// busyPanes are the panes that other records still need.
type busyPanes struct {
	runIDs, runPanes, servicePanes, askingPanes map[string]bool
}

func collectBusyPanes(ctx context.Context, st *store.Store) busyPanes {
	runIDs, runPanes := collectActivePipelineState(ctx, st)
	return busyPanes{runIDs: runIDs, runPanes: runPanes, servicePanes: collectRunningServicePanes(ctx, st), askingPanes: collectAskingPanes(ctx, st)}
}

// recheckPane reads all that decides about a pane again, and says why it has to stay open now.
func recheckPane(ctx context.Context, st *store.Store, m mux.Backend, ref domain.Ref, rules archiveRules) (domain.Record, string) {
	pane, err := st.Get(ctx, ref)
	if err != nil {
		return domain.Record{}, "read_error: " + err.Error()
	}
	paneTurns, err := st.List(ctx, domain.Query{Kind: "turn", IncludeArchived: true, Filters: map[string]string{"paneId": ref.ID}})
	if err != nil {
		return domain.Record{}, "read_error: " + err.Error()
	}
	var live mux.PaneInfo
	hasLive := false
	if m != nil {
		live, hasLive = m.Get(ref.ID)
	}
	return pane, skipArchiveReason(pane, paneTurns, live, hasLive, collectBusyPanes(ctx, st), rules)
}

func skipArchiveReason(pane domain.Record, paneTurns []domain.Record, live mux.PaneInfo, hasLive bool, busy busyPanes, rules archiveRules) string {
	now, idleWindow := rules.now, rules.idleWindow
	if pane.BoolProp("archived") || strings.EqualFold(pane.StringProp("runStatus"), "archived") {
		return "already_archived"
	}
	if rs := strings.ToLower(strings.TrimSpace(pane.StringProp("runStatus"))); rs == "running" || rs == "needs_input" {
		return "status_" + rs
	}
	if rules.keepPinned && pane.BoolProp("pinned") {
		return "pinned"
	}
	if h := strings.TrimSpace(pane.StringProp("harness")); !rules.includeShells && (h == "" || domain.IsShellHarness(h)) {
		return "shell"
	}
	if busy.runPanes[pane.ID] || busy.runIDs[strings.TrimSpace(pane.StringProp("runId"))] {
		return "active_pipeline"
	}
	if busy.servicePanes[pane.ID] {
		return "running_service"
	}
	if busy.askingPanes[pane.ID] {
		return "waiting_for_answer"
	}
	for _, tr := range paneTurns {
		if !domain.TurnIsOver(tr, now, rules.quiet) {
			return "turn_not_over"
		}
		if domain.TurnWaitsForBackground(tr, now) {
			return "turn_waiting_background"
		}
	}
	if hasLive && live.Alive {
		switch {
		case strings.TrimSpace(live.Unsent) != "":
			return "unsent_input"
		case live.Shell == mux.ShellProgram:
			return "shell_program_running"
		case live.Status == "running" || live.Status == "needs_input":
			return "live_" + live.Status
		case idleWindow > 0 && !live.LastOutput.IsZero() && now.Sub(live.LastOutput) < idleWindow:
			return "recent_output"
		}
	}
	if idleWindow > 0 {
		hasStamp := hasLive && live.Alive && !live.LastOutput.IsZero()
		for _, prop := range []string{domain.LastWorkProp, "lastHookAt"} {
			if ts := dailysessions.ParseTimeProp(pane.StringProp(prop)); !ts.IsZero() {
				hasStamp = true
				if now.Sub(ts) < idleWindow {
					return "recent_work"
				}
			}
		}
		for _, tr := range paneTurns {
			if !tr.UpdatedAt.IsZero() {
				hasStamp = true
				if now.Sub(tr.UpdatedAt) < idleWindow {
					return "recent_turn"
				}
			}
		}
		if !hasStamp && !pane.UpdatedAt.IsZero() && now.Sub(pane.UpdatedAt) < idleWindow {
			return "recent_pane"
		}
	}
	return ""
}

func collectActivePipelineState(ctx context.Context, st *store.Store) (runIDs, paneIDs map[string]bool) {
	runIDs, paneIDs = map[string]bool{}, map[string]bool{}
	runs, _ := st.List(ctx, domain.Query{Kind: "run"})
	for _, r := range runs {
		if stt := strings.ToLower(strings.TrimSpace(r.StringProp("status"))); stt != "running" && stt != "needs_input" && stt != "paused" {
			continue
		}
		runIDs[r.ID] = true
		addPaneRef(paneIDs, r.StringProp("paneId"))
		for _, pid := range domain.RecordStringSlice(r.Props["paneIds"]) {
			addPaneRef(paneIDs, pid)
		}
		collectRelatedPanes(ctx, st, r.Ref(), "", paneIDs)
	}
	return runIDs, paneIDs
}

func collectRunningServicePanes(ctx context.Context, st *store.Store) map[string]bool {
	panes := map[string]bool{}
	svcs, _ := st.List(ctx, domain.Query{Kind: "service"})
	for _, svc := range svcs {
		if !strings.EqualFold(strings.TrimSpace(svc.StringProp("status")), "running") {
			continue
		}
		addPaneRef(panes, svc.StringProp("paneId"))
		collectRelatedPanes(ctx, st, svc.Ref(), "runs_service", panes)
	}
	return panes
}

// collectAskingPanes are the panes whose agent asked the owner something that is still open. The
// answer goes back to that pane.
func collectAskingPanes(ctx context.Context, st *store.Store) map[string]bool {
	panes := map[string]bool{}
	for _, kind := range []string{"decision", "question"} {
		asks, _ := st.List(ctx, domain.Query{Kind: kind})
		for _, q := range asks {
			if domain.NeedsAnswer(q) && q.StringProp("direction") != "from_user" {
				addPaneRef(panes, q.StringProp("paneId"))
			}
		}
	}
	return panes
}

func collectRelatedPanes(ctx context.Context, st *store.Store, ref domain.Ref, edge string, out map[string]bool) {
	rels, _ := st.Related(ctx, ref, edge)
	for _, rel := range rels {
		if rel.To.Kind == "pane" {
			out[rel.To.ID] = true
		}
		if rel.From.Kind == "pane" {
			out[rel.From.ID] = true
		}
	}
}

func addPaneRef(out map[string]bool, pid string) {
	if pid = strings.TrimSpace(pid); pid != "" {
		out[pid] = true
	}
}

func settingInt(ctx context.Context, st *store.Store, id string, def int) int {
	rec, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: id})
	if err != nil {
		return def
	}
	if v := rec.IntProp("value"); v != 0 || strings.TrimSpace(rec.StringProp("value")) == "0" {
		return v
	}
	if parsed, err := strconv.Atoi(strings.TrimSpace(rec.StringProp("value"))); err == nil {
		return parsed
	}
	return def
}

func resolveOptInt(p *int, def int) int {
	if p != nil {
		return *p
	}
	return def
}

func resolveOptBool(p *bool, def bool) bool {
	if p != nil {
		return *p
	}
	return def
}

func strArg(args map[string]any, key string) string {
	if v := args[key]; v != nil {
		return strings.TrimSpace(domain.FormatValue(v))
	}
	return ""
}

func boolArg(args map[string]any, key string, def bool) bool {
	switch t := args[key].(type) {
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

func optBoolArg(args map[string]any, key string) *bool {
	if args[key] == nil {
		return nil
	}
	b := boolArg(args, key, false)
	return &b
}

func optIntArg(args map[string]any, key string) *int {
	var n int
	switch t := args[key].(type) {
	case int:
		n = t
	case int64:
		n = int(t)
	case float64:
		n = int(t)
	case string:
		parsed, err := strconv.Atoi(strings.TrimSpace(t))
		if err != nil {
			return nil
		}
		n = parsed
	default:
		return nil
	}
	return &n
}
