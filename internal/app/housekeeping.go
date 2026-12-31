package app

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/housekeeping"
	"ofam.dev/mabuchii/internal/page/form"
	"ofam.dev/mabuchii/internal/page/picker"
)

// openHousekeepingModal scans the store for data inconsistencies and opens an
// interactive multi-select checkbox dialog backed by the shared form.Dropdown.
func (a *App) openHousekeepingModal() {
	report, err := housekeeping.Scan(context.Background(), a.store, a.mux)
	if err != nil {
		a.ui.setStatus("Housekeeping scan failed: "+err.Error(), true)
		return
	}
	if report.TotalItems == 0 || len(report.Findings) == 0 {
		a.ui.setStatus("Housekeeping: store is clean (0 inconsistencies)", false)
		return
	}
	selectSafe := a.ui.settingBool(housekeeping.SettingDefaultSelectSafe, housekeeping.DefaultSelectSafe)
	ask, byID := housekeepingAsk(report, selectSafe)

	a.openTreeDropdownDialog(ask, false, func(chosen []string) {
		selectedChecks := filterHousekeepingCheckIDs(chosen, byID)
		if len(selectedChecks) == 0 {
			a.ui.setStatus("Housekeeping: no checks selected", false)
			return
		}
		if err := a.runAction("housekeeping.fix", map[string]any{
			"checks": strings.Join(selectedChecks, ","),
		}); err == nil {
			a.reloadCache()
		}
	}, nil, nil, func(target string) {
		f, ok := byID[target]
		if !ok {
			return
		}
		items := housekeepingSampleItems(f)
		crumb := truncateTitle(f.Title, 24)
		a.tellOpenModal(form.PushDropdownLevel("Housekeeping Samples", crumb, items))
	})
}

func housekeepingAsk(report housekeeping.Report, selectSafe bool) (form.DropdownAsk, map[string]housekeeping.Finding) {
	byID := make(map[string]housekeeping.Finding, len(report.Findings))
	items := make([]picker.Item, 0, len(report.Findings)*2)
	selected := make(map[string]bool, len(report.Findings))

	for _, f := range report.Findings {
		byID[f.ID] = f
		if selectSafe && f.SafeDefault {
			selected[f.ID] = true
		}
		badge, color := "SAFE", "emerald"
		if !f.SafeDefault {
			badge, color = "REVIEW", "amber"
		}
		items = append(items, picker.Item{
			ID:     f.ID,
			Label:  fmt.Sprintf("%s (%s)", f.Title, formatGroupedInt(f.Count)),
			Badge:  badge,
			Detail: formatFindingDetail(f),
			Color:  color,
		})
	}
	for _, f := range report.Findings {
		if len(f.Samples) == 0 {
			continue
		}
		items = append(items, picker.Item{
			ID:     "__drill__:" + f.ID,
			Label:  fmt.Sprintf("Inspect samples · %s (%d of %s)", f.Title, len(f.Samples), formatGroupedInt(f.Count)),
			Badge:  "SAMPLES",
			Detail: formatSamplePreview(f.Samples),
			Color:  "cyan",
		})
	}

	noticeText := fmt.Sprintf("Found %s inconsistencies across %d categories. Review selections and confirm to clean.",
		formatGroupedInt(report.TotalItems), len(report.Findings))
	trail := []string{fmt.Sprintf("%s item(s) · %d checks", formatGroupedInt(report.TotalItems), len(report.Findings))}

	return form.DropdownAsk{
		FieldIdx:    -1,
		Title:       "Housekeeping",
		MultiSelect: true,
		CanDrill:    true,
		NormalStart: true,
		Trail:       trail,
		Items:       items,
		Selected:    selected,
		Notice:      noticeText,
		NoticeTone:  "info",
	}, byID
}

func housekeepingSampleItems(f housekeeping.Finding) []picker.Item {
	items := make([]picker.Item, 0, len(f.Samples)+1)
	color := "emerald"
	if !f.SafeDefault {
		color = "amber"
	}
	items = append(items, picker.Item{
		ID:     f.ID,
		Label:  fmt.Sprintf("Apply fix: %s (%s)", f.Title, formatGroupedInt(f.Count)),
		Badge:  f.Category,
		Detail: f.FixSummary,
		Color:  color,
	})
	for i, s := range f.Samples {
		detail := s.Note
		if detail == "" {
			detail = strings.ReplaceAll(s.Kind, "_", " ")
		}
		items = append(items, picker.Item{
			ID:     fmt.Sprintf("__sample__:%s:%d", f.ID, i),
			Label:  s.Title,
			Badge:  strings.ReplaceAll(s.Kind, "_", " "),
			Detail: detail,
			Color:  "muted",
		})
	}
	return items
}

func filterHousekeepingCheckIDs(chosen []string, valid map[string]housekeeping.Finding) []string {
	seen := make(map[string]bool, len(chosen))
	out := make([]string, 0, len(chosen))
	for _, id := range chosen {
		if _, ok := valid[id]; ok && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func formatFindingDetail(f housekeeping.Finding) string {
	tag := "Safe default"
	if !f.SafeDefault {
		tag = "Workflow review"
	}
	base := tag + " — " + f.FixSummary
	if preview := formatSamplePreview(f.Samples); preview != "" {
		return base + " (" + preview + ")"
	}
	return base
}

func formatSamplePreview(samples []housekeeping.Sample) string {
	limit := min(3, len(samples))
	if limit == 0 {
		return ""
	}
	titles := make([]string, 0, limit)
	for i := range limit {
		if t := strings.TrimSpace(samples[i].Title); t != "" {
			titles = append(titles, truncateTitle(t, 30))
		}
	}
	return strings.Join(titles, ", ")
}

func formatGroupedInt(n int) string {
	neg := n < 0
	if neg {
		n = -n
	}
	s := strconv.Itoa(n)
	if len(s) <= 3 {
		if neg {
			return "-" + s
		}
		return s
	}
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	rem := len(s) % 3
	if rem > 0 {
		b.WriteString(s[:rem])
	}
	for i := rem; i < len(s); i += 3 {
		if b.Len() > 0 && (!neg || b.Len() > 1) {
			b.WriteByte(',')
		}
		b.WriteString(s[i : i+3])
	}
	return b.String()
}
