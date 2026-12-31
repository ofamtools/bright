// Package composer is the prompt composer with private text, target, task, profile,
// history and draft state.
package composer

import ocomposer "ofam.dev/o-tui/composer"

// Box holds one composer's editable prompt, routing choices, history and drafts.
type Box struct {
	core *ocomposer.Box
}

// New creates an empty composer.
func New() *Box { return &Box{core: ocomposer.New()} }

func (b *Box) Text() string                                 { return b.core.Text() }
func (b *Box) Len() int                                     { return b.core.Len() }
func (b *Box) Caret() (at, textLen int)                     { return b.core.Caret() }
func (b *Box) CanUndo() bool                                { return b.core.CanUndo() }
func (b *Box) Set(text string)                              { b.core.Set(text) }
func (b *Box) Clear()                                       { b.core.Clear() }
func (b *Box) Type(r rune)                                  { b.core.Type(r) }
func (b *Box) Insert(text string)                           { b.core.Insert(text) }
func (b *Box) ReplaceBeforeCaret(back int, text string)     { b.core.ReplaceBeforeCaret(back, text) }
func (b *Box) TextAroundCaret() (before, after string)      { return b.core.TextAroundCaret() }
func (b *Box) ClampNormal()                                 { b.core.ClampNormal() }
func (b *Box) Edit(op string) bool                          { return b.core.Edit(op) }
func (b *Box) VimMotion(key string, count int) (bool, bool) { return b.core.VimMotion(key, count) }

func (b *Box) Target() string      { return b.core.Meta("target") }
func (b *Box) SetTarget(id string) { b.core.SetMetaRaw("target", id) }

func (b *Box) Task() string      { return b.core.Meta("task") }
func (b *Box) SetTask(id string) { b.core.SetMetaRaw("task", id) }

func (b *Box) Profile() string      { return b.core.Meta("profile") }
func (b *Box) SetProfile(id string) { b.core.SetMetaRaw("profile", id) }

func (b *Box) Project() string      { return b.core.Meta("project") }
func (b *Box) ProjectCleared() bool { return b.core.MetaCleared("project") }
func (b *Box) SetProject(id string) { b.core.SetMeta("project", id) }
func (b *Box) ClearProject()        { b.core.ClearMeta("project") }
func (b *Box) ResetProject()        { b.core.ResetMeta("project") }

func (b *Box) Cwd() string        { return b.core.Meta("cwd") }
func (b *Box) SetCwd(path string) { b.core.SetMeta("cwd", path) }

// ResetAfterSubmit clears target and task, and optionally clears the prompt text.
func (b *Box) ResetAfterSubmit(clearText bool) {
	b.core.ResetAfterSubmit(clearText, "target", "task")
}

func (b *Box) Load(text string, history []string) { b.core.Load(text, history) }
func (b *Box) History() []string                  { return b.core.History() }
func (b *Box) RecordHistory(text string)          { b.core.RecordHistory(text) }
func (b *Box) StepHistory(delta int) bool         { return b.core.StepHistory(delta) }
func (b *Box) Draft(key string) string            { return b.core.Draft(key) }
func (b *Box) SaveDraft(key string)               { b.core.SaveDraft(key) }
func (b *Box) ClearDraft(key string)              { b.core.ClearDraft(key) }
