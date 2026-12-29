package stagelog

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/stagelog"
	"ofam.dev/mabuchii/internal/store"
)

// BoardFilter selects which stage logs appear in BuildBoard.
type BoardFilter struct {
	Stage string
	Kind  string
	Repo  string
	All   bool
	Now   time.Time
}

// StageEntry is one row in a StageBoard section.
type StageEntry struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	LogKind   string    `json:"logKind"`
	Stage     string    `json:"stage,omitempty"`
	State     string    `json:"state"`
	Severity  string    `json:"severity,omitempty"`
	PaneID    string    `json:"paneId,omitempty"`
	Pane      string    `json:"pane,omitempty"`
	LaneID    string    `json:"laneId,omitempty"`
	TaskID    string    `json:"taskId,omitempty"`
	ProjectID string    `json:"projectId,omitempty"`
	Repo      string    `json:"repo,omitempty"`
	Body      string    `json:"body,omitempty"`
	StartedAt time.Time `json:"startedAt,omitzero"`
}

// StageSection groups active entries for one process stage.
type StageSection struct {
	Stage   string       `json:"stage"`
	Title   string       `json:"title"`
	Entries []StageEntry `json:"entries"`
}

// StageBoard is the structured view returned by coordination.stages.
type StageBoard struct {
	Repo        string         `json:"repo,omitempty"`
	Stages      []StageSection `json:"stages"`
	Issues      []StageEntry   `json:"issues"`
	Notes       []StageEntry   `json:"notes,omitempty"`
	ActiveCount int            `json:"activeCount"`
	IssueCount  int            `json:"issueCount"`
	ReadAt      time.Time      `json:"readAt"`
}

// Table renders StageBoard as a clean aligned CLI table grouped by stage and issues.
func (b StageBoard) Table() string {
	var out strings.Builder
	head := "Process stages"
	if b.Repo != "" {
		head += " (" + b.Repo + ")"
	}
	fmt.Fprintf(&out, "%s: %d active, %d open issue(s)\n", head, b.ActiveCount, b.IssueCount)
	if len(b.Stages) == 0 && len(b.Issues) == 0 && len(b.Notes) == 0 {
		out.WriteString("No matching stage logs.\n")
		return out.String()
	}
	type section struct {
		title   string
		entries []StageEntry
	}
	var sections []section
	for _, sec := range b.Stages {
		sections = append(sections, section{sec.Title, sec.Entries})
	}
	if len(b.Issues) > 0 {
		sections = append(sections, section{"Open Issues", b.Issues})
	}
	if len(b.Notes) > 0 {
		sections = append(sections, section{"Notes", b.Notes})
	}
	header := []string{"AGENT", "SUMMARY", "STATE", "STAGE", "REPO", "AGE", "RECORD"}
	most := []int{20, 38, 10, 12, 16, 5, 36}
	rows := [][]string{header}
	breaks := map[int]string{}
	for _, sec := range sections {
		breaks[len(rows)] = sec.title
		for _, e := range sec.entries {
			who := cmp.Or(e.Pane, e.PaneID, "unassigned")
			state := e.State
			if e.LogKind == stagelog.LogKindIssue {
				state = cmp.Or(e.Severity, e.State)
			}
			rows = append(rows, []string{
				who, e.Title, state, cmp.Or(e.Stage, "-"), cmp.Or(e.Repo, "-"),
				domain.AgeSince(e.StartedAt, b.ReadAt), stagelog.Kind + ":" + e.ID,
			})
		}
	}
	widths := make([]int, len(header))
	for _, row := range rows {
		for i := range row {
			row[i] = clipCell(row[i], most[i])
			widths[i] = max(widths[i], utf8.RuneCountInString(row[i]))
		}
	}
	for i, row := range rows {
		if title, ok := breaks[i]; ok {
			fmt.Fprintf(&out, "\n%s\n", title)
		}
		var line strings.Builder
		for c, cell := range row {
			line.WriteString(cell)
			line.WriteString(strings.Repeat(" ", widths[c]-utf8.RuneCountInString(cell)+2))
		}
		out.WriteString("  " + strings.TrimRight(line.String(), " ") + "\n")
	}
	return out.String()
}

