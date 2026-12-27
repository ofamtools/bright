package tasks

import (
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/textedit"
)

// board holds the outliner cursor and inline editor shared by the Tasks page and modal.
type board struct {
	taskIdx        int
	editing        bool
	editID         string
	editCreated    bool // true when the active edit began on a newly created blank task
	editBuf        *textedit.Buffer
	editSaved      string // task text as last loaded or saved
	keepTitle      bool   // title is a summary of body, not derived from it
	pendingFocusID string
	pendingAbove   bool
	collapsed      map[string]bool
	pageTask       string // the task that the page stands on, when its rows differ from the modal's
	lent           bool   // the modal has moved the cursor since the page last had it
	scopeHeldFor   string
	scopeHeld      map[string]bool
}

func newBoard() *board {
	return &board{
		editBuf:   textedit.New(""),
		collapsed: map[string]bool{},
		scopeHeld: map[string]bool{},
	}
}

func (b *board) at(n int) int      { return clamp(b.taskIdx, n) }
func (b *board) rawIdx() int       { return b.taskIdx }
func (b *board) selectAt(i, n int) { b.taskIdx = clamp(i, n) }
func (b *board) setRawIdx(i int)   { b.taskIdx = i }
func (b *board) standOn(id string) { b.pageTask = id }

// lend notes that the modal uses the cursor; takeBack says whether it did, and ends that.
func (b *board) lend() { b.lent = true }
func (b *board) takeBack() bool {
	was := b.lent
	b.lent = false
	return was
}

func (b *board) stoodOn() string                       { return b.pageTask }
func (b *board) isEditing() bool                       { return b.editing }
func (b *board) editingID() string                     { return b.editID }
func (b *board) editingTask(id string) bool            { return b.editing && b.editID == id }
func (b *board) editText() string                      { return b.editBuf.String() }
func (b *board) editCaret() (int, int)                 { return b.editBuf.Cursor(), b.editBuf.Len() }
func (b *board) typeRune(r rune)                       { b.editBuf.TypeRune(r) }
func (b *board) insertSpace()                          { b.editBuf.InsertText(" ") }
func (b *board) replaceBeforeCaret(back int, s string) { b.editBuf.ReplaceBeforeCaret(back, s) }
func (b *board) applyReadline(op string)               { b.editBuf.ApplyReadline(op) }
func (b *board) setEditWrap(w int, visualLines bool) {
	b.editBuf.SetWrapMode(textedit.WrapCells)
	b.editBuf.SetWrapWidth(w)
	b.editBuf.SetVisualLines(visualLines)
}
func (b *board) setEditVisualLines(visualLines bool) { b.editBuf.SetVisualLines(visualLines) }
func (b *board) editWrapWidth() int                  { return b.editBuf.WrapWidth() }
func (b *board) emptyEdit() bool                     { return b.editBuf.Len() == 0 }
func (b *board) isEmptyCreated() bool {
	return b.editing && b.editCreated && strings.TrimSpace(b.editBuf.String()) == ""
}

func (b *board) selectByID(tasks []domain.Record, id string) bool {
	for i, tk := range tasks {
		if tk.ID == id {
			b.taskIdx = i
			return true
		}
	}
	return false
}

// openEditor loads the full text of tk, never only its shortened title.
func (b *board) openEditor(tk domain.Record) {
	title, body := tk.StringProp("title"), tk.StringProp("body")
	b.editID = tk.ID
	b.editCreated = false
	b.editSaved = tk.TaskBody()
	b.keepTitle = strings.TrimSpace(title) != "" && strings.TrimSpace(body) != "" && title != domain.CompactTaskTitle(body)
	b.editBuf.Set(b.editSaved)
	b.editing = true
}

func (b *board) startEdit(tk domain.Record, trigger string) []page.Effect {
	b.openEditor(tk)
	if trigger == "i" {
		b.editBuf.SetCursor(0)
	}
	return []page.Effect{page.Mode{Insert: true}}
}

func (b *board) commitEdit() []page.Effect {
	return b.commitEditWithTrim(nil, false)
}

func (b *board) commitEditWithTrim(visible []domain.Record, trimEmptyCreated bool) []page.Effect {
	if !b.editing {
		return nil
	}
	delID := ""
	if trimEmptyCreated && b.editCreated && strings.TrimSpace(b.editBuf.String()) == "" && b.editID != "" {
		delID = b.editID
	}
	effects := []page.Effect{page.Mode{Insert: false}}
	if delID != "" {
		idx := -1
		for i, tk := range visible {
			if tk.ID == delID {
				idx = i
				break
			}
		}
		if idx >= 0 {
			if b.pendingAbove && idx < len(visible)-1 {
				b.taskIdx = idx
			} else if idx > 0 {
				b.taskIdx = idx - 1
			} else {
				b.taskIdx = 0
			}
		} else if b.taskIdx > 0 {
			b.taskIdx--
		}
		b.unholdForScope(delID)
		effects = append(effects, page.Delete{Ref: domain.Ref{Kind: "task", ID: delID}})
	} else {
		effects = append(effects, b.saveText()...)
	}
	b.editing = false
	b.editID = ""
	b.editCreated = false
	return effects
}

