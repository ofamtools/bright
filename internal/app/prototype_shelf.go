package app

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"bright/internal/keymap"
	"bright/internal/proto"
	"bright/internal/render"
	"bright/internal/textedit"
	"bright/internal/vt"
)

// prototypeSlot owns one component instance and rebuilds it on reset. A panic
// in a template is kept as a message so it cannot take live panes down.
type prototypeSlot struct {
	build     func() proto.Component
	component proto.Component
	fault     string
}

func newPrototypeSlot(build func() proto.Component) *prototypeSlot {
	s := &prototypeSlot{build: build}
	s.reset()
	return s
}

func (s *prototypeSlot) reset() {
	s.component, s.fault = nil, ""
	s.guard(func() { s.component = s.build() })
	if s.component == nil && s.fault == "" {
		s.fault = "the constructor returned nothing"
	}
}

func (s *prototypeSlot) guard(call func()) {
	defer func() {
		if p := recover(); p != nil {
			s.fault = fmt.Sprint(p)
		}
	}()
	call()
}

func (s *prototypeSlot) broken() string { return s.fault }

func (s *prototypeSlot) describe() (kind proto.Kind, title, blurb string) {
	title = "Broken component"
	if s.component != nil {
		s.guard(func() { kind, title, blurb = s.component.Kind(), s.component.Title(), s.component.Blurb() })
	}
	return kind, title, blurb
}

func (s *prototypeSlot) hints() (out []proto.Hint) {
	if s.fault == "" {
		s.guard(func() { out = s.component.Hints() })
	}
	return out
}

func (s *prototypeSlot) handle(k keymap.Key) (consumed bool) {
	if s.fault == "" {
		s.guard(func() { consumed = s.component.Handle(k) })
	}
	return consumed
}

func (s *prototypeSlot) tick(now time.Time) (redraw bool) {
	if s.fault != "" {
		return false
	}
	s.guard(func() { redraw = s.component.Tick(now) })
	return redraw || s.fault != ""
}

func (s *prototypeSlot) draw(scr *render.Screen, r render.Rect, pal render.Palette, live bool) {
	if s.fault == "" {
		s.guard(func() { s.component.Draw(scr, r, pal, live) })
	}
	if s.fault != "" {
		scr.FillRect(r, ' ', pal.Text, pal.Bg, 0)
		scr.DrawTruncated(r.X, r.Y, r.W, "This component crashed. Press r in browse mode to rebuild it.", pal.Rose, pal.Bg, vt.AttrBold)
		scr.DrawTruncated(r.X, r.Y+1, r.W, s.fault, pal.TextDim, pal.Bg, 0)
	}
}

func (s *prototypeSlot) matches(needle string) bool {
	kind, title, blurb := s.describe()
	return strings.Contains(strings.ToLower(string(kind)+" "+title+" "+blurb), needle)
}

// prototypeShelf is one model and skill tab: its slots in kind order and the pick.
type prototypeShelf struct {
	title  string
	thesis string
	slots  []*prototypeSlot
	picked *prototypeSlot
}

func newPrototypeShelf(set proto.Set) *prototypeShelf {
	sh := &prototypeShelf{title: set.Title, thesis: set.Thesis}
	for _, build := range set.New {
		sh.slots = append(sh.slots, newPrototypeSlot(build))
	}
	rank := func(s *prototypeSlot) int {
		kind, _, _ := s.describe()
		if i := slices.Index(proto.Kinds(), kind); i >= 0 {
			return i
		}
		return len(proto.Kinds())
	}
	slices.SortStableFunc(sh.slots, func(x, y *prototypeSlot) int { return rank(x) - rank(y) })
	return sh
}

func (sh *prototypeShelf) heading() (title, thesis string) { return sh.title, sh.thesis }

func (sh *prototypeShelf) visible(filter string) []*prototypeSlot {
	needle := strings.ToLower(strings.TrimSpace(filter))
	if needle == "" {
		return sh.slots
	}
	var out []*prototypeSlot
	for _, s := range sh.slots {
		if s.matches(needle) {
			out = append(out, s)
		}
	}
	return out
}

func (sh *prototypeShelf) position(filter string) int {
	return max(0, slices.Index(sh.visible(filter), sh.picked))
}

func (sh *prototypeShelf) pick(filter string, i int) {
	if rows := sh.visible(filter); len(rows) > 0 {
		sh.picked = rows[clampIdx(i, len(rows))]
	}
}

func (sh *prototypeShelf) pickKind(want string) bool {
	for _, s := range sh.slots {
		if kind, _, _ := s.describe(); string(kind) == want {
			sh.picked = s
			return true
		}
	}
	return false
}

