// Package dailysessions generates reuse-first Daily Sessions Markdown reports
// and safely shuts down and archives panes that are done working.
package dailysessions

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/workers"
	"ofam.dev/mabuchii/internal/workers/panesum"

	mdweb "github.com/ofamtools/o-mdweb"
)

// ReportOptions configures a Daily Sessions Markdown report generation run.
type ReportOptions struct {
	Date, Slug, WebBase string
	SummarizeMissing    bool
	Now                 time.Time
}

// SessionEntry describes one pane included in a Daily Sessions report.
type SessionEntry struct {
	PaneID         string `json:"paneId"`
	Title          string `json:"title"`
	ProjectID      string `json:"projectId,omitempty"`
	ProjectTitle   string `json:"projectTitle"`
	TaskID         string `json:"taskId,omitempty"`
	TaskTitle      string `json:"taskTitle"`
	Harness        string `json:"harness,omitempty"`
	Model          string `json:"model,omitempty"`
	Status         string `json:"status"`
	Archived       bool   `json:"archived"`
	TurnCount      int    `json:"turnCount"`
	SessionID      string `json:"sessionId,omitempty"`
	TranscriptPath string `json:"transcriptPath,omitempty"`
	Summary        string `json:"summary"`
	ReusedSummary  bool   `json:"reusedSummary"`
}

// ReportResult summarizes the generated Daily Sessions page and reuse counts.
type ReportResult struct {
	Date               string         `json:"date"`
	Slug               string         `json:"slug"`
	Page               domain.Record  `json:"page"`
	Sessions           []SessionEntry `json:"sessions"`
	SessionCount       int            `json:"sessionCount"`
	ArchivedCount      int            `json:"archivedCount"`
	ActiveCount        int            `json:"activeCount"`
	ReusedSummaries    int            `json:"reusedSummaries"`
	GeneratedSummaries int            `json:"generatedSummaries"`
}

