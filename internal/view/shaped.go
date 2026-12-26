package view

import "bright/internal/domain"

// Shaped binds a record with the view that its noun names for a shape, or with fallback
// when the noun names none. A place that shows a record in its own shape (a card, a line)
// calls it, so that what the place says is the view's to decide.
func Shaped(src Source, rec domain.Record, shape, fallback string, facts domain.Facts) Bound {
	id := Choose(src, rec.Kind, shape, "")
	if id == Generic && shape != "show" {
		id = fallback
	}
	return For(src, rec, shape, id, facts)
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
