// Package declarative hosts a page whose look is a view record. The page says what there is to show, as
// lines of named values, and what its own commands do. The host keeps where the owner is, scrolls, folds,
// comes back after an update, and draws: it binds the record to presenters, lays it out and blits the cells.
package declarative

import (
	"encoding/json"
	"slices"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/list"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/fb"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/renderer"
	"ofam.dev/o-tui/value"
	"ofam.dev/o-tui/views"
)

// Rows is the name that the lines of a page have in its view.
const Rows = "rows"

// Reading is what a page has to show. Values is asked for each picture, since words such as "3m ago" change
// with time alone.
type Reading struct {
	Values func() []value.Field // of the page as a whole
	Lines  []Line
	Away   bool      // the keys go to another part of the page
	Pins   int       // for a Spec with Tall: so many lines that hold the one with the cursor stay in sight
	Wake   time.Time // when the picture changes by itself
}

// Arrange makes the presenter of the lines: presenter.NewList, NewTable or NewOutline.
type Arrange func(value.Loaded[presenter.Dataset], value.RegionState, presenter.Shape) presenter.CollectionPresenter

// Spec is what a page hands to its host.
type Spec struct {
	View    []byte // a views.ViewRecord
	Arrange Arrange
	// HeadingLines, Gap, Sticky and Outline shape the lines. Sections come from the lines themselves.
	HeadingLines, Gap int
	Sticky            bool
	Outline           presenter.OutlineRules
	MinW, MinH        int  // a smaller page has the value "small" and does not scroll
	Chrome            int  // lines around the list, for the motions that go by a page
	Tall              bool // lines may be higher than the view, which scrolls through them
	Margin            bool // keep rows in sight around the cursor, as the setting says
	Stays             bool // the cursor stays at its number when rows come and go, and not on its row
	// Stamp changes when Read would answer differently. Without it the page is read at each step.
	Stamp func(page.Snapshot) string
	Read  func(page.Snapshot) Reading
	// Do is asked first. The host does the rest unless it answers true.
	Do       func(page.Intent, page.Snapshot) ([]page.Effect, bool)
	Painters map[string]Painter // what Go still draws, by the name of its canvas
	Moved    func()             // the cursor went to another row
	Scope    string             // where a click belongs: "modal" inside a dialog, or else the page
}

// Host is the state of one page.
type Host struct {
	spec    Spec
	views   views.Views
	view    views.Template
	draw    renderer.Renderer
	reading Reading
	data    lines
	stamp   string
	read    bool
	rows    presenter.CollectionPresenter
	state   value.RegionState
	size    value.Size
	margin  int
	pastEnd bool
	fitted  fit      // at the last settle
	stay    int      // for a Spec with Stays: where the cursor was put, also while there are fewer rows
	resting bool     // the picture that is drawn now is not live
	viewEnd int      // the row after the last one in sight
	room    struct { // the lines that the view leaves for the list; 0 is not known
		of    value.Size
		lines int
	}
	palette render.Palette
	theme   value.Theme
}

// New reads the view of a page. A mistake in it is a mistake in the program, which a test of the page finds.
func New(spec Spec) *Host {
	h := &Host{spec: spec, views: views.New(), draw: renderer.New()}
	var rec views.ViewRecord
	if err := json.Unmarshal(spec.View, &rec); err != nil {
		panic("the view of a page: " + err.Error())
	}
	rec.Root = expandComponents(rec.Root)
	source := func(views.SourceInput) value.Loaded[presenter.Dataset] { return h.data.loaded() }
	if err := h.views.RegisterSource(views.SourceSpec{Name: Rows}, source); err != nil {
		panic(err.Error())
	}
	var wrong []views.Problem
	if h.view, wrong = h.views.Compile(rec); len(wrong) > 0 {
		panic(wrong[0].String())
	}
	h.build()
	return h
}

// WakeAt is for page.Waker.
func (h *Host) WakeAt() time.Time { return h.reading.Wake }

