package show

import (
	"iter"
	"slices"
	"testing"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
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

func (w *world) Epoch() int64 { return w.epoch }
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
