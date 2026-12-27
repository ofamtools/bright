package domain

import (
	"cmp"
	"fmt"
	"strings"
	"time"
)

const (
	// RecordTimePropSetting holds the datetime property overlaid on the right edge of
	// rendered record containers (empty means off).
	RecordTimePropSetting = "ui.record_time_prop"
	// RecordTimeFormatSetting selects "relative" or "absolute" (local timezone) formatting.
	RecordTimeFormatSetting = "ui.record_time_format"

	RecordTimeFormatRelative = "relative"
	RecordTimeFormatAbsolute = "absolute"
)

// StandardRecordTimeProps returns the built-in timestamp properties present on every record.
func StandardRecordTimeProps() []PropertySpec {
	return []PropertySpec{
		{Name: "updatedAt", Label: "Updated At", Type: PropDateTime, Description: "When the record was last changed"},
		{Name: "createdAt", Label: "Created At", Type: PropDateTime, Description: "When the record was created"},
	}
}

// RecordDateTimeProps lists the standard timestamps (updatedAt, createdAt) followed by
// every PropDateTime property declared on schema, without duplicates.
func RecordDateTimeProps(schema NounSchema, hasSchema bool) []PropertySpec {
	out := StandardRecordTimeProps()
	seen := map[string]bool{"updatedAt": true, "createdAt": true}
	if !hasSchema {
		return out
	}
	for _, ps := range schema.Properties {
		if ps.Type != PropDateTime || ps.Name == "" || seen[ps.Name] {
			continue
		}
		seen[ps.Name] = true
		out = append(out, ps)
	}
	return out
}

// RecordTimePropLabel returns a human label for a datetime property name.
func RecordTimePropLabel(prop string, schemas []NounSchema) string {
	switch prop {
	case "updatedAt":
		return "Updated"
	case "createdAt":
		return "Created"
	}
	for _, sc := range schemas {
		if ps, ok := sc.PropertySpec(prop); ok {
			return cmp.Or(ps.Label, HumanName(ps.Name), prop)
		}
	}
	return cmp.Or(HumanName(prop), prop)
}

// RecordDateTime extracts the timestamp for prop from rec.
func RecordDateTime(rec Record, prop string) (time.Time, bool) {
	switch prop {
	case "":
		return time.Time{}, false
	case "createdAt":
		if !rec.CreatedAt.IsZero() {
			return rec.CreatedAt, true
		}
	case "updatedAt":
		if !rec.UpdatedAt.IsZero() {
			return rec.UpdatedAt, true
		}
	}
	raw, ok := rec.Props[prop]
	if !ok || raw == nil {
		return time.Time{}, false
	}
	return parseDateTimeValue(raw)
}

func parseDateTimeValue(raw any) (time.Time, bool) {
	switch v := raw.(type) {
	case time.Time:
		if v.IsZero() {
			return time.Time{}, false
		}
		return v, true
	case *time.Time:
		if v == nil || v.IsZero() {
			return time.Time{}, false
		}
		return *v, true
	}
	s := strings.TrimSpace(FormatValue(raw))
	if s == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05",
		"2006-01-02",
	} {
		if ts, err := time.Parse(layout, s); err == nil && !ts.IsZero() {
			return ts, true
		}
	}
	return time.Time{}, false
}

// FormatRecordTime formats at for the right-edge record time overlay using either
// relative age or absolute time in the local timezone. When maxWidth > 0, longer
// absolute formats gracefully shorten to fit.
func FormatRecordTime(at, now time.Time, format string, maxWidth int) string {
	if at.IsZero() {
		return ""
	}
	if format == RecordTimeFormatAbsolute {
		return formatAbsoluteLocalTime(at.Local(), now.Local(), maxWidth)
	}
	return formatRelativeTime(at, now)
}

func formatRelativeTime(at, now time.Time) string {
	diff := now.Sub(at)
	future := diff < 0
	if future {
		diff = -diff
	}
	if diff < 45*time.Second {
		return "now"
	}
	var unit string
	switch {
	case diff < time.Hour:
		unit = fmt.Sprintf("%dm", max(1, int(diff.Round(time.Minute)/time.Minute)))
	case diff < 24*time.Hour:
		unit = fmt.Sprintf("%dh", max(1, int(diff.Round(time.Hour)/time.Hour)))
	case diff < 30*24*time.Hour:
		unit = fmt.Sprintf("%dd", max(1, int(diff/(24*time.Hour))))
	case diff < 365*24*time.Hour:
		unit = fmt.Sprintf("%dmo", max(1, int(diff/(30*24*time.Hour))))
	default:
		unit = fmt.Sprintf("%dy", max(1, int(diff/(365*24*time.Hour))))
	}
	if future {
		return "in " + unit
	}
	return unit + " ago"
}

func formatAbsoluteLocalTime(at, now time.Time, maxWidth int) string {
	var candidates []string
	y1, m1, d1 := at.Date()
	y2, m2, d2 := now.Date()
	switch {
	case y1 == y2 && m1 == m2 && d1 == d2:
		candidates = []string{at.Format("15:04 MST"), at.Format("15:04")}
	case y1 == y2:
		candidates = []string{at.Format("Jan 2 15:04 MST"), at.Format("Jan 2 15:04"), at.Format("Jan 2")}
	default:
		candidates = []string{at.Format("2006-01-02 15:04 MST"), at.Format("2006-01-02 15:04"), at.Format("2006-01-02")}
	}
	if maxWidth <= 0 {
		return candidates[0]
	}
	for _, c := range candidates {
		if len(c) <= maxWidth {
			return c
		}
	}
	return candidates[len(candidates)-1]
}
