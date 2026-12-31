package show

import (
	"iter"
	"slices"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

type world struct {
	page.Snapshot
	epoch    int64
	twoHop   bool
	graphs   map[domain.Ref]page.Graph
	calls    int
	labels   map[domain.Ref]string
	projects map[domain.Ref][]domain.Record
}

func (w *world) Epoch() int64   { return w.epoch }
func (w *world) Version() int64 { return w.epoch }
func (w *world) Now() time.Time { return time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC) }
func (w *world) Flag(setting string, fallback bool) bool {
	if setting == "ui.show_2hop" {
		return w.twoHop
	}
	return fallback
}
func (w *world) Schemas() []domain.NounSchema {
	return []domain.NounSchema{{Kind: "task", Plural: "tasks"}, {Kind: "document", Plural: "documents"}}
}
func (w *world) Style(string) (string, string) { return "◆", "cyan" }
func (w *world) Label(ref domain.Ref) string {
	if l := w.labels[ref]; l != "" {
		return l
	}
	return ref.ID
}
func (w *world) Projects(ref domain.Ref) []domain.Record { return w.projects[ref] }
func (w *world) Records(string) iter.Seq[domain.Record]  { return slices.Values([]domain.Record(nil)) }
func (w *world) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return nil, render.DotRenderOptions{FocusIdx: -1}
}
func (w *world) FocusedDot() (domain.DotSpec, bool) { return domain.DotSpec{}, false }

func (w *world) Graph(ref domain.Ref, depth int) page.Graph {
	w.calls++
	g := w.graphs[ref]
	if depth < 2 {
		g.Indirect = nil
	}
	return g
}

func TestShowDrillPopAndCache(t *testing.T) {
	task := domain.Record{Kind: "task", ID: "t1", Props: map[string]any{"title": "Root Task"}}
	doc := domain.Record{Kind: "document", ID: "d1", Props: map[string]any{"title": "Spec Doc"}}
	peer := domain.Record{Kind: "task", ID: "t2", Props: map[string]any{"title": "Peer Task"}}
	cs := domain.ChangeSet{Seq: 7, Ref: task.Ref(), EventKind: "record.updated", Summary: "title"}

	w := &world{
		epoch:  1,
		twoHop: true,
		graphs: map[domain.Ref]page.Graph{
			task.Ref(): {
				Root:    task,
				Direct:  []page.Neighbor{{Record: doc, Direction: "out", Edge: "references"}},
				History: []domain.ChangeSet{cs},
			},
			doc.Ref(): {
				Root:     doc,
				Direct:   []page.Neighbor{{Record: task, Direction: "in", Edge: "references"}},
				Indirect: []page.Neighbor{{Record: peer, ViaRef: task.Ref(), ViaLabel: "Root Task"}},
			},
		},
		labels: map[domain.Ref]string{task.Ref(): "Root Task", doc.Ref(): "Spec Doc"},
	}

	p := Spec().New()
	eff := p.Do(page.OpenRecord{Ref: task.Ref(), From: "tasks"}, w)
	if len(eff) != 1 {
		t.Fatalf("open effects = %#v, want status", eff)
	}
	if w.calls != 1 {
		t.Fatalf("graph calls = %d, want 1", w.calls)
	}

	// Steady Facts + Settle + Draw must reuse cached graph with zero extra Graph calls.
	f := p.Facts(w)
	if f.Extra["refKind"] != "task" || f.Extra["refId"] != "t1" || f.Badge.Text != "◆ Root Task" {
		t.Fatalf("facts = %+v", f)
	}
	p.Do(page.Settle{W: 100, H: 30}, w)
	p.Draw(page.Canvas{Screen: render.NewScreen(100, 30), Area: render.Rect{W: 100, H: 30}, Palette: render.DefaultPalette(), Live: true}, w)
	if w.calls != 1 {
		t.Fatalf("steady frame queried graph: calls = %d, want 1", w.calls)
	}

	// Activating a plain property opens the record form.
	if got := p.Do(page.Command{Name: "activate"}, w); len(got) != 1 {
		t.Fatalf("activate prop = %#v, want Form{task}", got)
	} else if fm, ok := got[0].(page.Form); !ok || fm.Record.Ref() != task.Ref() {
		t.Fatalf("activate prop = %#v, want Form{task}", got[0])
	}

	// Selecting the direct relation row focuses doc and activating drills into doc.
	p.Do(page.Show{Record: doc}, w)
	if f = p.Facts(w); !f.HasFocused || f.Focused.Ref() != doc.Ref() {
		t.Fatalf("focused after Show(doc) = %+v", f)
	}
	p.Do(page.Command{Name: "activate"}, w)
	if f = p.Facts(w); f.Extra["refId"] != "d1" || f.Extra["stack"] != "1" || f.Extra["stackTop"] != "task:t1" {
		t.Fatalf("facts after drill = %+v", f)
	}

	// First back pops to task; second back returns to originating page without pushing history.
	p.Do(Pop(), w)
	if f = p.Facts(w); f.Extra["refId"] != "t1" || f.Extra["stack"] != "0" {
		t.Fatalf("facts after first back = %+v", f)
	}

	// Selecting the change set row and activating emits ShowChange.
	f = p.Facts(w)
	p.Do(page.Select{Index: f.Cursor.Size - 1}, w)
	if got := p.Do(page.Command{Name: "activate"}, w); len(got) != 1 {
		t.Fatalf("activate change set = %#v", got)
	} else if sc, ok := got[0].(page.ShowChange); !ok || sc.Change.Seq != 7 {
		t.Fatalf("activate change set = %#v, want ShowChange{Seq:7}", got[0])
	}

	// Pop with empty stack returns Back{Page: "tasks"}.
	got := p.Do(Pop(), w)
	if len(got) != 2 || got[0] != (page.Back{Page: "tasks"}) {
		t.Fatalf("pop at root = %#v, want Back{Page: tasks}", got)
	}
}