// GenerateReport collects all panes active or archived on opts.Date, reuses existing
// summaries whenever fresh, and upserts the daily-sessions-YYYY-MM-DD Markdown page.
func GenerateReport(ctx context.Context, st *store.Store, m mux.Backend, opts ReportOptions) (ReportResult, error) {
	if st == nil {
		return ReportResult{}, fmt.Errorf("store is required")
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	loc := now.Local().Location()
	dateStr := cmp.Or(strings.TrimSpace(opts.Date), now.In(loc).Format("2006-01-02"))
	dayStart, err := time.ParseInLocation("2006-01-02", dateStr, loc)
	if err != nil {
		return ReportResult{}, fmt.Errorf("invalid date %q (expected YYYY-MM-DD): %w", dateStr, err)
	}
	dayEnd := dayStart.AddDate(0, 0, 1)

	allPanes, err := st.List(ctx, domain.Query{Kind: "pane", IncludeArchived: true})
	if err != nil {
		return ReportResult{}, err
	}
	allTurns, _ := st.List(ctx, domain.Query{Kind: "turn", IncludeArchived: true})
	allReports, _ := st.List(ctx, domain.Query{Kind: "summary_report", IncludeArchived: true})
	allTasks, _ := st.List(ctx, domain.Query{Kind: "task", IncludeArchived: true})
	turnsByPane, tasksByID, liveByID := IndexTurnsByPane(allTurns), indexByID(allTasks), IndexLivePanes(m)

	var entries []SessionEntry
	archivedCount, activeCount, reusedCount, generatedCount := 0, 0, 0, 0
	for _, pane := range allPanes {
		paneTurns := turnsByPane[pane.ID]
		live, hasLive := liveByID[pane.ID]
		if !paneActiveOnDay(pane, paneTurns, live, hasLive, dayStart, dayEnd) {
			continue
		}
		taskID := paneTaskID(pane, paneTurns)
		taskTitle := "Unassigned Task"
		if tk, ok := tasksByID[taskID]; ok && strings.TrimSpace(tk.Title()) != "" {
			taskTitle = tk.Title()
		} else if taskID != "" {
			taskTitle = taskID
		}
		projID, projTitle := workers.ProjectForRefs(ctx, st, pane.Ref(), domain.Ref{Kind: "task", ID: taskID})
		projTitle = cmp.Or(strings.TrimSpace(projTitle), "Unassigned Project")

		sid, tp := domain.PaneSessionInfo(pane, paneTurns)
		summary, reused, generated := resolvePaneSummary(ctx, st, pane, paneTurns, panesum.LatestReport(allReports, pane.ID), projTitle, taskTitle, opts.SummarizeMissing)
		if reused {
			reusedCount++
		}
		if generated {
			generatedCount++
		}
		isArchived := pane.BoolProp("archived") || strings.EqualFold(pane.StringProp("runStatus"), "archived")
		status := "archived"
		if isArchived {
			archivedCount++
		} else {
			status = cmp.Or(live.Status, strings.TrimSpace(pane.StringProp("runStatus")), "active")
			if !hasLive {
				status = cmp.Or(strings.TrimSpace(pane.StringProp("runStatus")), "active")
			}
			activeCount++
		}
		entries = append(entries, SessionEntry{
			PaneID: pane.ID, Title: cmp.Or(strings.TrimSpace(pane.Title()), pane.ID),
			ProjectID: projID, ProjectTitle: projTitle, TaskID: taskID, TaskTitle: taskTitle,
			Harness: strings.TrimSpace(pane.StringProp("harness")), Model: strings.TrimSpace(pane.StringProp("model")),
			Status: status, Archived: isArchived, TurnCount: len(paneTurns),
			SessionID: sid, TranscriptPath: tp, Summary: summary, ReusedSummary: reused,
		})
	}

	sortEntries(entries)
	slug := cmp.Or(strings.TrimSpace(opts.Slug), "daily-sessions-"+dateStr)
	body := renderDailyReportMarkdown(dateStr, entries, archivedCount, activeCount, reusedCount, generatedCount, opts.WebBase)
	pageRec, err := st.Upsert(ctx, "page", slug, map[string]any{
		"title": fmt.Sprintf("Daily Sessions (%s)", dateStr), "slug": slug, "pageKind": "markdown", "unread": true, "origin": "auto",
		"summary": fmt.Sprintf("%d session(s) (%d archived, %d active) · %d reused summaries, %d generated", len(entries), archivedCount, activeCount, reusedCount, generatedCount),
		"body":    body,
	})
	if err != nil {
		return ReportResult{}, err
	}
	return ReportResult{
		Date: dateStr, Slug: slug, Page: pageRec, Sessions: entries,
		SessionCount: len(entries), ArchivedCount: archivedCount, ActiveCount: activeCount,
		ReusedSummaries: reusedCount, GeneratedSummaries: generatedCount,
	}, nil
}

func resolvePaneSummary(
	ctx context.Context, st *store.Store, pane domain.Record, paneTurns []domain.Record,
	latestRep *domain.Record, projTitle, taskTitle string, summarizeMissing bool,
) (summary string, reused, generated bool) {
	if s, fresh := workers.PaneSummaryFresh(pane, paneTurns, latestRep); fresh {
		return s, true, false
	}
	if summarizeMissing && (len(paneTurns) > 0 || strings.TrimSpace(pane.StringProp("lastOutput")) != "") {
		if res, err := workers.Summarize(ctx, st, workers.SummaryRequest{Scope: domain.SummaryScopePane, TargetID: pane.ID}); err == nil && !res.Skipped {
			if s := cmp.Or(strings.TrimSpace(res.Output.Summary), strings.TrimSpace(res.Output.Outline), strings.TrimSpace(res.Report.StringProp("outline")), strings.TrimSpace(res.Report.StringProp("summary"))); s != "" {
				return s, false, true
			}
		}
	}
	in, _ := domain.AssemblePaneSummaryInput(pane, taskTitle, projTitle, paneTurns, nil, nil, nil)
	return cmp.Or(strings.TrimSpace(domain.SummarySubjectForPane(in).Report().Outline), "(no summary available)"), false, false
}

func renderDailyReportMarkdown(dateStr string, entries []SessionEntry, archivedCount, activeCount, reusedCount, generatedCount int, webBase string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Daily Sessions (%s)\n\n- **Sessions:** %d total (%d archived · %d active)\n- **Summaries:** %d reused · %d newly summarized\n",
		dateStr, len(entries), archivedCount, activeCount, reusedCount, generatedCount)
	if len(entries) == 0 {
		return b.String() + "\nNo sessions were active or archived on this date.\n"
	}
	lastProj, lastTask := "", ""
	for _, e := range entries {
		if e.ProjectTitle != lastProj {
			fmt.Fprintf(&b, "\n## %s\n", e.ProjectTitle)
			lastProj, lastTask = e.ProjectTitle, ""
		}
		if e.TaskTitle != lastTask {
			fmt.Fprintf(&b, "\n### %s\n\n", e.TaskTitle)
			lastTask = e.TaskTitle
		}
		runtime := cmp.Or(e.Harness, "pane")
		if e.Model != "" {
			runtime += " / " + e.Model
		}
		fmt.Fprintf(&b, "- **%s** (`%s` · %s · %d turn(s))\n", e.Title, runtime, e.Status, e.TurnCount)
		if e.SessionID != "" {
			fmt.Fprintf(&b, "  - **Session:** `%s`\n", e.SessionID)
		}
		if e.TranscriptPath != "" {
			fmt.Fprintf(&b, "  - **Transcript:** [%s](%s)\n", filepath.Base(e.TranscriptPath), transcriptLinkURL(webBase, e.TranscriptPath))
		}
		for _, line := range strings.Split(strings.TrimSpace(e.Summary), "\n") {
			if trimmed := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "- ")); trimmed != "" {
				fmt.Fprintf(&b, "  - %s\n", trimmed)
			}
		}
	}
	return strings.TrimSpace(b.String()) + "\n"
}

