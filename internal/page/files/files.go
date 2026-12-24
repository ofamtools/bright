package files

import (
	"fmt"
	"path/filepath"
	"strings"

	"bright/internal/page"
	"bright/internal/page/list"
	"bright/internal/page/searchbox"
)

// Page hosts five switchable TUI file picker prototypes backed by one shared
// pickerState so directory, focus, marks, filter, sort, and scroll carry over.
type Page struct {
	st        *pickerState
	protoIdx  int
	cursor    list.List
	search    *searchbox.Box
	gridCols  int
	viewportH int
	lastH     int
}

// Spec registers the Files prototype lab page with the app shell.
func Spec() page.Spec {
	return page.Spec{
		New: func() page.Page {
			return &Page{
				st:        newPickerState(),
				search:    searchbox.New(),
				gridCols:  3,
				viewportH: 20,
			}
		},
		Keys: keys(),
	}
}

func keys() []page.Key {
	var out []page.Key
	add := func(names, cmd string) {
		for _, n := range strings.Fields(names) {
			out = append(out, page.Key{Name: n, Mode: "normal", Intent: page.Command{Name: cmd}})
		}
	}
	// Prototype cycling & direct jump (carries all state over)
	add("tab v", "proto_next")
	add("shift+tab V", "proto_prev")
	add("1", "proto_1")
	add("2", "proto_2")
	add("3", "proto_3")
	add("4", "proto_4")
	add("5", "proto_5")

	// Navigation & selection
	add("enter", "enter")
	add("backspace", "up")
	add("space", "mark")
	add("c", "clear_marks")
	add(".", "toggle_hidden")
	add("s", "cycle_sort")
	add("R", "toggle_recursive")
	add("~", "go_home")
	add("-", "go_prev")
	add("J", "preview_down")
	add("K", "preview_up")
	add("y", "yank")
	add("esc", "escape")
	return out
}

// SetDir lets tests or callers point the picker at a specific directory.
func (p *Page) SetDir(dir string) {
	p.st.setDir(dir, "")
	p.syncCursor()
}

// PrototypeID returns the active prototype identifier.
func (p *Page) PrototypeID() string { return prototypes[p.protoIdx].id }

// Dir returns the active directory path.
func (p *Page) Dir() string { return p.st.currentDir() }

// FocusedPath returns the currently focused file or directory path.
func (p *Page) FocusedPath() string { return p.st.focused() }

// MarkedPaths returns all multi-selected paths in sorted order.
func (p *Page) MarkedPaths() []string { return p.st.markedPaths() }

func (p *Page) Facts(_ page.Snapshot) page.Facts {
	items := p.items()
	at := p.st.focusedIndex(items)
	cols := 1
	rowH := 1
	chrome := 7
	var vt, vb int
	if p.protoIdx == protoGrid {
		cols = max(1, p.gridCols)
		rowH = 4
		chrome = 11
		if len(items) > 0 {
			totalRows := (len(items) + cols - 1) / cols
			topRow, botRow := p.cursor.ViewRange(totalRows)
			vt = min(len(items)-1, topRow*cols)
			vb = min(len(items)-1, (botRow+1)*cols-1)
		}
	} else {
		vt, vb = p.cursor.ViewRange(len(items))
	}
	meta := prototypes[p.protoIdx]
	return page.Facts{
		Cursor: page.Cursor{
			At:          at,
			Size:        len(items),
			Chrome:      chrome,
			RowHeight:   rowH,
			Columns:     cols,
			ViewTop:     vt,
			ViewBottom:  vb,
			HasViewport: true,
			InHistory:   true,
		},
		Badge:  page.Badge{Text: fmt.Sprintf("▤ Files · %s %s", meta.num, meta.name), Color: "cyan"},
		Search: p.search.Facts(),
		Extra: map[string]string{
			"prototype": meta.id,
		},
	}
}

func (p *Page) Do(in page.Intent, _ page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Settle:
		p.settle(in.W, in.H)
	case page.Select:
		items := p.items()
		p.st.focusIndex(in.Index, items)
		p.syncCursor()
	case page.JumpRoot:
		if p.protoIdx == protoTree {
			items := p.items()
			if len(items) > 0 {
				cur := p.st.focusedIndex(items)
				next := list.JumpRootIndex(cur, len(items), in.Delta, func(i int) bool {
					return items[i].depth == 0
				})
				p.st.focusIndex(next, items)
				p.syncCursor()
			}
		}
	case page.Column:
		return p.handleColumn(in.Step)
	case page.Search:
		if p.search.Do(in) {
			p.st.syncSelectionForProto(p.protoIdx, p.search.Text())
			p.syncCursor()
		} else if in.Op == "clear" {
			p.st.syncSelectionForProto(p.protoIdx, "")
			p.syncCursor()
		}
	case page.Command:
		return p.command(in.Name)
	}
	return nil
}