// BuildBoard loads stage_log records and groups them into process stage sections and issues.
func BuildBoard(ctx context.Context, st *store.Store, filter BoardFilter) (StageBoard, error) {
	now := filter.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	board := StageBoard{Repo: strings.TrimSpace(filter.Repo), ReadAt: now.UTC()}
	if st == nil {
		return board, nil
	}
	logs, err := st.List(ctx, domain.Query{Kind: stagelog.Kind, Limit: 2000})
	if err != nil {
		return board, err
	}
	panes := map[string]string{}
	if paneRecs, err := st.List(ctx, domain.Query{Kind: "pane", IncludeArchived: true}); err == nil {
		for _, p := range paneRecs {
			panes[p.ID] = p.Title()
		}
	}
	stageFilter := strings.ToLower(strings.TrimSpace(filter.Stage))
	kindFilter := strings.ToLower(strings.TrimSpace(filter.Kind))
	repoFilter := strings.ToLower(strings.TrimSpace(filter.Repo))

	byStage := map[string][]StageEntry{}
	for _, rec := range logs {
		lk := cmp.Or(rec.StringProp("logKind"), stagelog.LogKindStage)
		stVal := rec.StringProp("state")
		stage := strings.ToLower(strings.TrimSpace(rec.StringProp("stage")))
		if stageFilter != "" && stage != stageFilter {
			continue
		}
		if kindFilter != "" && lk != kindFilter {
			continue
		}
		if repoFilter != "" && !strings.EqualFold(strings.TrimSpace(rec.StringProp("repo")), repoFilter) {
			continue
		}
		if !filter.All {
			if lk == stagelog.LogKindStage && stVal != stagelog.StateActive {
				continue
			}
			if lk == stagelog.LogKindIssue && stVal != stagelog.StateOpen {
				continue
			}
		}
		entry := StageEntry{
			ID: rec.ID, Title: rec.Title(), LogKind: lk, Stage: stage, State: stVal,
			Severity: rec.StringProp("severity"), PaneID: rec.StringProp("paneId"),
			Pane: panes[rec.StringProp("paneId")], LaneID: rec.StringProp("laneId"),
			TaskID: rec.StringProp("taskId"), ProjectID: rec.StringProp("projectId"),
			Repo: rec.StringProp("repo"), Body: strings.TrimSpace(rec.StringProp("body")),
			StartedAt: stagelog.LogTime(rec),
		}
		switch lk {
		case stagelog.LogKindIssue:
			board.Issues = append(board.Issues, entry)
			if stVal == stagelog.StateOpen {
				board.IssueCount++
			}
		case stagelog.LogKindNote:
			board.Notes = append(board.Notes, entry)
		default:
			key := cmp.Or(stage, "other")
			byStage[key] = append(byStage[key], entry)
			if stVal == stagelog.StateActive {
				board.ActiveCount++
			}
		}
	}
	order := stagelog.StageOptions(ctx, st)
	seen := map[string]bool{}
	var stageKeys []string
	for _, s := range order {
		if len(byStage[s]) > 0 {
			stageKeys = append(stageKeys, s)
			seen[s] = true
		}
	}
	var extra []string
	for s := range byStage {
		if !seen[s] {
			extra = append(extra, s)
		}
	}
	slices.Sort(extra)
	stageKeys = append(stageKeys, extra...)
	for _, s := range stageKeys {
		entries := byStage[s]
		slices.SortStableFunc(entries, func(a, b StageEntry) int {
			return cmp.Or(b.StartedAt.Compare(a.StartedAt), cmp.Compare(a.ID, b.ID))
		})
		board.Stages = append(board.Stages, StageSection{Stage: s, Title: domain.StageTitle(s), Entries: entries})
	}
	slices.SortStableFunc(board.Issues, func(a, b StageEntry) int {
		return cmp.Or(cmp.Compare(stagelog.SeverityRank(a.Severity), stagelog.SeverityRank(b.Severity)), b.StartedAt.Compare(a.StartedAt), cmp.Compare(a.ID, b.ID))
	})
	slices.SortStableFunc(board.Notes, func(a, b StageEntry) int {
		return cmp.Or(b.StartedAt.Compare(a.StartedAt), cmp.Compare(a.ID, b.ID))
	})
	return board, nil
}

func clipCell(s string, limit int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > limit {
		return string(r[:limit-1]) + "…"
	}
	return s
}