func transcriptLinkURL(webBase, rawPath string) string {
	clean := filepath.Clean(strings.TrimSpace(rawPath))
	if abs, err := filepath.Abs(clean); err == nil {
		clean = abs
	}
	rel := mdweb.PathURL("/md", clean, false)
	if base := strings.TrimRight(strings.TrimSpace(webBase), "/"); base != "" {
		return base + rel
	}
	return rel
}

func paneTaskID(pane domain.Record, paneTurns []domain.Record) string {
	if tid := strings.TrimSpace(pane.StringProp("taskId")); tid != "" {
		return tid
	}
	for _, tr := range paneTurns {
		if tid := strings.TrimSpace(tr.StringProp("taskId")); tid != "" {
			return tid
		}
	}
	return ""
}

func paneActiveOnDay(pane domain.Record, paneTurns []domain.Record, live mux.PaneInfo, hasLive bool, dayStart, dayEnd time.Time) bool {
	inDay := func(t time.Time) bool { return !t.IsZero() && !t.Before(dayStart) && t.Before(dayEnd) }
	if inDay(pane.CreatedAt) || inDay(pane.UpdatedAt) {
		return true
	}
	for _, prop := range []string{"archivedAt", "lastHookAt", domain.LastWorkProp} {
		if inDay(ParseTimeProp(pane.StringProp(prop))) {
			return true
		}
	}
	for _, tr := range paneTurns {
		if inDay(tr.CreatedAt) || inDay(tr.UpdatedAt) {
			return true
		}
	}
	return hasLive && (inDay(live.StartedAt) || inDay(live.LastOutput))
}

// HasActivityOnDay reports whether any pane or turn was active or archived on now's local date.
func HasActivityOnDay(panes []domain.Record, turnsByPane map[string][]domain.Record, liveByID map[string]mux.PaneInfo, now time.Time) bool {
	loc := now.Local().Location()
	dayStart := time.Date(now.In(loc).Year(), now.In(loc).Month(), now.In(loc).Day(), 0, 0, 0, 0, loc)
	dayEnd := dayStart.AddDate(0, 0, 1)
	for _, p := range panes {
		live, ok := liveByID[p.ID]
		if paneActiveOnDay(p, turnsByPane[p.ID], live, ok, dayStart, dayEnd) {
			return true
		}
	}
	return false
}

func sortEntries(entries []SessionEntry) {
	cmpGroup := func(a, b, unassigned string) int {
		if a == b {
			return 0
		}
		if a == unassigned {
			return 1
		}
		if b == unassigned {
			return -1
		}
		return cmp.Compare(strings.ToLower(a), strings.ToLower(b))
	}
	slices.SortStableFunc(entries, func(a, b SessionEntry) int {
		return cmp.Or(
			cmpGroup(a.ProjectTitle, b.ProjectTitle, "Unassigned Project"),
			cmpGroup(a.TaskTitle, b.TaskTitle, "Unassigned Task"),
			cmp.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title)),
			cmp.Compare(a.PaneID, b.PaneID),
		)
	})
}

// IndexTurnsByPane groups turns by paneId.
func IndexTurnsByPane(turns []domain.Record) map[string][]domain.Record {
	out := make(map[string][]domain.Record)
	for _, tr := range turns {
		if pid := strings.TrimSpace(tr.StringProp("paneId")); pid != "" {
			out[pid] = append(out[pid], tr)
		}
	}
	return out
}

func indexByID(recs []domain.Record) map[string]domain.Record {
	out := make(map[string]domain.Record, len(recs))
	for _, r := range recs {
		out[r.ID] = r
	}
	return out
}

// IndexLivePanes indexes live mux panes by ID.
func IndexLivePanes(m mux.Backend) map[string]mux.PaneInfo {
	out := map[string]mux.PaneInfo{}
	if m != nil {
		for _, info := range m.List() {
			out[info.ID] = info
		}
	}
	return out
}

// ParseTimeProp parses RFC3339Nano or RFC3339 timestamps.
func ParseTimeProp(raw string) time.Time {
	s := strings.TrimSpace(raw)
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t
	}
	t, _ := time.Parse(time.RFC3339, s)
	return t
}
