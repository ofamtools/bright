package prototest

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// fake is a counter that behaves, except for the one named fault.
type fake struct {
	fault  string
	kind   proto.Kind
	count  *int
	ticks  int
	blinks int
}

func newFake(fault string, kind proto.Kind) func() proto.Component {
	shared := new(int)
	return func() proto.Component {
		f := &fake{fault: fault, kind: kind, count: new(int)}
		if fault == "shared" {
			f.count = shared
		}
		return f
	}
}

func (f *fake) Title() string    { return "Counter" }
func (f *fake) Kind() proto.Kind { return f.kind }

func (f *fake) Blurb() string {
	if f.fault == "blurb" {
		return " "
	}
	return "Press j to count."
}

func (f *fake) Hints() []proto.Hint { return []proto.Hint{{Key: "j/k", Label: "count"}} }

func (f *fake) Handle(k keymap.Key) bool {
	switch {
	case k.Name == "esc":
		return f.fault == "trap"
	case k.Name == "z" && f.fault == "panic":
		panic("boom")
	case k.Name == "j" && f.fault != "dead":
		*f.count = (*f.count + 1) % 8
		return true
	}
	return false
}

func (f *fake) Tick(time.Time) bool {
	f.ticks++
	return f.fault != "tick"
}

func (f *fake) Draw(s *render.Screen, r render.Rect, pal render.Palette, live bool) {
	f.blinks++
	fg := pal.TextDim
	if (live && f.fault != "samelive") || f.fault == "focus" {
		fg = pal.Focus
	}
	s.DrawText(r.X, r.Y, r.W, "count "+strings.Repeat("|", *f.count), fg, pal.Bg, 0)
	s.DrawText(r.X, r.Y+1, r.W, strings.Repeat(".", f.ticks%5), fg, pal.Bg, 0)
	switch f.fault {
	case "spill":
		s.DrawText(r.X, r.Y+2, 60, strings.Repeat("x", 60), fg, pal.Bg, 0)
	case "wide":
		s.SetCell(r.X+r.W-1, r.Y, vt.Cell{Rune: '界', FG: fg, BG: pal.Bg, Width: 2})
	case "random":
		s.DrawText(r.X, r.Y+2, r.W, strings.Repeat("r", f.blinks%7), fg, pal.Bg, 0)
	case "cursor":
		s.SetCursor(r.X, r.Y, true)
	}
}

func setOf(skill string, build ...func() proto.Component) proto.Set {
	m := proto.Models()[0]
	return proto.Set{ModelID: m.ID, ModelLabel: m.Label, SkillID: skill, SkillLabel: "S", Title: "T", Thesis: "Th", New: build}
}

func TestCheckAcceptsGoodComponentsAndEmptySlice(t *testing.T) {
	Check(t, nil)
	var sets []proto.Set
	for _, skill := range proto.Skills() {
		s := setOf(skill.ID)
		for _, k := range proto.Kinds() {
			s.New = append(s.New, newFake("", k))
		}
		sets = append(sets, s)
	}
	CheckComplete(t, sets)
}

func TestCheckCatchesFaults(t *testing.T) {
	skill := proto.Skills()[0].ID
	for fault, want := range map[string]string{
		"blurb":    "Title and Blurb",
		"trap":     "esc is a trap",
		"panic":    "boom",
		"dead":     "no advertised hint key",
		"tick":     "Tick returned false",
		"samelive": "look the same",
		"focus":    "while not live",
		"cursor":   "cursor while not live",
		"spill":    "outside its rect",
		"wide":     "wide rune",
		"random":   "not deterministic",
		"shared":   "fresh state",
	} {
		got := strings.Join(problems([]proto.Set{setOf(skill, newFake(fault, proto.KindList))}), "\n")
		if !strings.Contains(got, want) {
			t.Errorf("fault %q: want a problem containing %q, got:\n%s", fault, want, got)
		}
	}
}

func TestCheckCatchesBadSets(t *testing.T) {
	good := newFake("", proto.KindList)
	skill := proto.Skills()[0].ID
	for _, tc := range []struct {
		want string
		sets []proto.Set
	}{
		{"unknown skill id", []proto.Set{setOf("my-skill", good)}},
		{"duplicate set", []proto.Set{setOf(skill, good), setOf(skill, good)}},
		{"no components", []proto.Set{setOf(skill)}},
		{"unknown kind", []proto.Set{setOf(skill, newFake("", "widget"))}},
	} {
		if got := strings.Join(problems(tc.sets), "\n"); !strings.Contains(got, tc.want) {
			t.Errorf("want %q, got:\n%s", tc.want, got)
		}
	}
	// Four absent skills, and five absent kinds in the one present.
	if got := missing([]proto.Set{setOf(skill, good)}); len(got) != 9 {
		t.Errorf("missing = %q, want 9 entries", got)
	}
}
