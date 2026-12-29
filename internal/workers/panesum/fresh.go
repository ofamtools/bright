package panesum

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// LatestReport returns the most recently updated summary_report for sourceKind="pane" and paneID.
func LatestReport(reports []domain.Record, paneID string) *domain.Record {
	var latest *domain.Record
	for _, r := range reports {
		if r.StringProp("sourceKind") != domain.SummaryScopePane || r.StringProp("sourceId") != paneID {
			continue
		}
		if latest == nil || r.UpdatedAt.After(latest.UpdatedAt) {
			rc := r
			latest = &rc
		}
	}
	return latest
}

// Usable reports whether a report holds a finished summary. A failed run leaves plain text in
// the report, and that must not keep a later run from trying again.
func Usable(report domain.Record) bool {
	switch report.StringProp("status") {
	case domain.SummaryStatusQueued, domain.SummaryStatusRunning, domain.SummaryStatusFailed:
		return false
	}
	return !report.BoolProp("fallback")
}

// Covers reports whether a report is about all that was said in turns: none came after its run
// began, and none that it lists got its whole answer later. Marking a turn read or sweeping it
// changes the turn too, so UpdatedAt does not count here.
func Covers(report domain.Record, turns []domain.Record) bool {
	began := parseTimestamp(report.StringProp("startedAt"))
	if began.IsZero() {
		began = report.CreatedAt
	}
	listed := domain.RecordStringSlice(report.Props["turnIds"])
	return !slices.ContainsFunc(turns, func(tr domain.Record) bool {
		if !slices.Contains(listed, tr.ID) && tr.CreatedAt.After(began) {
			return true
		}
		// startedAt has whole seconds only.
		return parseTimestamp(tr.StringProp("wholeAt")).Truncate(time.Second).After(began)
	})
}

// Reuse says what a pane needs when its summary is asked for: nothing, because the report
// that it returns still covers all turns; a report without a model; or, with an empty mode, a report in
// the way that the settings say.
func Reuse(pane domain.Record, turns []domain.Record, latest *domain.Record) (kept *domain.Record, mode string) {
	if _, fresh := Fresh(pane, turns, latest); !fresh {
		return nil, ""
	}
	if latest == nil {
		return nil, domain.SummaryModeHeuristic
	}
	if !Usable(*latest) {
		return nil, "" // the last run failed: try again
	}
	// An unread report without a model costs nothing to write again, and that keeps the services
	// and files in it current.
	plain, read := latest.StringProp("mode") == domain.SummaryModeHeuristic, latest.BoolProp("read")
	if Covers(*latest, turns) && (!plain || read) {
		return latest, ""
	}
	if !plain && !read {
		return nil, "" // plain text would replace what the model wrote
	}
	return nil, domain.SummaryModeHeuristic
}

// Fresh returns a reusable pane summary without invoking an LLM when:
//   - the pane (or its latest pane summary_report) already has a non-empty summary AND
//     no turn on that pane has CreatedAt or UpdatedAt newer than summarizedAt, OR
//   - all turns on the pane already carry individual summary properties that can be composed.
func Fresh(pane domain.Record, turns []domain.Record, existingReport *domain.Record) (string, bool) {
	sum := strings.TrimSpace(pane.StringProp("summary"))
	at := parseTimestamp(pane.StringProp("summarizedAt"))
	if existingReport != nil && Usable(*existingReport) {
		if sum == "" {
			sum = cmp.Or(
				strings.TrimSpace(existingReport.StringProp("outline")),
				strings.TrimSpace(existingReport.StringProp("summary")),
				strings.TrimSpace(existingReport.StringProp("body")),
			)
		}
		if at.IsZero() {
			at = parseTimestamp(existingReport.StringProp("completedAt"))
			if at.IsZero() {
				at = existingReport.UpdatedAt
			}
		}
	}
	if at.IsZero() && sum != "" {
		at = pane.UpdatedAt
	}
	if sum != "" && !at.IsZero() {
		newer := slices.ContainsFunc(turns, func(tr domain.Record) bool {
			return tr.CreatedAt.After(at) || tr.UpdatedAt.After(at)
		})
		if !newer {
			return sum, true
		}
	}
	if len(turns) == 0 {
		return "", false
	}
	ordered := slices.Clone(turns)
	slices.SortStableFunc(ordered, func(a, b domain.Record) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	parts := make([]string, 0, len(ordered))
	for _, tr := range ordered {
		s := strings.TrimSpace(tr.StringProp("summary"))
		if s == "" {
			return "", false
		}
		parts = append(parts, "- "+s)
	}
	return strings.Join(parts, "\n"), len(parts) > 0
}

func parseTimestamp(raw string) time.Time {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t
	}
	t, _ := time.Parse(time.RFC3339, s)
	return t
}
