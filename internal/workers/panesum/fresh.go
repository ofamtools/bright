package panesum

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"bright/internal/domain"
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

// Fresh returns a reusable pane summary without invoking an LLM when:
//   - the pane (or its latest pane summary_report) already has a non-empty summary AND
//     no turn on that pane has CreatedAt or UpdatedAt newer than summarizedAt, OR
//   - all turns on the pane already carry individual summary properties that can be composed.
func Fresh(pane domain.Record, turns []domain.Record, existingReport *domain.Record) (string, bool) {
	sum := strings.TrimSpace(pane.StringProp("summary"))
	at := parseTimestamp(pane.StringProp("summarizedAt"))
	if existingReport != nil {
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
