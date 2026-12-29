// Package proto is the contract between the Prototypes page and the interactive
// TUI component templates it shows.
package proto

import (
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/render"
)

// Kind is one of the six slots of a full template set.
type Kind string

const (
	KindPage     Kind = "page"
	KindList     Kind = "list"
	KindRecord   Kind = "record"
	KindForm     Kind = "form"
	KindOverlay  Kind = "overlay"
	KindFeedback Kind = "feedback"
)

// Kinds returns the six slots in display order.
func Kinds() []Kind {
	return []Kind{KindPage, KindList, KindRecord, KindForm, KindOverlay, KindFeedback}
}

// Hint advertises a key that works right now. Key holds canonical keymap names:
// alternatives are joined with "/" ("j/k", "up/down") and chord steps with a
// space ("g g"). Free text such as "type" is allowed for text entry.
type Hint struct {
	Key   string
	Label string
}

// Component is one interactive template. It keeps private state and fake
// in-memory data only: no store, no I/O, no goroutines.
type Component interface {
	Title() string
	// Blurb is one sentence: what it is for, or what to try.
	Blurb() string
	Kind() Kind
	// Hints may change with state.
	Hints() []Hint
	// Handle reports whether the key was consumed. An unconsumed esc returns to
	// the gallery. ctrl+g never arrives: the host keeps it as the way out.
	Handle(k keymap.Key) bool
	// Tick advances animation and fake live data. True means a redraw is needed;
	// after false the drawing must be unchanged.
	Tick(now time.Time) bool
	// Draw paints inside r only. live means the component has the keyboard; when
	// it is false, use neither the hardware cursor nor Palette.Focus/FocusBg.
	Draw(s *render.Screen, r render.Rect, pal render.Palette, live bool)
}

// Set is an immutable spec: one model's components for one design skill.
type Set struct {
	ModelID    string
	ModelLabel string
	SkillID    string
	SkillLabel string
	Title      string
	Thesis     string
	// New holds one constructor per component; each call returns fresh state.
	New []func() Component
}

// Model names an author of template sets.
type Model struct {
	ID    string
	Label string
}

// Models returns the authors in tab order.
func Models() []Model {
	return []Model{
		{ID: "neon", Label: "Gemini 4 Neon"},
		{ID: "astra", Label: "Astra 6.3"},
		{ID: "opus", Label: "Opus 5.5"},
		{ID: "fable", Label: "Fable 5.2"},
		{ID: "sonnet", Label: "Sonnet 5.6"},
	}
}

// Section is a tab of page designs grouped by subject, not by author and skill. It
// names its own second-row tabs. A set joins it with ModelID = ID and SkillID = a tab's ID.
type Section struct {
	ID    string
	Label string
	// TabWord is what one of its tabs is called: "page".
	TabWord string
	Tabs    []Skill
}

// Sections returns the subject tabs. The host shows them beside the models.
func Sections() []Section {
	return []Section{{
		ID: "work", Label: "Work pages", TabWord: "page",
		Tabs: []Skill{
			{ID: "worktrees", Label: "Worktrees"},
			{ID: "repos", Label: "Repos"},
			{ID: "bindings", Label: "Bindings"},
			{ID: "review", Label: "Code review"},
			{ID: "features", Label: "Features"},
			{ID: "history", Label: "History"},
			{ID: "artifacts", Label: "Artifacts"},
		},
	}}
}

// Tabs returns the second-row tabs of a model or section, and what one tab is called.
func Tabs(id string) (word string, tabs []Skill) {
	for _, s := range Sections() {
		if s.ID == id {
			return s.TabWord, s.Tabs
		}
	}
	return "skill", Skills()
}

// Skill names a TUI design skill.
type Skill struct {
	ID    string
	Label string
}

// Skills returns the design skills in tab order.
func Skills() []Skill {
	return []Skill{
		{ID: "create-agent-tui", Label: "Agent TUI"},
		{ID: "tui-design-gfargo", Label: "gfargo"},
		{ID: "tui-design-hyperskills", Label: "Hyperskills"},
		{ID: "tui-design-pageton", Label: "Pageton"},
		{ID: "tui-experiences-ofam", Label: "OFAM"},
	}
}
