// Package sidetabs keeps the state of the list of pages at the side of a window: which row has
// the keys, what is open, how wide it is, what is dragged, and where a preview began.
package sidetabs

import (
	"cmp"
	"maps"
	"slices"
	"strconv"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
)

// Width is the place of the width in what a window keeps. The three before it are the state of
// the list in a wide, a middle and a small window.
const Width = 3

// List is the list of pages of one window. What it keeps is its own: folding the list here
// changes no other open window. P is what the window remembers of the page it was on.
type List[P any] struct {
	loaded  bool
	kept    [4]string
	opened  map[string]bool // groups that are not as they are at first
	keys    bool            // the keys are in the list
	at      int
	on      string // the row with the keys
	top     int
	origin  P      // the page before the first preview
	preview string // what is shown only because the keys passed its row
	drags   bool
	grip    render.HitZone // the row under the pressed button of the mouse
	gripY   int
	pulled  bool // the pointer went to another row since
}

func (t *List[P]) IsLoaded() bool  { return t.loaded }
func (t *List[P]) Row() string     { return t.on }
func (t *List[P]) GoTo(row string) { t.on = row }
func (t *List[P]) HasKeys() bool   { return t.keys }

// Adopt takes what changed from one moment to the other, or everything at first.
func (t *List[P]) Adopt(before, after [4]string) {
	for i := range after {
		if !t.loaded || before[i] != after[i] {
			t.kept[i] = after[i]
		}
	}
	t.loaded = true
}

func (t *List[P]) Keep(i int, value string) { t.kept[i] = value }
func (t *List[P]) KeptFor(i int) string     { return t.kept[i] }

func (t *List[P]) Width() int {
	n, _ := strconv.Atoi(t.kept[Width])
	return max(16, min(cmp.Or(n, 22), 40))
}

func (t *List[P]) Enter(row string) {
	t.Leave()
	t.keys, t.on, t.at = true, row, -1
}

// Leave gives the keys back to the page. What is previewed then counts as the open page.
func (t *List[P]) Leave() {
	var none P
	t.keys, t.origin, t.preview = false, none, ""
}

// Preview notes that shown is on the screen only as a preview. The origin is that of the first
// one: the page that was open before.
func (t *List[P]) Preview(origin P, shown string) {
	if t.preview == "" {
		t.origin = origin
	}
	t.preview = shown
}

func (t *List[P]) Previews(shown string) bool { return t.preview != "" && t.preview == shown }

// Origin is the page that is still the open one while another is previewed.
func (t *List[P]) Origin() (P, bool) { return t.origin, t.preview != "" }

// IsOpen is whether a group shows its rows. The tasks are closed at first, the others open.
func (t *List[P]) IsOpen(group string) bool { return t.opened[group] == (group == domain.PagesTask) }

func (t *List[P]) Toggle(group string) {
	if t.opened == nil {
		t.opened = map[string]bool{}
	}
	t.opened[group] = !t.opened[group]
}

// Place finds the row with the keys. When that row is gone, the one at its place gets them.
func (t *List[P]) Place(targets []string) int {
	if i := slices.Index(targets, t.on); i >= 0 {
		t.at = i
	} else if len(targets) > 0 {
		t.at = max(0, min(t.at, len(targets)-1))
		t.on = targets[t.at]
	}
	return t.at
}

func (t *List[P]) Choose(targets []string, i int) {
	if i >= 0 && i < len(targets) {
		t.at, t.on = i, targets[i]
	}
}

func (t *List[P]) Scroll(delta int) { t.top += delta }

// SettleScroll gives the first of n rows to show in h, with row at in sight if it is not -1.
func (t *List[P]) SettleScroll(at, n, h int) int {
	if at >= 0 {
		t.top = max(min(t.top, at), at-h+1)
	}
	t.top = max(0, min(t.top, n-h))
	return t.top
}

// Drag is whether the edge of the list is dragged.
func (t *List[P]) Drag(on bool) (was bool) {
	was, t.drags = t.drags, on
	return was
}

// Grab takes a row with the mouse. It opens when the button goes up at the same place.
func (t *List[P]) Grab(z render.HitZone, y int) { t.grip, t.gripY, t.pulled = z, y, false }

func (t *List[P]) Dragging() bool { return t.grip.ID != "" }

// Pull gives the row that is held once the pointer has left its place.
func (t *List[P]) Pull(y int) (z render.HitZone, ok bool) {
	t.pulled = t.pulled || t.Dragging() && y != t.gripY
	return t.grip, t.pulled
}

func (t *List[P]) LetGo() (z render.HitZone, pulled bool) {
	z, pulled = t.grip, t.pulled
	t.grip, t.pulled = render.HitZone{}, false
	return z, pulled
}

// Kept is what of the list lives on through an update of Mabuchii.
type Kept struct {
	Kept   []string        `json:"kept"`
	Opened map[string]bool `json:"opened,omitempty"`
	Keys   bool            `json:"keys,omitempty"`
	On     string          `json:"on,omitempty"`
	Top    int             `json:"top,omitempty"`
}

func (t *List[P]) KeepAll() Kept {
	return Kept{Kept: t.kept[:], Opened: t.opened, Keys: t.keys, On: t.on, Top: t.top}
}

func (t *List[P]) Resume(k Kept) {
	if len(k.Kept) == len(t.kept) {
		copy(t.kept[:], k.Kept)
		t.loaded = true
	}
	t.opened, t.keys, t.on, t.at, t.top = maps.Clone(k.Opened), k.Keys, k.On, -1, max(0, k.Top)
}