// commitSpacer finalizes an empty newly created outliner line as an explicit
// spacer record (spacer=true) so the caller can immediately insert the next row.
func (b *board) commitSpacer() []page.Effect {
	if !b.editing {
		return nil
	}
	id := b.editID
	b.editing = false
	b.editID = ""
	b.editCreated = false
	effects := []page.Effect{page.Mode{Insert: false}}
	if id != "" {
		effects = append(effects, page.Patch{
			Ref:   domain.Ref{Kind: "task", ID: id},
			Props: map[string]any{"spacer": true},
		})
	}
	return effects
}

func (b *board) holdForScope(scopeID, taskID string) {
	if scopeID == "" || taskID == "" {
		return
	}
	if b.scopeHeldFor != scopeID {
		b.scopeHeldFor = scopeID
		clear(b.scopeHeld)
	}
	if b.scopeHeld == nil {
		b.scopeHeld = map[string]bool{}
	}
	b.scopeHeld[taskID] = true
}

func (b *board) unholdForScope(taskID string) {
	if taskID != "" && b.scopeHeld != nil {
		delete(b.scopeHeld, taskID)
	}
}

func (b *board) scopeHeldSet(scopeID string) map[string]bool {
	if scopeID == "" || b.scopeHeldFor != scopeID || len(b.scopeHeld) == 0 {
		return nil
	}
	return b.scopeHeld
}

// saveText patches the edited task, or does nothing when its text did not change.
func (b *board) saveText() []page.Effect {
	text := b.editBuf.String()
	if b.editID == "" || text == b.editSaved {
		return nil
	}
	b.editSaved = text
	isBlank := strings.TrimSpace(text) == ""
	b.keepTitle = b.keepTitle && !isBlank
	var patch map[string]any
	switch {
	case isBlank:
		patch = map[string]any{"title": "", "body": "", "spacer": true}
	case b.keepTitle:
		patch = map[string]any{"body": text, "spacer": false}
	case domain.IsLongTaskTitle(text):
		patch = map[string]any{"title": domain.CompactTaskTitle(text), "body": text, "spacer": false}
	default:
		patch = map[string]any{"title": text, "body": "", "spacer": false}
	}
	return []page.Effect{page.Patch{Ref: domain.Ref{Kind: "task", ID: b.editID}, Props: patch}}
}

func (b *board) setPendingFocus(id string) { b.pendingFocusID = id }
func (b *board) pendingFocus() string      { return b.pendingFocusID }

func (b *board) isCollapsed(id string) bool { return b.collapsed[id] }

func (b *board) setCollapsed(id string, on bool) {
	if on {
		b.collapsed[id] = true
		return
	}
	delete(b.collapsed, id)
}

func (b *board) toggleCollapsed(id string) bool {
	next := !b.collapsed[id]
	b.setCollapsed(id, next)
	return next
}

func (b *board) expandIDs(ids []string) {
	for _, id := range ids {
		delete(b.collapsed, id)
	}
}

func (b *board) collapseAll(ids []string) int {
	changed := 0
	for _, id := range ids {
		if !b.collapsed[id] {
			b.collapsed[id] = true
			changed++
		}
	}
	return changed
}

func (b *board) expandAll() int {
	n := len(b.collapsed)
	clear(b.collapsed)
	return n
}

func (b *board) applyPendingFocus(tasks []domain.Record) {
	if b.pendingFocusID == "" {
		return
	}
	b.selectByID(tasks, b.pendingFocusID)
	b.pendingFocusID = ""
}

func (b *board) setPendingAbove(above bool) { b.pendingAbove = above }

func (b *board) beginCreated(tasks []domain.Record, id string) []page.Effect {
	b.openEditor(domain.Record{Kind: "task", ID: id})
	b.editCreated = true
	b.selectCreated(tasks, id)
	return []page.Effect{page.Mode{Insert: true}}
}

func (b *board) startCreated(rec domain.Record) {
	b.openEditor(rec)
	b.editCreated = true
}

func (b *board) selectCreated(tasks []domain.Record, id string) {
	if !b.selectByID(tasks, id) {
		if len(tasks) == 0 {
			b.taskIdx = 0
		} else if b.pendingAbove {
			b.taskIdx = clamp(b.taskIdx, len(tasks))
		} else {
			b.taskIdx = clamp(b.taskIdx, len(tasks)) + 1
		}
	}
}

func (b *board) mergeBlank(visible []domain.Record) []page.Effect {
	if b.editBuf.Len() != 0 {
		return nil
	}
	idx := clamp(b.taskIdx, len(visible))
	if idx <= 0 {
		return nil
	}
	delID := b.editID
	prev := visible[idx-1]
	b.taskIdx = idx - 1
	b.openEditor(prev)
	var effects []page.Effect
	if delID != "" {
		effects = append(effects, page.Delete{Ref: domain.Ref{Kind: "task", ID: delID}})
	}
	return append(effects, page.Mode{Insert: true})
}