// Size is what the page had to draw on at its last Settle.
func (h *Host) Size() (w, hi int) { return h.size.W, h.size.H }

// build presents the lines again, after they or the state changed.
func (h *Host) build() {
	was := h.state.Cursor
	if h.spec.Stays {
		h.state.Cursor, h.state.At = "", h.stay
	}
	h.arrange()
	if h.state.Cursor != was {
		h.changed()
	}
}

func (h *Host) arrange() {
	h.room.lines = 0
	pins := h.reading.Pins
	if h.resting {
		pins = 0
	}
	shape := presenter.Shape{
		Lines: "lines", Group: "section", Heading: "heading", HeadingLines: h.spec.HeadingLines, Gap: h.spec.Gap, Sticky: h.spec.Sticky, Scrolloff: h.margin, ScrollPastEnd: h.pastEnd, Outline: h.spec.Outline,
		Tall: presenter.TallRows{
			On: h.spec.Tall, Above: "above", Below: "below", Active: "active", Caret: "caret", Away: h.reading.Away || h.resting, Pins: pins,
		},
	}
	h.take(h.spec.Arrange(h.data.loaded(), h.state, shape))
}

func (h *Host) take(next presenter.CollectionPresenter) { h.rows, h.state = next, next.State() }

func (h *Host) moved() {
	h.stay = h.state.At
	h.changed()
}

func (h *Host) changed() {
	h.room.lines = 0
	if h.spec.Moved != nil {
		h.spec.Moved()
	}
}

// Refresh reads the page again when something changed.
func (h *Host) Refresh(s page.Snapshot) {
	if s != nil {
		if pastEnd := s.Flag(domain.ScrollPastEndSetting, true); pastEnd != h.pastEnd {
			h.pastEnd = pastEnd
			if h.read {
				h.arrange()
			}
		}
	}
	stamp := ""
	if h.spec.Stamp != nil {
		if stamp = h.spec.Stamp(s); stamp != "" && h.read && stamp == h.stamp {
			return
		}
	}
	h.reading = h.spec.Read(s)
	h.data, h.stamp, h.read = linesOf(h.reading.Lines), stamp, true
	h.build()
}

// Current is the number of the line with the cursor, among those of the last Reading.
func (h *Host) Current() (int, bool) {
	if h.rows.Count() == 0 {
		return 0, false
	}
	return h.data.index(string(h.state.Cursor))
}

// At is the number of the row with the cursor, among those that are listed, and Select changes it.
func (h *Host) At() int { return h.rows.State().At }

func (h *Host) Select(row int) {
	h.state.Cursor, h.state.At = "", max(0, row)
	h.arrange()
	h.moved()
}

// Listed are the numbers of the lines that show, whether in sight or not.
func (h *Host) Listed() []int {
	_, items := h.rows.Window(1 << 30)
	out := make([]int, len(items))
	for i, it := range items {
		out[i], _ = h.data.index(it.Ref().ID)
	}
	return out
}

// Open says whether the lines below one show, and SetOpen changes that.
func (h *Host) Open(key string) bool {
	return slices.Contains(h.state.Folded, value.NodeID(key)) == h.spec.Outline.Closed
}

// Folded are the lines that were opened, or closed when all are open at first.
func (h *Host) Folded() (out []string) {
	for _, key := range h.state.Folded {
		out = append(out, string(key))
	}
	slices.Sort(out)
	return out
}

func (h *Host) SetOpen(key string, open bool) {
	if h.Open(key) == open {
		return
	}
	next, _, _ := h.rows.Transition(value.UIMotion{Kind: value.MotionFold, To: refOf(key)})
	h.take(next)
	h.read = false // a page may read other lines now
}

// Focus puts the cursor on a line, and is false when that is not listed.
func (h *Host) Focus(key string) bool {
	next, _, _ := h.rows.Transition(value.UIMotion{Kind: value.MotionTo, To: refOf(key)})
	h.take(next)
	h.moved()
	return h.state.Cursor == value.NodeID(key)
}