func (p *Page) settle(w, h int) {
	p.lastH = h
	p.viewportH = max(4, h-7)
	if w >= 120 {
		p.gridCols = 4
	} else if w >= 88 {
		p.gridCols = 3
	} else if w >= 56 {
		p.gridCols = 2
	} else {
		p.gridCols = 1
	}
	p.st.syncSelectionForProto(p.protoIdx, p.search.Text())
	p.settleCursor(h)
}

func (p *Page) settleCursor(h int) {
	if h <= 0 {
		return
	}
	items := p.items()
	idx := p.st.focusedIndex(items)
	bodyH := max(1, h-3)
	if p.protoIdx == protoGrid {
		cols := max(1, p.gridCols)
		row := idx / cols
		totalRows := (len(items) + cols - 1) / cols
		p.cursor.Select(row, totalRows)
		p.cursor.Settle(totalRows, gridVisibleRows(bodyH))
		return
	}
	p.cursor.Select(idx, len(items))
	p.cursor.Settle(len(items), p.listHeight(bodyH))
}

func (p *Page) listHeight(bodyH int) int {
	switch p.protoIdx {
	case protoTelescope:
		promptH := 3
		if bodyH < 10 {
			promptH = 1
		}
		return max(1, max(1, bodyH-promptH)-2)
	case protoCommander:
		return max(1, bodyH-3)
	default:
		return max(1, bodyH-2)
	}
}

func gridVisibleRows(bodyH int) int {
	stripH := min(7, max(4, bodyH/3))
	gridH := max(4, bodyH-stripH)
	return max(1, gridH/4)
}

func (p *Page) listStart(idx, total, height int) int {
	if total <= height || height <= 0 {
		return 0
	}
	top := p.cursor.Top()
	if idx < top {
		top = idx
	} else if idx >= top+height {
		top = idx - height + 1
	}
	return max(0, min(top, total-height))
}

func (p *Page) items() []entry {
	return p.st.visibleItems(p.protoIdx, p.search.Text())
}

func (p *Page) syncCursor() {
	items := p.items()
	idx := p.st.focusedIndex(items)
	if p.protoIdx == protoGrid {
		cols := max(1, p.gridCols)
		totalRows := (len(items) + cols - 1) / cols
		p.cursor.Select(idx/cols, totalRows)
		return
	}
	p.cursor.Select(idx, len(items))
}

func (p *Page) switchProto(nextIdx int) []page.Effect {
	n := len(prototypes)
	nextIdx = ((nextIdx % n) + n) % n
	p.protoIdx = nextIdx
	p.st.syncSelectionForProto(p.protoIdx, p.search.Text())
	p.cursor.Reset()
	p.syncCursor()
	p.settleCursor(p.lastH)
	m := prototypes[p.protoIdx]
	return []page.Effect{page.Status{
		Text: fmt.Sprintf("File Picker [%s/%d] %s — %s · %s (%d marked)",
			m.num, n, m.name, shortPath(p.st.currentDir(), p.st.home()), filepath.Base(p.st.focused()), p.st.markedCount()),
	}}
}

func (p *Page) handleColumn(step int) []page.Effect {
	items := p.items()
	if p.protoIdx == protoGrid {
		idx := p.st.focusedIndex(items) + step
		p.st.focusIndex(idx, items)
		p.syncCursor()
		return nil
	}
	if step < 0 {
		return p.goLeft()
	}
	return p.goRight()
}

func (p *Page) goLeft() []page.Effect {
	items := p.items()
	if p.protoIdx == protoTree {
		if cur, ok := p.st.focusedEntry(items); ok && p.st.collapseTree(cur.path) {
			p.syncCursor()
			return nil
		}
	}
	if p.st.goUp() {
		p.syncCursor()
		return []page.Effect{page.Status{Text: "Dir -> " + shortPath(p.st.currentDir(), p.st.home())}}
	}
	return nil
}

