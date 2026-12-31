package tasks

import (
	"cmp"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// board holds the outliner cursor and inline editor shared by the Tasks page and modal.
type board struct {
	changed        uint64
	taskIdx        int
	editing        bool
	editKind       string
	editID         string
	editCreated    bool // true when the active edit began on a newly created blank task
	editBuf        *inlineText
	editSaved      string // task text as last loaded or saved
	keepTitle      bool   // title is a summary of body, not derived from it
	pendingFocusID string
	pendingAbove   bool
	collapsed      map[string]bool
	expanded       map[string]bool
	pageTask       string // the task that the page stands on, when its rows differ from the modal's
	lent           bool   // the modal has moved the cursor since the page last had it
	scopeHeldFor   string
	scopeHeld      map[string]bool
}

func newBoard() *board {
	return &board{
		editBuf:   newInlineText(),
		collapsed: map[string]bool{},
		expanded:  map[string]bool{},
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
func (b *board) editRefKind() string                   { return cmp.Or(b.editKind, "task") }
func (b *board) editingTask(id string) bool            { return b.editing && b.editID == id }
func (b *board) editText() string                      { return b.editBuf.text() }
func (b *board) editCaret() (int, int)                 { return b.editBuf.caret(), b.editBuf.size() }
func (b *board) typeRune(r rune)                       { b.editBuf.typeRune(r) }
func (b *board) insertSpace()                          { b.editBuf.replace(0, " ") }
func (b *board) replaceBeforeCaret(back int, s string) { b.editBuf.replace(back, s) }
func (b *board) applyReadline(op string)               { b.editBuf.readline(op) }
func (b *board) setEditWrap(w int, visualLines bool) {
	b.editBuf.setWrap(w, visualLines)
}
func (b *board) setEditVisualLines(visualLines bool) { b.editBuf.setVisualLines(visualLines) }
func (b *board) editWrapWidth() int                  { return b.editBuf.wrapWidth() }
func (b *board) emptyEdit() bool                     { return b.editBuf.size() == 0 }
func (b *board) atStart() bool                       { return b.editBuf.caret() == 0 }
func (b *board) isEmptyCreated() bool {
	return b.editing && b.editCreated && strings.TrimSpace(b.editBuf.text()) == ""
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
	b.editKind = cmp.Or(tk.Kind, "task")
	b.editID = tk.ID
	b.editCreated = false
	b.editSaved = tk.TaskBody()
	b.keepTitle = strings.TrimSpace(title) != "" && strings.TrimSpace(body) != "" && title != domain.CompactTaskTitle(body)
	b.editBuf.set(b.editSaved)
	b.editing = true
}

func (b *board) startEdit(tk domain.Record, trigger string) []page.Effect {
	b.openEditor(tk)
	if trigger == "i" {
		b.editBuf.moveTo(0)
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
	if trimEmptyCreated && b.editCreated && strings.TrimSpace(b.editBuf.text()) == "" && b.editID != "" {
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
		effects = append(effects, page.Delete{Ref: domain.Ref{Kind: b.editRefKind(), ID: delID}})
	} else {
		effects = append(effects, b.saveText()...)
	}
	b.editing = false
	b.editKind = ""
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
	kind, id := b.editRefKind(), b.editID
	b.editing = false
	b.editKind = ""
	b.editID = ""
	b.editCreated = false
	effects := []page.Effect{page.Mode{Insert: false}}
	if id != "" {
		effects = append(effects, page.Patch{
			Ref:   domain.Ref{Kind: kind, ID: id},
			Props: map[string]any{"spacer": true},
		})
	}
	return effects
}

func (b *board) holdForScope(scopeID, taskID string) {
	if scopeID == "" || taskID == "" {
		return
	}
	b.changed++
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
		b.changed++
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
	text := b.editBuf.text()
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
	return []page.Effect{page.Patch{Ref: domain.Ref{Kind: b.editRefKind(), ID: b.editID}, Props: patch}}
}

func (b *board) setPendingFocus(id string) { b.pendingFocusID = id }
func (b *board) pendingFocus() string      { return b.pendingFocusID }

func (b *board) isCollapsed(id string) bool { return b.collapsed[id] }
func (b *board) isCollapsedFor(id string, def func(string) bool) bool {
	return b.collapsed[id] || (!b.expanded[id] && def != nil && def(id))
}

func (b *board) setCollapsed(id string, on bool) {
	b.changed++
	if on {
		b.collapsed[id] = true
		delete(b.expanded, id)
		return
	}
	delete(b.collapsed, id)
	b.expanded[id] = true
}

func (b *board) expandIDs(ids []string) {
	for _, id := range ids {
		b.setCollapsed(id, false)
	}
}

func (b *board) collapseAll(ids []string) int {
	changed := 0
	for _, id := range ids {
		if !b.collapsed[id] {
			changed++
		}
		b.setCollapsed(id, true)
	}
	return changed
}

func (b *board) expandAll(parents []string, isCollapsed func(string) bool) int {
	b.changed++
	n := len(b.collapsed)
	for _, id := range parents {
		if !b.collapsed[id] && isCollapsed != nil && isCollapsed(id) {
			n++
		}
		b.expanded[id] = true
	}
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

// mergeIntoAbove handles backspace at caret 0 of an edited task/checklist item:
// appends the current item's text onto the item immediately above it in visible order,
// deletes the merged item, and keeps the caret at the exact join point (the same spot
// relative to the moved text where the user was).
func (b *board) mergeIntoAbove(visible []domain.Record) []page.Effect {
	if !b.editing || b.editBuf.caret() != 0 {
		return nil
	}
	idx := -1
	if b.editID != "" {
		for i, tk := range visible {
			if tk.ID == b.editID {
				idx = i
				break
			}
		}
	}
	if idx < 0 {
		idx = clamp(b.taskIdx, len(visible))
	}
	if idx <= 0 || idx >= len(visible) {
		return nil
	}
	delKind, delID := b.editRefKind(), b.editID
	movedText := b.editBuf.text()
	prev := visible[idx-1]
	prevText := prev.TaskBody()
	joinCaret := len([]rune(prevText))

	b.taskIdx = idx - 1
	b.openEditor(prev)
	var effects []page.Effect
	if movedText != "" {
		b.editBuf.set(prevText + movedText)
		b.editBuf.moveTo(joinCaret)
		effects = append(effects, b.saveText()...)
	} else {
		b.editBuf.moveTo(joinCaret)
	}
	if delID != "" {
		b.unholdForScope(delID)
		effects = append(effects, page.Delete{Ref: domain.Ref{Kind: delKind, ID: delID}})
	}
	return append(effects, page.Mode{Insert: true})
}
