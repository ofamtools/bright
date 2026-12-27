package modal

// shown is how many lines the view has now.
func (e *Editor) shown() int { return max(1, min(e.height, e.doc.count()-e.top)) }

// Top is the first line of the view.
func (e *Editor) Top() int { return e.top }

// Settle brings the cursor into a view of height rows and returns its first line. Margin is how
// many rows to keep above and below the cursor. Rows says how many rows a line takes, for a
// host that wraps long lines; nil is one each.
func (e *Editor) Settle(height, margin int, rows func(line int) int) int {
	if rows == nil {
		rows = func(int) int { return 1 }
	}
	e.height = max(1, height)
	margin = max(0, min(margin, (e.height-1)/2))
	line := e.cursor.Line
	e.top = max(0, min(e.top, e.doc.count()-1, max(0, line-margin)))
	below := min(line+margin, e.doc.count()-1)
	for used, i := 0, below; i >= e.top; i-- {
		used += max(1, rows(i))
		if used > e.height && i < line {
			e.top = i + 1
			break
		}
		if used > e.height { // the margin does not fit, the line of the cursor has to
			used = max(1, rows(line))
			i = line
		}
	}
	return e.top
}

// Scroll moves the view, and the cursor only if it would be left behind.
func (e *Editor) Scroll(lines int) {
	e.top = max(0, min(e.top+lines, max(0, e.doc.count()-e.height)))
	if line := max(e.top, min(e.cursor.Line, e.top+e.height-1)); line != e.cursor.Line {
		e.Go(Pos{line, min(e.aim, e.doc.size(min(line, e.doc.count()-1)))})
	}
}
