package data

import (
	"cmp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"

	"github.com/mattn/go-runewidth"
)

const (
	minColWidth    = 10
	minManualWidth = 8
	widthStep      = 8
	defaultWideCol = 18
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
	if rec.Kind == "setting" && prop == "value" {
		if vt := strings.TrimSpace(rec.StringProp("valueType")); vt != "" {
			ps.Type = domain.PropertyType(vt)
		}
		if tk := strings.TrimSpace(rec.StringProp("targetKind")); tk != "" {
			ps.TargetKind = tk
		}
		if opts := stringSliceProp(rec.Props["options"]); len(opts) > 0 {
			ps.Options = opts
		}
		ok = true
	}
	return ps, ok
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

// stringSliceProp extracts a []string from a record property stored as []string or []any.
func stringSliceProp(v any) []string {
	switch t := v.(type) {
	case []string:
		return slices.Clone(t)
	case []any:
		out := make([]string, 0, len(t))
		for _, item := range t {
			if s := strings.TrimSpace(domain.FormatValue(item)); s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// cellTextSingleLine returns a single-line representation of rec's prop value for grid cells
// and the bottom peek bar, preserving visibility of line breaks with "↵".
func cellTextSingleLine(s page.Snapshot, rec domain.Record, prop string) string {
	val := s.Text(rec, prop)
	val = strings.ReplaceAll(val, "\r\n", "\n")
	val = strings.ReplaceAll(val, "\r", "\n")
	val = strings.ReplaceAll(val, "\n", " ↵ ")
	val = strings.ReplaceAll(val, "\t", " ")
	return val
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
) []int {
	if len(cols) == 0 {
		return nil
	}
	if bodyW < minManualWidth {
		bodyW = minManualWidth
	}

	hasOverrides := false
	for _, col := range cols {
		if expanded[col] || custom[col] > 0 {
			hasOverrides = true
			break
		}
	}

	widths := make([]int, len(cols))

	// Balanced summary fit when no column is expanded/custom-resized and all summary cols fit.
	if !hasOverrides && !allCols && len(cols)*minManualWidth <= bodyW {
		even := bodyW / len(cols)
		if even >= minColWidth || (len(cols) <= 6 && even >= minManualWidth) {
			for i := range widths {
				widths[i] = even
			}
			return widths
		}
	}

	// Default per-column width heuristic for scrollable or customized tables.
	baseWidth := func(ci int, col string) int {
		if !allCols && len(cols) > 0 {
			if even := bodyW / len(cols); even >= minColWidth {
				return even
			}
		}
		if ci == 0 {
			return min(bodyW, 24)
		}
		if col == "id" {
			return min(bodyW, 16)
		}
		if ps, ok := sc.PropertySpec(col); ok {
			switch ps.Type {
			case domain.PropBool, domain.PropInt:
				return min(bodyW, 11)
			case domain.PropEnum, domain.PropColor:
				return min(bodyW, 14)
			case domain.PropPath, domain.PropURL, domain.PropText:
				return min(bodyW, 24)
			}
		}
		return min(bodyW, defaultWideCol)
	}

	for ci, col := range cols {
		w := baseWidth(ci, col)
		if customW := custom[col]; customW > 0 {
			w = clampInt(customW, minManualWidth, bodyW)
		}
		if expanded[col] {
			contentW := runewidth.StringWidth(strings.ToUpper(col)) + 3
			limit := min(len(rows), 200)
			for ri := 0; ri < limit; ri++ {
				if cw := runewidth.StringWidth(cellTextSingleLine(s, rows[ri], col)) + 2; cw > contentW {
					contentW = cw
				}
			}
			minExpanded := min(bodyW, max(w+14, 28))
			w = clampInt(max(contentW, minExpanded), minColWidth, bodyW)
		}
		widths[ci] = clampInt(w, minManualWidth, bodyW)
	}
	return widths
}

// settleColOffset computes the leftmost visible column index so that colIdx fits fully
// inside bodyW without leaving unnecessary blank space on the right.
func settleColOffset(widths []int, bodyW, colIdx, curOffset int) int {
	n := len(widths)
	if n == 0 {
		return 0
	}
	colIdx = clampInt(colIdx, 0, n-1)
	off := clampInt(curOffset, 0, colIdx)

	// Scroll right until colIdx fits in bodyW.
	for off < colIdx {
		used := 0
		for i := off; i <= colIdx; i++ {
			used += widths[i]
		}
		if used <= bodyW {
			break
		}
		off++
	}

	// Pull left if earlier columns now fit alongside everything to the right.
	for off > 0 {
		used := 0
		for i := off - 1; i < n; i++ {
			used += widths[i]
		}
		if used > bodyW {
			break
		}
		off--
	}
	return off
}

// visibleColumns slices columns starting at start that fit within bodyW. Always includes
// at least the starting column (clamped to bodyW). A trailing column that partially fits
// with at least minManualWidth cells is still drawn clipped so narrow viewports stay dense.
func visibleColumns(widths []int, bodyW, start int) (visCols []int, visWidths []int, hasLeft, hasRight bool) {
	n := len(widths)
	if n == 0 || bodyW <= 0 {
		return nil, nil, false, false
	}
	start = clampInt(start, 0, n-1)
	hasLeft = start > 0
	used := 0
	for i := start; i < n; i++ {
		w := widths[i]
		if len(visCols) == 0 {
			dw := min(w, bodyW)
			visCols = append(visCols, i)
			visWidths = append(visWidths, dw)
			used += dw
			continue
		}
		rem := bodyW - used
		if w <= rem {
			visCols = append(visCols, i)
			visWidths = append(visWidths, w)
			used += w
			continue
		}
		if rem >= minManualWidth {
			visCols = append(visCols, i)
			visWidths = append(visWidths, rem)
			hasRight = true
		} else {
			hasRight = true
		}
		return visCols, visWidths, hasLeft, hasRight
	}
	last := visCols[len(visCols)-1]
	hasRight = last < n-1
	return visCols, visWidths, hasLeft, hasRight
}

// wrapCellLines splits text into at most maxLines display lines each fitting within maxW cells.
func wrapCellLines(text string, maxW, maxLines int) []string {
	if maxW <= 0 || maxLines <= 0 {
		return nil
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	if text == "" {
		return []string{"(empty)"}
	}
	rawLines := strings.Split(text, "\n")
	var out []string
	for _, raw := range rawLines {
		raw = strings.ReplaceAll(raw, "\t", "  ")
		if raw == "" {
			out = append(out, "")
			if len(out) >= maxLines {
				break
			}
			continue
		}
		rem := raw
		for rem != "" && len(out) < maxLines {
			if runewidth.StringWidth(rem) <= maxW {
				out = append(out, rem)
				rem = ""
				break
			}
			chunk := takeDisplayWidth(rem, maxW)
			if chunk == "" {
				break
			}
			out = append(out, chunk)
			rem = rem[len(chunk):]
		}
		if len(out) >= maxLines {
			if rem != "" || len(rawLines) > 1 {
				last := out[maxLines-1]
				if maxW > 1 {
					out[maxLines-1] = runewidth.Truncate(last, maxW-1, "") + "…"
				}
			}
			break
		}
	}
	return out
}

func takeDisplayWidth(s string, maxW int) string {
	w := 0
	for idx, r := range s {
		rw := runewidth.RuneWidth(r)
		if rw < 0 {
			rw = 0
		}
		if w+rw > maxW {
			if idx == 0 {
				// Always consume at least one rune to guarantee progress.
				return string(r)
			}
			return s[:idx]
		}
		w += rw
	}
	return s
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

func clampInt(v, lo, hi int) int {
	if hi < lo {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