// Show reads the page again, with the cursor on a line that may be new. When it is not listed, the line
// inside is opened, for it may be in there.
func (h *Host) Show(key, inside string, s page.Snapshot) {
	at, try := h.state.At, func() bool {
		h.state.Cursor, h.read = value.NodeID(key), false
		h.Refresh(s)
		return h.rows.Count() > 0 && h.state.Cursor == value.NodeID(key)
	}
	if !try() {
		h.SetOpen(inside, true)
		h.state.At, h.stay = at, at
		try()
	}
}

// Reset goes to the first line, for a page that turns to something else. What was opened stays open.
func (h *Host) Reset() {
	h.state, h.read = value.RegionState{Folded: h.state.Folded}, false
	h.data, h.viewEnd, h.stay = lines{}, 0, 0
	h.build()
	h.moved()
}

func (h *Host) move(m value.UIMotion) {
	m.Kind = value.MotionMove
	if h.rows.Count() == 0 { // where it was does not count any more
		h.state.Cursor, h.state.At = "", 0
		h.arrange()
	}
	next, _, _ := h.rows.Transition(m)
	h.take(next)
	h.moved()
}

// Do is for page.Page.
func (h *Host) Do(in page.Intent, s page.Snapshot) []page.Effect {
	h.Refresh(s)
	var out []page.Effect
	done := false
	if h.spec.Do != nil {
		out, done = h.spec.Do(in, s)
	}
	if !done {
		out = append(out, h.step(in, s)...)
	}
	h.Refresh(s)
	h.settle()
	return out
}

func (h *Host) step(in page.Intent, s page.Snapshot) (out []page.Effect) {
	switch in := in.(type) {
	case page.Settle:
		h.size = value.Size{W: in.W, H: in.H}
		changed := false
		if s != nil {
			if pastEnd := s.Flag(domain.ScrollPastEndSetting, true); pastEnd != h.pastEnd {
				h.pastEnd = pastEnd
				changed = true
			}
		}
		if m := max(0, in.Scrolloff); m != h.margin {
			h.margin = m
			changed = true
		}
		if changed {
			h.build()
		}
	case page.Select:
		h.move(value.UIMotion{By: in.Index - h.state.At, Name: "lines", Height: h.scrolls()})
	case page.Wheel:
		h.move(value.UIMotion{By: in.Delta, Name: "wheel", Height: h.wheelHeight()})
	case page.JumpRoot:
		h.move(value.UIMotion{By: in.Delta, Name: "section"})
	case page.Click:
		h.move(value.UIMotion{By: in.Index - h.state.At})
		if in.Double {
			out, _ = h.spec.Do(page.Command{Name: "open"}, s)
		}
	}
	return out
}

// wheelHeight is the list height used for wheel scrolling past the end.
func (h *Host) wheelHeight() int {
	if h.small(h.size) || h.size == (value.Size{}) {
		return 0
	}
	return h.listHeight(h.size)
}

// ScrollTop positions the first visible row directly (used by line-viewport hosts such as runs output).
func (h *Host) ScrollTop(top int) {
	if h.rows.Count() == 0 {
		return
	}
	top = max(0, min(top, h.rows.Count()-1))
	h.state.Top, h.state.At, h.state.Cursor = top, top, ""
	h.arrange()
	h.settle()
}

// scrolls is the height to scroll in while the cursor moves. Only tall lines need it then.
func (h *Host) scrolls() int {
	if !h.spec.Tall || h.small(h.size) || h.size == (value.Size{}) {
		return 0
	}
	return h.listHeight(h.size)
}

func (h *Host) small(size value.Size) bool { return size.W < h.spec.MinW || size.H < h.spec.MinH }

// fit is the room of a list and its rows.
type fit struct{ lines, rows int }

