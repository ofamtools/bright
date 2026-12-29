package app

import (
	"fmt"
	"slices"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-edit/textedit"
	"ofam.dev/o-term/vt"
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

func (s *prototypeSlot) matches(matcher domain.FilterMatcher) bool {
	if matcher.IsEmpty() {
		return true
	}
	kind, title, blurb := s.describe()
	_, ok := matcher.MatchFields(title, string(kind), string(kind)+" "+title+" "+blurb)
	return ok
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

func (sh *prototypeShelf) count() int { return len(sh.slots) }

func (sh *prototypeShelf) visible(filter string) []*prototypeSlot {
	matcher := domain.CompileFilterMode(domain.ResolveFilterMode(nil, "fuzzy"), filter)
	if matcher.IsEmpty() {
		return sh.slots
	}
	var out []*prototypeSlot
	for _, s := range sh.slots {
		if s.matches(matcher) {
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
	gallery  proto.Gallery
	setIndex map[string]proto.Set
	shelves  map[string]*prototypeShelf
	modelIdx int
	skillIdx int
	lead     string // the tab that goes first in the tab row, or none
	unplaced bool   // the page has not been shown yet: it opens on the lead tab
	live     bool
	full     bool
	search   *textedit.Buffer
	nextTick time.Time
}

func newPrototypesPage(sets []proto.Set) *prototypesPage {
	return newPrototypesPageFromGallery(proto.NewLauncher(sets))
}

func newPrototypesPageFromGallery(g proto.Gallery) *prototypesPage {
	if g == nil {
		g = proto.NewLauncher(nil)
	}
	index := map[string]proto.Set{}
	for _, set := range g.Sets() {
		key := set.ModelID + "/" + set.SkillID
		if _, exists := index[key]; !exists {
			index[key] = set
		}
	}
	return &prototypesPage{
		gallery:  g,
		setIndex: index,
		shelves:  map[string]*prototypeShelf{},
		search:   textedit.New(""),
	}
}

const filePickerSkillID = "file-picker"

func prototypeSkills() []proto.Skill {
	skills := append([]proto.Skill(nil), proto.Skills()...)
	for _, s := range skills {
		if s.ID == filePickerSkillID {
			return skills
		}
	}
	return append(skills, proto.Skill{ID: filePickerSkillID, Label: "File Picker"})
}

// prototypeTabs are the first-row tabs: the models, then the sections of page designs.
func prototypeTabs() []proto.Model {
	tabs := append([]proto.Model(nil), proto.Models()...)
	for _, s := range proto.Sections() {
		tabs = append(tabs, proto.Model{ID: s.ID, Label: s.Label})
	}
	return tabs
}

// prototypeSkillsOf are the second-row tabs under the first-row tab id, and what one is called.
func prototypeSkillsOf(id string) (string, []proto.Skill) {
	for _, s := range proto.Sections() {
		if s.ID == id {
			return s.TabWord, s.Tabs
		}
	}
	return "skill", prototypeSkills()
}

func (p *prototypesPage) model() proto.Model { return prototypeTabs()[p.modelIdx] }

func (p *prototypesPage) skills() []proto.Skill {
	_, skills := prototypeSkillsOf(p.model().ID)
	return skills
}

// skillAt is the open second-row tab. Tabs differ in number, so the index is clamped.
func (p *prototypesPage) skillAt() int { return clampIdx(p.skillIdx, len(p.skills())) }

func (p *prototypesPage) skill() proto.Skill { return p.skills()[p.skillAt()] }

// openOnLead makes the page open on its lead tab the first time it is shown.
func (p *prototypesPage) openOnLead() { p.unplaced = true }

// setLead names the tab drawn first. An unknown id, or a tab with no sets, leads nothing.
func (p *prototypesPage) setLead(id string) {
	p.lead = id
	if !p.unplaced {
		return
	}
	p.unplaced = false
	if order := p.tabOrder(); prototypeTabs()[order[0]].ID == id {
		p.modelIdx, p.skillIdx = order[0], 0
	}
}

// tabOrder is the first-row tabs as drawn and stepped through: the lead, then the rest.
func (p *prototypesPage) tabOrder() []int {
	tabs := prototypeTabs()
	order := make([]int, 0, len(tabs))
	for i, m := range tabs {
		if m.ID == p.lead && p.modelComponentCount(m.ID) > 0 {
			order = append(order, i)
		}
	}
	for i := range tabs {
		if !slices.Contains(order, i) {
			order = append(order, i)
		}
	}
	return order
}

// shelf returns the open tab, or nil when that model has not built this skill.
func (p *prototypesPage) shelf() *prototypeShelf {
	model, skill := p.model().ID, p.skill().ID
	key := model + "/" + skill
	if sh, ok := p.shelves[key]; ok {
		return sh
	}
	if set, ok := p.setIndex[key]; ok {
		p.shelves[key] = newPrototypeShelf(set)
		return p.shelves[key]
	}
	if skill == filePickerSkillID {
		p.shelves[key] = newPrototypeShelf(filePickerShowcaseSet(p.model()))
		return p.shelves[key]
	}
	return nil
}

func (p *prototypesPage) setComponentCount(modelID, skillID string) int {
	key := modelID + "/" + skillID
	if sh, ok := p.shelves[key]; ok {
		return sh.count()
	}
	if set, ok := p.setIndex[key]; ok {
		return len(set.New)
	}
	if skillID == filePickerSkillID {
		return len(filePickerTemplateSpecs)
	}
	return 0
}

func (p *prototypesPage) modelComponentCount(modelID string) int {
	total := 0
	_, skills := prototypeSkillsOf(modelID)
	for _, sk := range skills {
		total += p.setComponentCount(modelID, sk.ID)
	}
	return total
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
	order := p.tabOrder()
	at := max(0, slices.Index(order, p.modelIdx))
	p.modelIdx = order[cycle(at, step, len(order))]
}

func (p *prototypesPage) stepSkill(step int) {
	p.skillIdx = cycle(p.skillAt(), step, len(p.skills()))
}

// show opens a tab and component by id; empty ids keep the current choice.
func (p *prototypesPage) show(model, skill, kind string) error {
	m, s := p.modelIdx, p.skillIdx
	if model != "" {
		if m = slices.IndexFunc(prototypeTabs(), func(v proto.Model) bool { return v.ID == model }); m < 0 {
			return fmt.Errorf("unknown prototype model %q", model)
		}
	}
	if skill != "" {
		_, skills := prototypeSkillsOf(prototypeTabs()[m].ID)
		if s = slices.IndexFunc(skills, func(v proto.Skill) bool { return v.ID == skill }); s < 0 {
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
	return p.model().Label + " · " + p.skill().Label
}

type filePickerTemplateSpec struct {
	id    string
	num   string
	name  string
	blurb string
}

var filePickerTemplateSpecs = [...]filePickerTemplateSpec{
	{id: "miller", num: "1", name: "Miller Columns", blurb: "3-pane parent · active · live preview (Ranger/Yazi). Press g f for live disk files."},
	{id: "telescope", num: "2", name: "Telescope Split", blurb: "Fuzzy prompt · ranked matches · tall live preview. Press g f for live disk files."},
	{id: "tree", num: "3", name: "Tree + Inspector", blurb: "Expandable directory tree · metadata · preview. Press g f for live disk files."},
	{id: "commander", num: "4", name: "Dual Commander", blurb: "Dense table · marked basket · quick-jump roots. Press g f for live disk files."},
	{id: "grid", num: "5", name: "Spatial Grid", blurb: "2D card grid · visual scan · bottom preview strip. Press g f for live disk files."},
}

type showcaseFileItem struct {
	name    string
	dir     bool
	size    string
	summary string
	preview string
}

var showcaseFiles = [...]showcaseFileItem{
	{name: "cmd/", dir: true, size: "2 items", summary: "CLI entrypoints", preview: "cmd/bright/main.go — launches TUI and daemon CLI"},
	{name: "internal/", dir: true, size: "14 pkgs", summary: "Core packages", preview: "app, page/files, proto, render, store, mux, vt"},
	{name: "docs/", dir: true, size: "6 files", summary: "Design notes", preview: "page-packages-design.md — Page Snapshot/Do/Effect contract"},
	{name: "pages_prototypes.go", dir: false, size: "3.4 KB", summary: "Showcase host", preview: "Hosts model tabs, skill tabs, and interactive live stage."},
	{name: "README.md", dir: false, size: "4.1 KB", summary: "Project guide", preview: "# bright — terminal workspace & switchable prototypes"},
	{name: "go.mod", dir: false, size: "0.9 KB", summary: "Go module", preview: "module bright — zero-CGO pure Go TUI workspace"},
}

func filePickerShowcaseSet(model proto.Model) proto.Set {
	constructors := make([]func() proto.Component, 0, len(filePickerTemplateSpecs))
	for i := range filePickerTemplateSpecs {
		idx := i
		constructors = append(constructors, func() proto.Component {
			return newFilePickerShowcase(idx)
		})
	}
	return proto.Set{
		ModelID:    model.ID,
		ModelLabel: model.Label,
		SkillID:    filePickerSkillID,
		SkillLabel: "File Picker",
		Title:      "Switchable File Picker Templates",
		Thesis:     "Five live-switchable file picker alternatives (Miller, Telescope, Tree, Commander, Grid) sharing cursor and marks — press g f for the live Files page.",
		New:        constructors,
	}
}

// filePickerShowcase is an in-memory interactive preview of the 5 switchable
// File Picker templates. All state stays private; zero I/O or goroutines.
type filePickerShowcase struct {
	layoutIdx int
	cursor    int
	marked    map[int]bool
}

func newFilePickerShowcase(layoutIdx int) *filePickerShowcase {
	return &filePickerShowcase{
		layoutIdx: clampIdx(layoutIdx, len(filePickerTemplateSpecs)),
		marked:    map[int]bool{},
	}
}

func (f *filePickerShowcase) Title() string {
	sp := filePickerTemplateSpecs[f.layoutIdx]
	return sp.num + " · " + sp.name
}

func (f *filePickerShowcase) Blurb() string {
	return filePickerTemplateSpecs[f.layoutIdx].blurb
}

func (f *filePickerShowcase) Kind() proto.Kind { return proto.KindList }

func (f *filePickerShowcase) Hints() []proto.Hint {
	return []proto.Hint{
		{Key: "j/k", Label: "move"},
		{Key: "space", Label: "mark"},
		{Key: "tab/1-5", Label: "switch template"},
	}
}

func (f *filePickerShowcase) Tick(time.Time) bool { return false }

func (f *filePickerShowcase) Handle(k keymap.Key) bool {
	switch k.Name {
	case "j", "down":
		f.cursor = cycle(f.cursor, 1, len(showcaseFiles))
		return true
	case "k", "up":
		f.cursor = cycle(f.cursor, -1, len(showcaseFiles))
		return true
	case "space":
		if f.marked[f.cursor] {
			delete(f.marked, f.cursor)
		} else {
			f.marked[f.cursor] = true
		}
		return true
	case "tab", "v":
		f.layoutIdx = cycle(f.layoutIdx, 1, len(filePickerTemplateSpecs))
		return true
	case "shift+tab", "V":
		f.layoutIdx = cycle(f.layoutIdx, -1, len(filePickerTemplateSpecs))
		return true
	case "1", "2", "3", "4", "5":
		f.layoutIdx = int(k.Name[0] - '1')
		return true
	}
	return false
}

func (f *filePickerShowcase) Draw(s *render.Screen, r render.Rect, pal render.Palette, live bool) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	s.FillRect(r, ' ', pal.Text, pal.Bg, 0)
	sp := filePickerTemplateSpecs[f.layoutIdx]
	selBG, selFG := pal.SurfaceHi, pal.Cyan
	if live {
		selBG, selFG = pal.FocusBg, pal.Focus
	}

	// Row 0: Switchable template strip (1..5) + live disk shortcut note.
	y := r.Y
	x := r.X
	end := r.X + r.W
	for i, t := range filePickerTemplateSpecs {
		fg, bg := pal.Muted, pal.Surface
		if i == f.layoutIdx {
			fg, bg = pal.Bg, pal.Cyan
			if live {
				fg, bg = pal.Bg, pal.Focus
			}
		}
		x = s.DrawTruncated(x, y, end-x, " "+t.num+":"+t.id+" ", fg, bg, vt.AttrBold) + 1
		if x >= end {
			break
		}
	}
	y++
	if y >= r.Y+r.H {
		return
	}
	header := fmt.Sprintf("Layout: %s  ·  Marked: %d  ·  Open real Files page: g f", sp.name, len(f.marked))
	s.DrawTruncated(r.X, y, r.W, header, pal.TextDim, pal.Bg, 0)
	y++
	if y >= r.Y+r.H {
		return
	}
	s.DrawHLine(r.X, y, r.W, pal.Border, pal.Bg)
	y++
	if y >= r.Y+r.H {
		return
	}

	body := render.Rect{X: r.X, Y: y, W: r.W, H: r.Y + r.H - y}
	if body.H <= 0 || body.W <= 0 {
		return
	}

	if f.layoutIdx == 4 && body.W >= 36 && body.H >= 4 {
		f.drawGrid(s, body, pal, selFG, selBG)
		return
	}

	listW := body.W
	previewW := 0
	if body.W >= 44 {
		listW = max(20, body.W*52/100)
		previewW = body.W - listW - 1
	}

	for i, item := range showcaseFiles {
		rowY := body.Y + i
		if rowY >= body.Y+body.H {
			break
		}
		mark := "  "
		if f.marked[i] {
			mark = "● "
		}
		icon := "📄 "
		if item.dir {
			icon = "📁 "
		}
		label := mark + icon + item.name
		if i == f.cursor {
			s.FillRect(render.Rect{X: body.X, Y: rowY, W: listW, H: 1}, ' ', pal.Text, selBG, 0)
			s.SetCell(body.X, rowY, vt.Cell{Rune: '▌', FG: selFG, BG: selBG, Width: 1})
			s.DrawTruncated(body.X+2, rowY, listW-2, label, pal.Text, selBG, vt.AttrBold)
		} else {
			fg := pal.TextDim
			if f.marked[i] {
				fg = pal.Emerald
			}
			s.DrawTruncated(body.X+2, rowY, listW-2, label, fg, pal.Bg, 0)
		}
	}

	if previewW >= 16 {
		px := body.X + listW
		s.DrawVLine(px, body.Y, body.H, pal.Border, pal.Bg)
		cur := showcaseFiles[f.cursor]
		s.DrawTruncated(px+2, body.Y, previewW-2, cur.name+" ("+cur.size+")", pal.Cyan, pal.Bg, vt.AttrBold)
		if body.H >= 2 {
			s.DrawTruncated(px+2, body.Y+1, previewW-2, cur.summary, pal.TextDim, pal.Bg, vt.AttrItalic)
		}
		if body.H >= 3 {
			s.DrawTruncated(px+2, body.Y+2, previewW-2, cur.preview, pal.Text, pal.Bg, 0)
		}
	}
}

func (f *filePickerShowcase) drawGrid(s *render.Screen, body render.Rect, pal render.Palette, selFG, selBG vt.Color) {
	cols := min(3, max(1, body.W/18))
	colW := max(12, body.W/cols)
	for i, item := range showcaseFiles {
		col := i % cols
		row := i / cols
		cy := body.Y + row*2
		if cy >= body.Y+body.H-1 {
			break
		}
		cx := body.X + col*colW
		cw := min(colW-1, body.X+body.W-cx)
		if cw <= 2 {
			continue
		}
		bg, fg := pal.Surface, pal.TextDim
		if i == f.cursor {
			bg, fg = selBG, pal.Text
		}
		s.FillRect(render.Rect{X: cx, Y: cy, W: cw, H: 1}, ' ', fg, bg, 0)
		prefix := "  "
		if f.marked[i] {
			prefix = "● "
		}
		if i == f.cursor {
			s.SetCell(cx, cy, vt.Cell{Rune: '▌', FG: selFG, BG: bg, Width: 1})
		}
		s.DrawTruncated(cx+2, cy, cw-2, prefix+item.name, fg, bg, vt.AttrBold)
	}
	cur := showcaseFiles[f.cursor]
	s.DrawTruncated(body.X, body.Y+body.H-1, body.W, "Preview: "+cur.name+" — "+cur.preview, pal.Cyan, pal.Bg, 0)
}