func TestShowViewportRangeAndJumpRootSections(t *testing.T) {
	task := domain.Record{
		Kind: "task",
		ID:   "t1",
		Props: map[string]any{
			"title":    "Root Task",
			"status":   "in_progress",
			"priority": "p1",
			"summary":  "Line A",
			"owner":    "alice",
			"branch":   "feat/nav",
			"notes":    "Extra note",
		},
	}
	var direct []page.Neighbor
	for i := range 10 {
		id := string(rune('a' + i))
		direct = append(direct, page.Neighbor{
			Record:    domain.Record{Kind: "document", ID: "d-" + id, Props: map[string]any{"title": "Doc " + id}},
			Direction: "out",
			Edge:      "references",
		})
	}
	var hist []domain.ChangeSet
	for i := range 6 {
		hist = append(hist, domain.ChangeSet{Seq: int64(i + 1), Ref: task.Ref(), EventKind: "record.updated", Summary: "edit"})
	}
	w := &world{
		epoch:  1,
		twoHop: true,
		graphs: map[domain.Ref]page.Graph{
			task.Ref(): {Root: task, Direct: direct, History: hist},
		},
	}

	p := Spec().New()
	p.Do(page.OpenRecord{Ref: task.Ref(), From: "tasks"}, w)
	f0 := p.Facts(w)
	if f0.Cursor.Size < 16 {
		t.Fatalf("expected many spots across sections, got %d", f0.Cursor.Size)
	}

	// Scroll to the last spot in a compact viewport and verify ViewTop/ViewBottom.
	p.Do(page.Select{Index: f0.Cursor.Size - 1}, w)
	p.Do(page.Settle{W: 80, H: 18}, w)
	f := p.Facts(w)
	if !f.Cursor.HasViewport || f.Cursor.ViewTop <= 0 || f.Cursor.ViewBottom != f0.Cursor.Size-1 || f.Cursor.ViewTop > f.Cursor.At {
		t.Fatalf("scrolled show viewport = (%d..%d at=%d has=%v)", f.Cursor.ViewTop, f.Cursor.ViewBottom, f.Cursor.At, f.Cursor.HasViewport)
	}

	// JumpRoot steps across section starts (Properties -> Relations -> History) and clamps.
	p.Do(page.Select{Index: 0}, w)
	p.Do(page.JumpRoot{Delta: 1}, w)
	sec1 := p.Facts(w).Cursor.At
	if sec1 <= 0 {
		t.Fatalf("} from spot 0 stayed at %d", sec1)
	}
	p.Do(page.JumpRoot{Delta: 1}, w)
	sec2 := p.Facts(w).Cursor.At
	if sec2 <= sec1 {
		t.Fatalf("second } went to %d, want > %d", sec2, sec1)
	}
	// From mid-section (sec1 + 2), { lands back on sec1.
	p.Do(page.Select{Index: sec1 + 2}, w)
	p.Do(page.JumpRoot{Delta: -1}, w)
	if got := p.Facts(w).Cursor.At; got != sec1 {
		t.Fatalf("{ from mid-section = %d, want %d", got, sec1)
	}
	// Count > 1 back to 0 and clamp at 0.
	p.Do(page.JumpRoot{Delta: -5}, w)
	if got := p.Facts(w).Cursor.At; got != 0 {
		t.Fatalf("5{ = %d, want 0", got)
	}
}