// settle scrolls until the cursor is in sight.
func (h *Host) settle() {
	if h.small(h.size) {
		return
	}
	height := h.listHeight(h.size)
	if now := (fit{height, h.rows.Count()}); now != h.fitted {
		// Refit on resize or growth. Removing rows alone must not pull a
		// scrolled viewport back up just to fill space below the last row.
		refit := now.lines != h.fitted.lines || now.rows > h.fitted.rows
		h.fitted = now
		if h.pastEnd && refit {
			h.pastEnd = false
			h.arrange()
			next, _, _ := h.rows.Transition(value.UIMotion{Kind: value.MotionMove, Height: height})
			h.take(next)
			h.pastEnd = true
			h.arrange()
		}
	}
	next, _, _ := h.rows.Transition(value.UIMotion{Kind: value.MotionMove, Height: height})
	h.take(next)
	h.stay = h.state.At
	win, _ := h.rows.Window(height)
	h.viewEnd = win.Total - win.After
}

// Facts is what the shell asks, with the cursor and the record in focus. A page adds its own.
func (h *Host) Facts(s page.Snapshot) page.Facts {
	if h.spec.Stamp == nil {
		h.Refresh(s)
	}
	n := h.rows.Count()
	c := page.Cursor{Size: n, Chrome: h.spec.Chrome, RowHeight: 1, HasViewport: true, InHistory: true}
	if n > 0 {
		c.At, c.ViewTop = h.state.At, min(h.state.Top, n-1)
		if c.ViewBottom = h.viewEnd - 1; h.viewEnd <= c.ViewTop || h.viewEnd > n {
			c.ViewBottom = n - 1
		}
	}
	f := page.Facts{Cursor: c}
	if i, ok := h.Current(); ok {
		f.Focused, f.HasFocused = h.data.record(i)
	}
	return f
}

// bind makes the tree for one picture. height is that of the list.
func (h *Host) bind(size value.Size, height int, live bool) views.ViewNode {
	fields := []value.Field{{Name: "live", Value: value.BoolOf(live)}, {Name: "small", Value: value.BoolOf(h.small(size))}}
	if h.reading.Values != nil {
		fields = append(fields, h.reading.Values()...)
	}
	return h.views.Bind(h.view, views.BindInput{
		State:       value.StateSnapshot{Viewport: size},
		Item:        presenter.NewItem(value.Record{Fields: fields}, value.NounDef{}, nil, nil),
		Collections: map[string]presenter.CollectionPresenter{Rows: h.rows},
		Heights:     map[string]int{Rows: height},
	})
}

// listHeight asks the view how many lines it leaves for the list.
func (h *Host) listHeight(size value.Size) int {
	if h.room.lines > 0 && h.room.of == size {
		return h.room.lines
	}
	h.room.of, h.room.lines = size, 1
	tree := h.draw.Layout(h.bind(size, 0, true), value.Rect{W: size.W, H: size.H}, h.theme, "")
	for b := range tree.Boxes() {
		if b.Kind == views.Scroll {
			h.room.lines = max(1, b.Rect.H)
		}
	}
	h.forget()
	return h.room.lines
}

// Draw is for page.Page.
func (h *Host) Draw(c page.Canvas, s page.Snapshot) {
	area := value.Rect{X: c.Area.X, Y: c.Area.Y, W: c.Area.W, H: c.Area.H}
	fresh := h.size == (value.Size{})
	if fresh {
		h.size = area.Size()
	}
	if h.spec.Stamp == nil {
		h.Refresh(s)
	}
	if fresh {
		h.settle()
	}
	if !c.Live { // no row is active while the keys go to something over the page
		h.resting = true
		h.arrange()
		defer func() { h.resting = false; h.arrange() }()
	}
	if h.theme.ID == "" || h.palette != c.Palette {
		h.palette, h.theme = c.Palette, themeOf(c.Palette)
	}
	height := h.listHeight(area.Size())
	tree := h.draw.Layout(h.bind(area.Size(), height, c.Live), area, h.theme, "")
	h.colorsFor(tree.Tones())
	screen := fb.On(c.Screen.Core())
	screen.Blit(area, h.draw.Paint(tree, area, h.theme, ""))
	for layer := 1; layer < tree.Layers(); layer++ {
		at, grid := h.draw.PaintLayer(tree, layer, h.theme, "")
		screen.BlitLayer(layer, at, grid)
	}
	h.tellScreen(c, s, tree, height)
	h.forget()
}

