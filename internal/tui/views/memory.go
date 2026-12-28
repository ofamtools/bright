package views

// memory is where the nodes of a tree stand. A tree is made for each picture, so its memory is used again
// once Reuse says that the tree is not needed any more. Without that, each tree has memory of its own.
type memory struct {
	made  []ViewNode // nodes that have a parent, with those of one parent side by side
	stack []ViewNode // nodes that still wait for their parent
	runs  []TextRun
	texts []TextRuns
	known []answer
}

func (m *memory) free() {
	m.made, m.stack, m.runs, m.texts, m.known = m.made[:0], m.stack[:0], m.runs[:0], m.texts[:0], m.known[:0]
}

// room is a place for n more behind all. What stood there before stays where it is.
func room[T any](all []T, n int) []T {
	if len(all)+n <= cap(all) {
		return all
	}
	return make([]T, 0, max(2*cap(all), n, 64))
}

func (m *memory) waiting() int    { return len(m.stack) }
func (m *memory) push(n ViewNode) { m.stack = append(m.stack, n) }

// children takes the nodes that wait since first off the stack.
func (m *memory) children(first int) []ViewNode {
	n := len(m.stack) - first
	if n == 0 {
		return nil
	}
	m.made = append(room(m.made, n), m.stack[first:]...)
	m.stack = m.stack[:first]
	end := len(m.made)
	return m.made[end-n : end : end]
}

func (m *memory) blank(n int) []answer {
	m.known = room(m.known, n)
	from := len(m.known)
	m.known = m.known[:from+n]
	clear(m.known[from:])
	return m.known[from : from+n : from+n]
}

func (m *memory) text(all ...TextRun) *TextRuns {
	m.runs = append(room(m.runs, len(all)), all...)
	end := len(m.runs)
	m.texts = append(room(m.texts, 1), TextRuns{m.runs[end-len(all) : end : end]})
	return &m.texts[len(m.texts)-1]
}
