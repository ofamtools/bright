package data

import (
	"cmp"
	"sort"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/grid"

	"github.com/mattn/go-runewidth"
)

// columnsFor returns the ordered table columns for sc. In summary mode (allCols == false),
// it leads with the noun's effective label property, appends declared summary columns, and
// ends with a trailing "id". In all-columns mode (allCols == true), every schema property
// and every ad-hoc property present on any loaded record is included before trailing "id" so
// zero properties are hidden.
func columnsFor(sc domain.NounSchema, rows []domain.Record, allCols bool) []string {
	label := sc.EffectiveLabelProp()
	cols := []string{label}
	seen := map[string]bool{label: true, "id": true}
	add := func(name string) {
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		cols = append(cols, name)
	}
	for _, col := range sc.Columns {
		add(col)
	}
	if allCols {
		for _, ps := range sc.Properties {
			add(ps.Name)
		}
		var extras []string
		extraSeen := map[string]bool{}
		for _, r := range rows {
			for k := range r.Props {
				if !seen[k] && !extraSeen[k] {
					extraSeen[k] = true
					extras = append(extras, k)
				}
			}
		}
		sort.Strings(extras)
		for _, k := range extras {
			add(k)
		}
		add("kind")
	}
	cols = append(cols, "id")
	return cols
}

// propertySpecFor resolves the effective PropertySpec for prop on rec, including dynamic
// valueType/targetKind/options metadata on "setting" records.
func propertySpecFor(sc domain.NounSchema, rec domain.Record, prop string) (domain.PropertySpec, bool) {
	ps, ok := sc.PropertySpec(prop)
	if !ok {
		ps = domain.PropertySpec{Name: prop}
	}
	return domain.ValueSpec(rec, ps), ok || rec.Kind == "setting" && prop == "value"
}

// propertyTypeLabel formats a concise type badge for a column/cell (e.g. "ref->task", "enum").
func propertyTypeLabel(sc domain.NounSchema, rec domain.Record, prop string) string {
	switch prop {
	case "id":
		return "id"
	case "kind":
		return "kind"
	}
	ps, ok := propertySpecFor(sc, rec, prop)
	if ok && ps.Type != "" {
		if ps.Type == domain.PropRef && ps.TargetKind != "" {
			return "ref->" + ps.TargetKind
		}
		return string(ps.Type)
	}
	if raw, exists := rec.Props[prop]; exists && raw != nil {
		switch raw.(type) {
		case bool:
			return "bool"
		case int, int64, float64:
			return "int"
		case map[string]any, []any:
			return "json"
		}
	}
	return "string"
}

// cellTextSingleLine returns a single-line representation of rec's prop value for grid cells
// and the bottom peek bar, preserving visibility of line breaks with "↵" and avoiding raw JSON dumps.
func cellTextSingleLine(s page.Snapshot, rec domain.Record, prop string) string {
	if rec.Kind == "query" && prop == "conditions" {
		if sum := domain.QueryConditionSummary(rec.Props["conditions"]); sum != "" {
			return grid.OneLine(sum)
		}
	}
	if raw, ok := rec.Prop(prop); ok {
		switch v := raw.(type) {
		case map[string]any:
			if len(v) == 0 {
				return ""
			}
			if len(v) == 1 {
				return "1 entry"
			}
			return strconv.Itoa(len(v)) + " entries"
		case []any:
			if len(v) == 0 {
				return ""
			}
			if len(v) == 1 {
				return "1 item"
			}
			return strconv.Itoa(len(v)) + " items"
		}
	}
	return grid.OneLine(domain.InLine(rec, prop, s.Text(rec, prop)))
}

// cellRawText returns the raw stored string value for prop on rec.
func cellRawText(rec domain.Record, prop string) string {
	switch prop {
	case "id":
		return rec.ID
	case "kind":
		return rec.Kind
	}
	if raw, ok := rec.Prop(prop); ok {
		return domain.FormatValue(raw)
	}
	return ""
}

// columnWidths calculates the display width (including 1-cell trailing gutter) for every
// column. When no column is expanded or manually sized and summary columns fit cleanly,
// widths are balanced evenly across bodyW; otherwise columns expand to fit content or
// scroll horizontally cleanly.
func columnWidths(
	cols []string,
	sc domain.NounSchema,
	rows []domain.Record,
	s page.Snapshot,
	bodyW int,
	expanded map[string]bool,
	custom map[string]int,
	allCols bool,
	autoExpand bool,
	focusCol int,
	hasFocus bool,
) []int {
	// Default per-column width heuristic for scrollable or customized tables.
	baseWidth := func(ci int, col string) int {
		if ci == 0 {
			return 24
		}
		if col == "id" {
			return 16
		}
		if ps, ok := sc.PropertySpec(col); ok {
			switch ps.Type {
			case domain.PropBool, domain.PropInt:
				return 11
			case domain.PropEnum, domain.PropColor:
				return 14
			case domain.PropPath, domain.PropFile, domain.PropDir, domain.PropURL, domain.PropText, domain.PropMarkdown, domain.PropQuery, domain.PropCommand:
				return 24
			}
		}
		return grid.PlainWidth
	}

	return grid.Fit{
		Body: bodyW, Even: !allCols,
		AutoExpand: autoExpand, FocusCol: focusCol, HasFocus: hasFocus,
		Plain:  func(ci int) int { return baseWidth(ci, cols[ci]) },
		Chosen: func(ci int) int { return custom[cols[ci]] },
		Wide:   func(ci int) bool { return expanded[cols[ci]] },
		Content: func(ci int) int {
			w := runewidth.StringWidth(strings.ToUpper(cols[ci])) + 3
			for _, rec := range rows[:min(len(rows), 200)] {
				w = max(w, runewidth.StringWidth(cellTextSingleLine(s, rec, cols[ci]))+2)
			}
			return w
		},
	}.Widths(len(cols))
}

// compareRecordsByCol orders two records by col (numeric-aware for ints, case-insensitive
// text otherwise, with empty values sorted after non-empty values when ascending).
func compareRecordsByCol(a, b domain.Record, col string, ps domain.PropertySpec, s page.Snapshot) int {
	va := strings.TrimSpace(s.Text(a, col))
	vb := strings.TrimSpace(s.Text(b, col))
	if va == "" && vb == "" {
		return 0
	}
	if va == "" {
		return 1
	}
	if vb == "" {
		return -1
	}
	if ps.Type == domain.PropInt {
		if na, errA := strconv.ParseInt(va, 10, 64); errA == nil {
			if nb, errB := strconv.ParseInt(vb, 10, 64); errB == nil {
				return cmp.Compare(na, nb)
			}
		}
	}
	if fa, errA := strconv.ParseFloat(va, 64); errA == nil {
		if fb, errB := strconv.ParseFloat(vb, 64); errB == nil {
			return cmp.Compare(fa, fb)
		}
	}
	return cmp.Compare(strings.ToLower(va), strings.ToLower(vb))
}