func TestClickSpotRowAndBackBreadcrumb(t *testing.T) {
	task := domain.Record{Kind: "task", ID: "t1", Props: map[string]any{"title": "Root Task", "status": "open"}}
	doc := domain.Record{Kind: "document", ID: "d1", Props: map[string]any{"title": "Spec Doc"}}
	w := &world{
		epoch:  1,
		twoHop: true,
		graphs: map[domain.Ref]page.Graph{
			task.Ref(): {
				Root:   task,
				Direct: []page.Neighbor{{Record: doc, Direction: "out", Edge: "references"}},
			},
		},
	}

	p := Spec().New()
	p.Do(page.OpenRecord{Ref: task.Ref(), From: "tasks"}, w)
	p.Do(page.Settle{W: 100, H: 30}, w)
	sc := render.NewScreen(100, 30)
	pal := render.DefaultPalette()
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 100, H: 30}, Palette: pal, Live: true}, w)

	var spotHit, crumbHit render.HitZone
	for y := range 30 {
		hz, ok := sc.HitAt(10, y)
		if !ok {
			continue
		}
		if hz.Kind == "crumb" && hz.ID == "back" {
			crumbHit = hz
		}
		if hz.Kind == "row" && hz.Index > 0 && spotHit.Kind == "" {
			spotHit = hz
		}
	}
	if spotHit.Kind != "row" || crumbHit.Kind != "crumb" {
		t.Fatalf("missing hits: spot=%+v crumb=%+v", spotHit, crumbHit)
	}

	p.Do(page.Click{Kind: spotHit.Kind, ID: spotHit.ID, Index: spotHit.Index}, w)
	if got := p.Facts(w).Cursor.At; got != spotHit.Index {
		t.Fatalf("after clicking spot %d: cursor=%d", spotHit.Index, got)
	}
	eff := p.Do(page.Click{Kind: crumbHit.Kind, ID: crumbHit.ID}, w)
	if len(eff) == 0 || eff[0] != (page.Back{Page: "tasks"}) {
		t.Fatalf("clicking back crumb = %#v, want Back{tasks}", eff)
	}
}

type viewAutoReadWorld struct {
	*world
	viewAutoRead bool
}

func (v viewAutoReadWorld) Flag(setting string, fallback bool) bool {
	if setting == domain.ViewAutoReadSetting {
		return v.viewAutoRead
	}
	return v.world.Flag(setting, fallback)
}

