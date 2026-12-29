// Package composer is the prompt composer with private text, target, task, profile,
// history and draft state.
package composer

import (
	"slices"
	"strings"

	"bright/internal/textedit"
)

const maxHistory = 50

// Box holds one composer's editable prompt, routing choices, history and drafts.
type Box struct {
	buf            *textedit.Buffer
	target         string
	task           string
	profile        string
	project        string
	projectCleared bool
	cwd            string
	history        []string
	histIdx        int
	scratch        string
	drafts         map[string]string
}

// New creates an empty composer.
func New() *Box {
	return &Box{
		buf:    textedit.New(""),
		drafts: map[string]string{},
	}
}

func (b *Box) Text() string             { return b.buf.String() }
func (b *Box) Len() int                 { return b.buf.Len() }
func (b *Box) Caret() (at, textLen int) { return b.buf.Cursor(), b.buf.Len() }
func (b *Box) CanUndo() bool            { return b.buf.CanUndo() }

func (b *Box) Set(text string) { b.buf.Set(text) }

func (b *Box) Clear() {
	b.buf.Clear()
	b.scratch = ""
}

func (b *Box) Type(r rune) {
	b.buf.TypeRune(r)
	b.histIdx = len(b.history)
}

func (b *Box) Insert(text string) {
	b.buf.InsertText(text)
	b.histIdx = len(b.history)
}

// ReplaceBeforeCaret atomically replaces back runes before the cursor with text.
func (b *Box) ReplaceBeforeCaret(back int, text string) {
	b.buf.ReplaceBeforeCaret(back, text)
	b.histIdx = len(b.history)
}

// TextAroundCaret returns the buffer text strictly before and after the current cursor.
func (b *Box) TextAroundCaret() (before, after string) {
	runes := []rune(b.buf.String())
	cur := max(0, min(b.buf.Cursor(), len(runes)))
	return string(runes[:cur]), string(runes[cur:])
}

func (b *Box) ClampNormal() { b.buf.ClampNormal() }

// Edit applies a readline operation, stepping prompt history on previous/next.
func (b *Box) Edit(op string) bool {
	if op == "previous" {
		return b.StepHistory(-1)
	}
	if op == "next" {
		return b.StepHistory(1)
	}
	if b.buf.ApplyReadline(op) {
		b.histIdx = len(b.history)
		return true
	}
	return false
}

// VimMotion applies a normal-mode Vim motion or edit to the prompt buffer.
func (b *Box) VimMotion(key string, count int) (consumed, enterInsert bool) {
	return b.buf.HandleVimMotion(key, count)
}

func (b *Box) Target() string      { return b.target }
func (b *Box) SetTarget(id string) { b.target = id }

func (b *Box) Task() string      { return b.task }
func (b *Box) SetTask(id string) { b.task = id }

func (b *Box) Profile() string      { return b.profile }
func (b *Box) SetProfile(id string) { b.profile = id }

func (b *Box) Project() string      { return b.project }
func (b *Box) ProjectCleared() bool { return b.projectCleared }
func (b *Box) SetProject(id string) {
	b.project = strings.TrimSpace(id)
	b.projectCleared = false
}
func (b *Box) ClearProject() {
	b.project = ""
	b.projectCleared = true
}
func (b *Box) ResetProject() {
	b.project = ""
	b.projectCleared = false
}

func (b *Box) Cwd() string        { return b.cwd }
func (b *Box) SetCwd(path string) { b.cwd = strings.TrimSpace(path) }

// ResetAfterSubmit clears target and task, and optionally clears the prompt text.
func (b *Box) ResetAfterSubmit(clearText bool) {
	if clearText {
		b.buf.Clear()
		b.scratch = ""
	}
	b.target = ""
	b.task = ""
}

// Load restores a saved draft text and prompt history.
func (b *Box) Load(text string, history []string) {
	if text != "" {
		b.buf.Set(text)
	}
	for _, s := range history {
		if strings.TrimSpace(s) != "" {
			b.history = append(b.history, s)
		}
	}
	b.histIdx = len(b.history)
}

// History returns a copy of up to maxHistory recent prompts.
func (b *Box) History() []string {
	h := b.history
	if len(h) > maxHistory {
		h = h[len(h)-maxHistory:]
	}
	return slices.Clone(h)
}

// RecordHistory appends a non-empty prompt unless it duplicates the latest entry.
func (b *Box) RecordHistory(text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	if n := len(b.history); n == 0 || b.history[n-1] != text {
		b.history = append(b.history, text)
		if len(b.history) > maxHistory {
			b.history = b.history[len(b.history)-maxHistory:]
		}
	}
	b.histIdx = len(b.history)
}

// StepHistory walks backward (delta < 0) or forward (delta > 0) through saved prompts.
func (b *Box) StepHistory(delta int) bool {
	h := b.history
	if len(h) == 0 {
		return false
	}
	if b.histIdx == len(h) {
		b.scratch = b.buf.String()
	}
	next := max(0, min(b.histIdx+delta, len(h)))
	b.histIdx = next
	if next == len(h) {
		b.buf.Set(b.scratch)
	} else {
		b.buf.Set(h[next])
	}
	return true
}

func (b *Box) Draft(key string) string { return b.drafts[key] }
func (b *Box) SaveDraft(key string)    { b.drafts[key] = b.buf.String() }
func (b *Box) ClearDraft(key string)   { delete(b.drafts, key) }