// prototypesPage owns the tabs, the shelves opened so far and the keyboard state.
type prototypesPage struct {
	sets     []proto.Set
	shelves  map[string]*prototypeShelf
	modelIdx int
	skillIdx int
	live     bool
	full     bool
	search   *textedit.Buffer
	nextTick time.Time
}

func newPrototypesPage(sets []proto.Set) *prototypesPage {
	return &prototypesPage{sets: sets, shelves: map[string]*prototypeShelf{}, search: textedit.New("")}
}

// shelf returns the open tab, or nil when that model has not built this skill.
func (p *prototypesPage) shelf() *prototypeShelf {
	model, skill := proto.Models()[p.modelIdx].ID, proto.Skills()[p.skillIdx].ID
	key := model + "/" + skill
	if sh, ok := p.shelves[key]; ok {
		return sh
	}
	for _, set := range p.sets {
		if set.ModelID == model && set.SkillID == skill {
			p.shelves[key] = newPrototypeShelf(set)
			return p.shelves[key]
		}
	}
	return nil
}

func (p *prototypesPage) rows() []*prototypeSlot {
	if sh := p.shelf(); sh != nil {
		return sh.visible(p.search.String())
	}
	return nil
}

func (p *prototypesPage) position() int {
	if sh := p.shelf(); sh != nil {
		return sh.position(p.search.String())
	}
	return 0
}

func (p *prototypesPage) pick(i int) {
	if sh := p.shelf(); sh != nil {
		sh.pick(p.search.String(), i)
	}
}

func (p *prototypesPage) slot() *prototypeSlot {
	rows := p.rows()
	if len(rows) == 0 {
		return nil
	}
	return rows[clampIdx(p.position(), len(rows))]
}

func (p *prototypesPage) stepModel(step int) {
	p.modelIdx = cycle(p.modelIdx, step, len(proto.Models()))
}

func (p *prototypesPage) stepSkill(step int) {
	p.skillIdx = cycle(p.skillIdx, step, len(proto.Skills()))
}

// show opens a tab and component by id; empty ids keep the current choice.
func (p *prototypesPage) show(model, skill, kind string) error {
	m, s := p.modelIdx, p.skillIdx
	if model != "" {
		if m = slices.IndexFunc(proto.Models(), func(v proto.Model) bool { return v.ID == model }); m < 0 {
			return fmt.Errorf("unknown prototype model %q", model)
		}
	}
	if skill != "" {
		if s = slices.IndexFunc(proto.Skills(), func(v proto.Skill) bool { return v.ID == skill }); s < 0 {
			return fmt.Errorf("unknown prototype skill %q", skill)
		}
	}
	p.modelIdx, p.skillIdx, p.live = m, s, false
	if kind == "" {
		return nil
	}
	p.search.Clear()
	if sh := p.shelf(); sh == nil || !sh.pickKind(kind) {
		return fmt.Errorf("no %q component in this set", kind)
	}
	return nil
}

func (p *prototypesPage) setLive(on bool) error {
	if on {
		s := p.slot()
		if s == nil {
			return fmt.Errorf("no component to play with in this tab")
		}
		if s.broken() != "" {
			return fmt.Errorf("this component crashed; press r to rebuild it")
		}
	}
	p.live = on
	return nil
}

func (p *prototypesPage) isLive() bool { return p.live }

func (p *prototypesPage) isFull() bool { return p.full }

func (p *prototypesPage) toggleFull() { p.full = !p.full }

func (p *prototypesPage) searchBuffer() *textedit.Buffer { return p.search }

func (p *prototypesPage) reset() error {
	s := p.slot()
	if s == nil {
		return fmt.Errorf("no component to reset in this tab")
	}
	s.reset()
	return nil
}

// handle gives the key to the component. An unconsumed esc, or a crash, ends live mode.
func (p *prototypesPage) handle(k keymap.Key) {
	s := p.slot()
	if s == nil || (!s.handle(k) && k.Name == "esc") || s.broken() != "" {
		p.live = false
	}
}

const prototypeTickEvery = 33 * time.Millisecond

func (p *prototypesPage) tick(now time.Time) bool {
	if now.Before(p.nextTick) {
		return false
	}
	p.nextTick = now.Add(prototypeTickEvery)
	s := p.slot()
	return s != nil && s.tick(now)
}

// label names the open tab.
func (p *prototypesPage) label() string {
	return proto.Models()[p.modelIdx].Label + " · " + proto.Skills()[p.skillIdx].Label
}
