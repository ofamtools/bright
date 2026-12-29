package proto

import (
	"fmt"
	"slices"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// Gallery is the narrow 5-method facade over a collection of prototype sets.
// It decouples hosts (Bright or a standalone bright-prototypes binary) from
// individual template implementations while isolating panics inside templates.
type Gallery interface {
	Sets() []Set
	Open(modelID, skillID string, kind Kind) error
	Handle(k keymap.Key) bool
	Tick(now time.Time) bool
	Draw(s *render.Screen, r render.Rect, pal render.Palette, live bool)
}

var _ Gallery = (*Launcher)(nil)

// launcherSlot owns one instantiated component with panic isolation.
// All fields stay private so cross-receiver encapsulation holds strictly.
type launcherSlot struct {
	build     func() Component
	component Component
	fault     string
}

func newLauncherSlot(build func() Component) *launcherSlot {
	s := &launcherSlot{build: build}
	s.reset()
	return s
}

func (s *launcherSlot) reset() {
	s.component, s.fault = nil, ""
	s.guard(func() {
		if s.build != nil {
			s.component = s.build()
		}
	})
	if s.component == nil && s.fault == "" {
		s.fault = "the constructor returned nothing"
	}
}

func (s *launcherSlot) guard(call func()) {
	defer func() {
		if p := recover(); p != nil {
			s.fault = fmt.Sprint(p)
		}
	}()
	call()
}

func (s *launcherSlot) kind() (k Kind) {
	if s.component != nil {
		s.guard(func() { k = s.component.Kind() })
	}
	return k
}

func (s *launcherSlot) handle(k keymap.Key) (consumed bool) {
	if s.fault == "" && s.component != nil {
		s.guard(func() { consumed = s.component.Handle(k) })
	}
	return consumed
}

func (s *launcherSlot) tick(now time.Time) (redraw bool) {
	if s.fault != "" || s.component == nil {
		return false
	}
	s.guard(func() { redraw = s.component.Tick(now) })
	return redraw || s.fault != ""
}

func (s *launcherSlot) draw(scr *render.Screen, r render.Rect, pal render.Palette, live bool) {
	if s.fault == "" && s.component != nil {
		s.guard(func() { s.component.Draw(scr, r, pal, live) })
	}
	if s.fault != "" {
		scr.FillRect(r, ' ', pal.Text, pal.Bg, 0)
		scr.DrawTruncated(r.X, r.Y, r.W, "This component crashed.", pal.Rose, pal.Bg, vt.AttrBold)
		if r.H > 1 {
			scr.DrawTruncated(r.X, r.Y+1, r.W, s.fault, pal.TextDim, pal.Bg, 0)
		}
	}
}

// Launcher implements Gallery over a fixed list of prototype sets.
// All state is private; sets are cloned defensively on input and output.
type Launcher struct {
	sets    []Set
	shelves map[string][]*launcherSlot
	active  *launcherSlot
}

// NewLauncher constructs a Launcher backed by a defensive copy of sets.
func NewLauncher(sets []Set) *Launcher {
	return &Launcher{
		sets:    cloneSets(sets),
		shelves: make(map[string][]*launcherSlot),
	}
}

// Sets returns a defensive copy of every registered prototype set.
func (l *Launcher) Sets() []Set {
	return cloneSets(l.sets)
}

// Open activates the component matching (modelID, skillID, kind).
// An empty kind opens the first component in canonical Kinds() display order.
func (l *Launcher) Open(modelID, skillID string, kind Kind) error {
	slots, err := l.shelfFor(modelID, skillID)
	if err != nil {
		return err
	}
	if len(slots) == 0 {
		return fmt.Errorf("prototype set %s/%s has no components", modelID, skillID)
	}
	if kind == "" {
		l.active = slots[0]
		return nil
	}
	for _, s := range slots {
		if s.kind() == kind {
			l.active = s
			return nil
		}
	}
	return fmt.Errorf("no %q component in prototype set %s/%s", kind, modelID, skillID)
}

// Handle forwards a key to the active component inside a panic guard.
func (l *Launcher) Handle(k keymap.Key) bool {
	if l.active == nil {
		return false
	}
	return l.active.handle(k)
}

// Tick advances the active component inside a panic guard.
func (l *Launcher) Tick(now time.Time) bool {
	if l.active == nil {
		return false
	}
	return l.active.tick(now)
}

// Draw paints the active component into r inside a panic guard.
func (l *Launcher) Draw(s *render.Screen, r render.Rect, pal render.Palette, live bool) {
	if l.active == nil || s == nil || r.W <= 0 || r.H <= 0 {
		return
	}
	l.active.draw(s, r, pal, live)
}

func (l *Launcher) shelfFor(modelID, skillID string) ([]*launcherSlot, error) {
	key := modelID + "/" + skillID
	if slots, ok := l.shelves[key]; ok {
		return slots, nil
	}
	for _, set := range l.sets {
		if set.ModelID == modelID && set.SkillID == skillID {
			slots := make([]*launcherSlot, 0, len(set.New))
			for _, build := range set.New {
				slots = append(slots, newLauncherSlot(build))
			}
			order := Kinds()
			rank := func(s *launcherSlot) int {
				if idx := slices.Index(order, s.kind()); idx >= 0 {
					return idx
				}
				return len(order)
			}
			slices.SortStableFunc(slots, func(a, b *launcherSlot) int { return rank(a) - rank(b) })
			l.shelves[key] = slots
			return slots, nil
		}
	}
	return nil, fmt.Errorf("unknown prototype set %s/%s", modelID, skillID)
}

func cloneSets(in []Set) []Set {
	if len(in) == 0 {
		return nil
	}
	out := make([]Set, len(in))
	for i, s := range in {
		s.New = slices.Clone(s.New)
		out[i] = s
	}
	return out
}