// forget gives the memory of the last tree back for the next one.
func (h *Host) forget() {
	views.Reuse(h.views)
	renderer.Reuse(h.draw)
}

// Area is where a canvas of the view stands on a page of the size of the last Settle.
func (h *Host) Area(canvas string) (at value.Rect, ok bool) {
	tree := h.draw.Layout(h.bind(h.size, 0, true), value.Rect{W: h.size.W, H: h.size.H}, h.theme, "")
	for b := range tree.Boxes() {
		if b.Canvas == canvas {
			at, ok = b.Rect, true
		}
	}
	h.forget()
	return at, ok
}

// Place is where the cursor is, and Return goes there again.
func (h *Host) Place(s page.Snapshot) list.Kept {
	h.Refresh(s)
	row := list.Kept{At: h.state.At, Top: h.state.Top}
	if h.rows.Count() > 0 {
		row.ID = string(h.state.Cursor)
	}
	return row
}

func (h *Host) Return(to list.Kept, s page.Snapshot) {
	h.read = false
	h.Refresh(s)
	h.state.At = max(0, to.At)
	if to.ID != "" && h.data.has(to.ID) {
		h.state.Cursor = value.NodeID(to.ID)
	} else {
		h.state.Cursor = ""
	}
	at := h.state.At
	h.viewEnd = 0
	h.arrange()
	h.state.Top = max(0, to.Top)
	if to.ID != "" && string(h.state.Cursor) == to.ID {
		h.state.Top = max(0, h.state.Top+h.state.At-at)
	}
	h.arrange()
	h.stay = h.state.At
}

// Keep is for page.Keeper, with what the page itself wants to find again.
func (h *Host) Keep(s page.Snapshot, own ...value.Field) value.Fields {
	out := append(value.Fields{{Name: "row", Value: asValue(h.Place(s))}}, own...)
	if len(h.state.Folded) > 0 {
		var open []value.Field
		for _, key := range h.state.Folded {
			open = append(open, value.Field{Name: string(key), Value: value.BoolOf(true)})
		}
		out = append(out, value.Field{Name: "open", Value: value.ObjectOf(open...)})
	}
	return out
}

// Resume is for page.Keeper. The page has taken its own part already.
func (h *Host) Resume(raw json.RawMessage, s page.Snapshot) {
	var k struct {
		Row  list.Kept       `json:"row"`
		Open map[string]bool `json:"open"`
	}
	if !page.ReadKept(raw, &k) {
		return
	}
	for key, open := range k.Open {
		if open && !slices.Contains(h.state.Folded, value.NodeID(key)) {
			h.state.Folded = append(h.state.Folded, value.NodeID(key))
		}
	}
	slices.Sort(h.state.Folded)
	h.Return(k.Row, s)
}

// recordOf is the domain record behind a node, for the shell.
func (h *Host) recordOf(ref value.Ref) (domain.Record, bool) {
	if i, ok := h.data.index(ref.ID); ok {
		return h.data.record(i)
	}
	return domain.Record{}, false
}

// Record is what a line of the last Reading stands for.
func (h *Host) Record(line int) domain.Record {
	rec, _ := h.data.record(line)
	return rec
}

// asValue is a small struct as its JSON says.
func asValue(kept list.Kept) (out value.FieldValue) {
	raw, err := json.Marshal(kept)
	if err == nil {
		_ = out.UnmarshalJSON(raw) // it was made just now
	}
	return out
}