func TestShowAutoMarkReadAndOptOut(t *testing.T) {
	records := []domain.Record{
		{Kind: "turn", ID: "tr-1", Props: map[string]any{"title": "Turn", "unread": true}},
		{Kind: "comment", ID: "cm-1", Props: map[string]any{"title": "Comment", "unread": true}},
		{Kind: "page", ID: "pg-1", Props: map[string]any{"title": "Page", "unread": true}},
		{Kind: "agent_task", ID: "at-1", Props: map[string]any{"title": "Agent Task", "unread": true}},
		{Kind: "question", ID: "q-1", Props: map[string]any{"title": "Question", "status": "open", "unread": true}},
		{Kind: "decision", ID: "dec-1", Props: map[string]any{"title": "Decision", "status": "open", "unread": true}},
		{Kind: "slack_message", ID: "sl-1", Props: map[string]any{"title": "Slack", "unread": true}},
	}
	graphs := map[domain.Ref]page.Graph{}
	for _, r := range records {
		graphs[r.Ref()] = page.Graph{Root: r}
	}
	base := &world{epoch: 1, graphs: graphs}
	on := viewAutoReadWorld{world: base, viewAutoRead: true}
	off := viewAutoReadWorld{world: base, viewAutoRead: false}

	for _, r := range records {
		p := Spec().New()
		eff := p.Do(page.OpenRecord{Ref: r.Ref(), From: "focus"}, on)
		var patch *page.Patch
		for _, e := range eff {
			if pt, ok := e.(page.Patch); ok && pt.Ref == r.Ref() {
				patch = &pt
			}
		}
		if patch == nil || patch.Props["unread"] != false {
			t.Fatalf("Show(%s) missing unread=false patch, got %#v", r.Ref(), eff)
		}
		if (r.Kind == "page" || r.Kind == "decision") && patch.Props[domain.SeenAtProp] == nil {
			t.Errorf("Show(%s) should also set seenAt, got %#v", r.Ref(), patch.Props)
		}

		// Opt-out disables auto-mark-read.
		pOff := Spec().New()
		effOff := pOff.Do(page.OpenRecord{Ref: r.Ref(), From: "focus"}, off)
		for _, e := range effOff {
			if _, ok := e.(page.Patch); ok {
				t.Errorf("Show(%s) with ui.view_auto_read=false should emit no Patch, got %#v", r.Ref(), effOff)
			}
		}
	}
}

type dirtyWorld struct {
	*world
	dirty page.Dirty
}

func (d dirtyWorld) Dirty(domain.Ref) page.Dirty                { return d.dirty }
func (d dirtyWorld) Record(domain.Ref) (domain.Record, bool)    { return domain.Record{}, false }
func (d dirtyWorld) Search() string                             { return "" }
func (d dirtyWorld) Text(rec domain.Record, prop string) string { return rec.StringProp(prop) }
func (d dirtyWorld) Starred(domain.Record) bool                 { return false }
func (d dirtyWorld) FilterMode(kind string) domain.FilterModeSpec {
	return domain.ResolveFilterMode(domain.ApplicableFilterModes(nil, kind), "")
}

func TestShowChangedFileRowExposesFileRecord(t *testing.T) {
	wt := domain.Record{Kind: "worktree", ID: "w-1", Props: map[string]any{"title": "shop (main)", "path": "/repo/shop"}}
	src := domain.FileSource{Kind: domain.FilesDirty, ID: "w-1", Dir: "/repo/shop"}
	dw := dirtyWorld{
		world: &world{
			epoch:  1,
			graphs: map[domain.Ref]page.Graph{wt.Ref(): {Root: wt}},
		},
		dirty: page.Dirty{
			Stamp: 1,
			Trees: []domain.DirtyTree{{
				WorktreeID: "w-1", Branch: "main", Path: "/repo/shop",
				List: domain.NewFileList(src, []domain.ChangedFile{
					{Path: "pkg/cart.go", Letter: domain.LetterModified, Added: 3, Removed: 1},
				}, 1, nil),
			}},
		},
	}
	p := Spec().New()
	p.Do(page.Settle{W: 120, H: 36}, dw)
	p.Do(page.OpenRecord{Ref: wt.Ref(), From: "dirty"}, dw)

	n := p.Facts(dw).Cursor.Size
	found := false
	for i := range n {
		p.Do(page.Select{Index: i}, dw)
		if f := p.Facts(dw); f.Extra["file"] == "pkg/cart.go" {
			found = true
			if !f.HasFocused || f.Focused.Kind != "file" || f.Focused.StringProp("path") != "/repo/shop/pkg/cart.go" || f.Focused.StringProp("dirname") != "/repo/shop/pkg" || f.Focused.StringProp("gitStatus") != "M" {
				t.Fatalf("show changed-file row focused = %v (has=%v) props=%v", f.Focused.Ref(), f.HasFocused, f.Focused.Props)
			}
			break
		}
	}
	if !found {
		t.Fatal("changed-file row pkg/cart.go not found in Show page spots")
	}
}
