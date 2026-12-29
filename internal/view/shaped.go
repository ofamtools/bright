package view

import (
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// Shaped binds a record with the view that its noun names for a shape, or with fallback
// when the noun names none. A place that shows a record in its own shape (a card, a line)
// calls it, so that what the place says is the view's to decide.
func Shaped(src Source, rec domain.Record, shape, fallback string, facts domain.Facts) Bound {
	return For(src, rec, shape, ShapedID(src, rec.Kind, shape, fallback), facts)
}

// ShapedID is the ID of the view that Shaped binds the records of a noun with.
func ShapedID(src Source, kind, shape, fallback string) string {
	id := Choose(src, kind, shape, "")
	if id == Generic && shape != "show" {
		return fallback
	}
	return id
}

// Tail is the facts of a place that offers @tail: the last lines on the screen of the
// record's pane.
func Tail(place string, lines []string) domain.Facts {
	facts := domain.Facts{Page: place}
	if len(lines) > 0 {
		text := ""
		for i, l := range lines {
			if i > 0 {
				text += "\n"
			}
			text += l
		}
		facts.Extra = map[string]string{"@tail": text}
	}
	return facts
}

// Said is the lines as plain texts.
func Said(lines []Line) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = l.Text()
	}
	return out
}

const titleView = "turn.title"

// ReportTitleView is the ID of the view that ReportTitle draws with, "" for a report about
// no turn.
func ReportTitleView(src Source, turn domain.Record, about bool) string {
	if !about {
		return ""
	}
	return ShapedID(src, turn.Kind, "title", titleView)
}

// ReportTitle is the title of a report's row: what the view of the newest turn it is about
// says in one line (turn.title), or the report's own title when it is about no turn.
func ReportTitle(src Source, report, turn domain.Record, about bool, place string, tail []string) string {
	if !about {
		return report.Title()
	}
	said := Said(Shaped(src, turn, "title", titleView, Tail(place, tail)).Lines(1 << 12))
	if line := strings.Join(strings.Fields(strings.Join(said, " ")), " "); line != "" {
		return line
	}
	return report.Title()
}
