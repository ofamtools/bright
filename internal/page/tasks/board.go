package tasks

import (
	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/textedit"
)

// board holds the outliner cursor and inline editor shared by the Tasks page and modal.
type board struct {
	taskIdx        int
	editing        bool
	editID         string
	editBuf        *textedit.Buffer
	pendingFocusID string
	pendingAbove   bool
}

func newBoard() *board { return &board{editBuf: textedit.New("")} }

func (b *board) at(n int) int               { return clamp(b.taskIdx, n) }
func (b *board) rawIdx() int                { return b.taskIdx }
func (b *board) selectAt(i, n int)          { b.taskIdx = clamp(i, n) }
func (b *board) setRawIdx(i int)            { b.taskIdx = i }
func (b *board) isEditing() bool            { return b.editing }
func (b *board) editingID() string          { return b.editID }
func (b *board) editingTask(id string) bool { return b.editing && b.editID == id }
func (b *board) editText() string           { return b.editBuf.String() }
func (b *board) editCaret() (int, int)      { return b.editBuf.Cursor(), b.editBuf.Len() }
func (b *board) typeRune(r rune)            { b.editBuf.TypeRune(r) }
func (b *board) insertSpace()               { b.editBuf.InsertText(" ") }
func (b *board) applyReadline(op string)    { b.editBuf.ApplyReadline(op) }
func (b *board) emptyEdit() bool            { return b.editBuf.Len() == 0 }

func (b *board) selectByID(tasks []domain.Record, id string) bool {
	for i, tk := range tasks {
		if tk.ID == id {
			b.taskIdx = i
			return true
		}
	}
	return false
}

func (b *board) startEdit(tk domain.Record, trigger string) []page.Effect {
	b.editID = tk.ID
	b.editBuf.Set(tk.TaskBody())
	if trigger == "i" {
		b.editBuf.ApplyReadline("start")
	}
	b.editing = true
	return []page.Effect{page.Mode{Insert: true}}
}

func (b *board) commitEdit() []page.Effect {
	if !b.editing {
		return nil
	}
	id := b.editID
	text := b.editBuf.String()
	b.editing = false
	b.editID = ""
	effects := []page.Effect{page.Mode{Insert: false}}
	if id != "" {
		patch := map[string]any{"title": text, "body": ""}
		if domain.IsLongTaskTitle(text) {
			patch["title"] = domain.CompactTaskTitle(text)
			patch["body"] = text
		}
		effects = append(effects, page.Patch{Ref: domain.Ref{Kind: "task", ID: id}, Props: patch})
	}
	return effects
}

func (b *board) setPendingFocus(id string) { b.pendingFocusID = id }

func (b *board) applyPendingFocus(tasks []domain.Record) {
	if b.pendingFocusID == "" {
		return
	}
	b.selectByID(tasks, b.pendingFocusID)
	b.pendingFocusID = ""
}

func (b *board) setPendingAbove(above bool) { b.pendingAbove = above }

func (b *board) beginCreated(tasks []domain.Record, id string) []page.Effect {
	if !b.selectByID(tasks, id) {
		if len(tasks) == 0 {
			b.taskIdx = 0
		} else if b.pendingAbove {
			b.taskIdx = clamp(b.taskIdx, len(tasks))
		} else {
			b.taskIdx = clamp(b.taskIdx, len(tasks)) + 1
		}
	}
	b.editID = id
	b.editBuf.Clear()
	b.editing = true
	return []page.Effect{page.Mode{Insert: true}}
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
	b.editID = prev.ID
	b.editBuf.Set(prev.StringProp("title"))
	b.editing = true
	var effects []page.Effect
	if delID != "" {
		effects = append(effects, page.Delete{Ref: domain.Ref{Kind: "task", ID: delID}})
	}
	return append(effects, page.Mode{Insert: true})
}