func (p *Page) goRight() []page.Effect {
	items := p.items()
	cur, ok := p.st.focusedEntry(items)
	if !ok {
		return nil
	}
	if cur.isDir {
		if p.protoIdx == protoTree {
			if !p.st.isExpanded(cur.path) {
				p.st.toggleExpand(cur.path)
				p.syncCursor()
				return nil
			}
		}
		p.st.setDir(cur.path, "")
		p.syncCursor()
		return []page.Effect{page.Status{Text: "Dir -> " + shortPath(p.st.currentDir(), p.st.home())}}
	}
	return p.pickCurrent(cur)
}

func (p *Page) pickCurrent(cur entry) []page.Effect {
	p.st.markPicked(cur.path)
	if n := p.st.markedCount(); n > 0 {
		return []page.Effect{page.Status{
			Text: fmt.Sprintf("Picked %d marked path(s) · active: %s", n, shortPath(cur.path, p.st.home())),
		}}
	}
	return []page.Effect{page.Status{
		Text: fmt.Sprintf("Picked %s (%s)", shortPath(cur.path, p.st.home()), formatSize(cur)),
	}}
}

func (p *Page) command(name string) []page.Effect {
	switch name {
	case "proto_next":
		return p.switchProto(p.protoIdx + 1)
	case "proto_prev":
		return p.switchProto(p.protoIdx - 1)
	case "proto_1":
		return p.switchProto(protoMiller)
	case "proto_2":
		return p.switchProto(protoTelescope)
	case "proto_3":
		return p.switchProto(protoTree)
	case "proto_4":
		return p.switchProto(protoCommander)
	case "proto_5":
		return p.switchProto(protoGrid)
	case "enter":
		return p.goRight()
	case "up":
		return p.goLeft()
	case "mark":
		items := p.items()
		cur, ok := p.st.focusedEntry(items)
		if !ok {
			return nil
		}
		added := p.st.toggleMark(cur.path)
		idx := p.st.focusedIndex(items)
		if idx+1 < len(items) {
			p.st.focusIndex(idx+1, items)
			p.syncCursor()
		}
		verb := "Unmarked"
		if added {
			verb = "Marked"
		}
		return []page.Effect{page.Status{
			Text: fmt.Sprintf("%s %s (%d marked)", verb, cur.name, p.st.markedCount()),
		}}
	case "clear_marks":
		n := p.st.clearMarks()
		return []page.Effect{page.Status{Text: fmt.Sprintf("Cleared %d mark(s)", n)}}
	case "toggle_hidden":
		p.st.toggleHidden(p.protoIdx, p.search.Text())
		p.syncCursor()
		return []page.Effect{page.Status{Text: fmt.Sprintf("Hidden files = %v", p.st.showingHidden())}}
	case "cycle_sort":
		p.st.cycleSort(p.protoIdx, p.search.Text())
		p.syncCursor()
		return []page.Effect{page.Status{Text: "Sort = " + p.st.sortOrder().label()}}
	case "toggle_recursive":
		p.st.toggleRecursive(p.protoIdx, p.search.Text())
		p.syncCursor()
		return []page.Effect{page.Status{Text: fmt.Sprintf("Recursive index = %v", p.st.isRecursive())}}
	case "go_home":
		if p.st.goHome() {
			p.syncCursor()
			return []page.Effect{page.Status{Text: "Dir -> " + shortPath(p.st.currentDir(), p.st.home())}}
		}
	case "go_prev":
		if p.st.goPrevDir() {
			p.syncCursor()
			return []page.Effect{page.Status{Text: "Dir -> " + shortPath(p.st.currentDir(), p.st.home())}}
		}
	case "preview_down":
		p.st.scrollPreview(5)
	case "preview_up":
		p.st.scrollPreview(-5)
	case "yank":
		if n := p.st.markedCount(); n > 0 {
			return []page.Effect{page.Status{
				Text: fmt.Sprintf("Selection (%d): %s", n, strings.Join(p.st.markedPaths(), "  ")),
			}}
		}
		if fp := p.st.focused(); fp != "" {
			return []page.Effect{page.Status{Text: "Path: " + fp}}
		}
	case "escape":
		if p.search.Text() != "" {
			p.search.Do(page.Search{Op: "clear"})
			p.st.syncSelectionForProto(p.protoIdx, "")
			p.syncCursor()
			return []page.Effect{page.Status{Text: "Cleared filter"}}
		}
		return []page.Effect{page.Back{}}
	}
	return nil
}
