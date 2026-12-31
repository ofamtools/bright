package show

import (
	"flag"
	"fmt"
	"iter"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// The golden file was written by the Go drawing that the record.show view replaced. Do not
// update it to make a change pass: it is what "the old look" means.
var updateLook = flag.Bool("update-look", false, "rewrite testdata/record_show.golden")

type lookWorld struct{ *world }

func (w lookWorld) Flag(setting string, fallback bool) bool {
	switch setting {
	case "ui.action_badges", "ui.show_rel_graph", "ui.show_rel_inherit":
		return false
	}
	return w.world.Flag(setting, fallback)
}

func (w lookWorld) Schemas() []domain.NounSchema {
	return []domain.NounSchema{
		{Kind: "task", Plural: "tasks", Properties: []domain.PropertySpec{
			{Name: "title", Type: domain.PropString},
			{Name: "status", Type: domain.PropEnum},
			{Name: "priority", Type: domain.PropEnum},
			{Name: "projectId", Type: domain.PropRef, TargetKind: "project"},
		}},
		{Kind: "document", Plural: "documents"},
	}
}

func (w lookWorld) Records(kind string) iter.Seq[domain.Record] {
	if kind == "tag" {
		return slices.Values([]domain.Record{{Kind: "tag", ID: "tg1", Props: map[string]any{"name": "urgent", "color": "rose"}}})
	}
	return slices.Values([]domain.Record(nil))
}

func (w lookWorld) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return []domain.DotSpec{
		{Ref: domain.Ref{Kind: "pane", ID: "p1"}, Kind: "pane", Glyph: "▣", Color: "emerald", Status: "running", Label: "Agent"},
		{Ref: domain.Ref{Kind: "document", ID: "d1"}, Kind: "document", Glyph: "▤", Color: "blue", Label: "Spec Doc"},
	}, render.DotRenderOptions{FocusIdx: -1, Style: domain.DotStyleBlocks}
}

func lookFixture() (*world, domain.Record) {
	task := domain.Record{Kind: "task", ID: "t1", Props: map[string]any{
		"title": "Root Task", "status": "in_progress", "priority": "p1", "projectId": "pr1",
		"parentId": "t0", "paneId": "p1", "notes": "", "estimate": 3, "tags": []any{"urgent", "ui"},
	}}
	doc := domain.Record{Kind: "document", ID: "d1", Props: map[string]any{"title": "Spec Doc", "status": "review"}}
	doc2 := domain.Record{Kind: "document", ID: "d2", Props: map[string]any{"title": "A much longer document title that will not fit in the column it is given on a narrow screen"}}
	sub := domain.Record{Kind: "task", ID: "t3", Props: map[string]any{"title": "Child Task", "priority": "p0"}}
	peer := domain.Record{Kind: "task", ID: "t2", Props: map[string]any{"title": "Peer Task"}}
	proj := domain.Record{Kind: "project", ID: "pr1", Props: map[string]any{"title": "Mabuchii", "icon": "✦", "color": "violet"}}
	at := time.Date(2026, 12, 20, 9, 30, 0, 0, time.UTC)
	hist := []domain.ChangeSet{
		{Seq: 9, Timestamp: at, Ref: task.Ref(), EventKind: "record.updated", Changes: []domain.FieldChange{{Field: "status"}, {Field: "priority"}}},
		{Seq: 8, Timestamp: at, Ref: task.Ref(), EventKind: "record.updated", Summary: "retitled", Undone: true},
		{Seq: 7, Timestamp: at, Ref: task.Ref(), EventKind: "record.created", Summary: "created"},
	}
	w := &world{
		epoch:  1,
		twoHop: true,
		graphs: map[domain.Ref]page.Graph{task.Ref(): {
			Root: task,
			Direct: []page.Neighbor{
				{Record: doc, Direction: "out", Edge: "references"},
				{Record: sub, Direction: "in", Edge: "parentId"},
				{Record: doc2, Direction: "in", Edge: "mentions"},
			},
			Indirect: []page.Neighbor{{Record: peer, ViaRef: doc.Ref(), ViaLabel: "Spec Doc"}},
			History:  hist,
		}},
		labels:   map[domain.Ref]string{{Kind: "project", ID: "pr1"}: "Mabuchii", {Kind: "task", ID: "t0"}: "Parent Task"},
		projects: map[domain.Ref][]domain.Record{task.Ref(): {proj}},
	}
	return w, task
}

// dump is the screen as text, and under each line the colours and attributes of its cells.
func dump(scr *render.Screen, w, h int) string {
	var b strings.Builder
	for y := range h {
		var text, runs strings.Builder
		var last vt.Cell
		n := 0
		flush := func() {
			if n > 0 {
				fmt.Fprintf(&runs, " %x/%x/%x*%d", uint32(last.FG), uint32(last.BG), uint32(last.Attrs), n)
			}
		}
		for x := range w {
			c := scr.CellAt(x, y)
			if c.Width != 0 {
				text.WriteRune(max(c.Rune, ' '))
			}
			if n > 0 && (c.FG != last.FG || c.BG != last.BG || c.Attrs != last.Attrs) {
				flush()
				n = 0
			}
			last = c
			n++
		}
		flush()
		fmt.Fprintf(&b, "%s\n   %s\n", strings.TrimRight(text.String(), " "), runs.String())
	}
	return b.String()
}

func TestRecordShowKeepsTheOldLook(t *testing.T) {
	origLocal := time.Local
	time.Local = time.FixedZone("EST", -5*3600)
	t.Cleanup(func() { time.Local = origLocal })

	w, task := lookFixture()
	var got strings.Builder
	for _, tc := range []struct {
		name, cursor string
		w, h         int
	}{
		{"wide, cursor on a link", "link", 120, 40},
		{"narrow and short, cursor on the last row", "last", 64, 16},
		{"cursor on the first row", "first", 90, 30},
	} {
		p := Spec().New()
		p.Do(page.OpenRecord{Ref: task.Ref(), From: "tasks"}, lookWorld{w})
		switch tc.cursor {
		case "link":
			p.Do(page.Show{Record: domain.Record{Kind: "document", ID: "d1"}}, lookWorld{w})
		case "last":
			p.Do(page.Select{Index: p.Facts(lookWorld{w}).Cursor.Size - 1}, lookWorld{w})
		}
		p.Do(page.Settle{W: tc.w, H: tc.h}, lookWorld{w})
		scr := render.NewScreen(tc.w, tc.h)
		pal := render.DefaultPalette()
		scr.BeginFrame(pal.Bg)
		p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: tc.w, H: tc.h}, Palette: pal, Live: true}, lookWorld{w})
		f := p.Facts(lookWorld{w})
		fmt.Fprintf(&got, "== %s (%dx%d) cursor %d/%d focused %s\n%s", tc.name, tc.w, tc.h, f.Cursor.At, f.Cursor.Size, f.Focused.Ref(), dump(scr, tc.w, tc.h))
	}
	const golden = "testdata/record_show.golden"
	if *updateLook {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(golden, []byte(got.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if got.String() != string(want) {
		gl, wl := strings.Split(got.String(), "\n"), strings.Split(string(want), "\n")
		for i := range min(len(gl), len(wl)) {
			if gl[i] != wl[i] {
				t.Fatalf("line %d differs from the old look\n got: %s\nwant: %s", i+1, gl[i], wl[i])
			}
		}
		t.Fatalf("got %d lines, the old look has %d", len(gl), len(wl))
	}
}

// reads counts what a page asks the Snapshot for.
type reads struct {
	lookWorld
	n *int
}

func (r reads) Schemas() []domain.NounSchema { *r.n++; return r.lookWorld.Schemas() }
func (r reads) Style(kind string) (string, string) {
	*r.n++
	return r.lookWorld.Style(kind)
}
func (r reads) Label(ref domain.Ref) string             { *r.n++; return r.lookWorld.Label(ref) }
func (r reads) Projects(ref domain.Ref) []domain.Record { *r.n++; return r.lookWorld.Projects(ref) }
func (r reads) Graph(ref domain.Ref, d int) page.Graph  { *r.n++; return r.lookWorld.Graph(ref, d) }
func (r reads) Records(kind string) iter.Seq[domain.Record] {
	*r.n++
	return r.lookWorld.Records(kind)
}

// The view is bound when the record opens. Drawing it again, at any size, reads no records.
func TestDrawReadsNoRecords(t *testing.T) {
	w, task := lookFixture()
	n := 0
	s := reads{lookWorld{w}, &n}
	p := Spec().New()
	p.Do(page.OpenRecord{Ref: task.Ref(), From: "tasks"}, s)
	if n == 0 {
		t.Fatal("opening the record read nothing")
	}
	n = 0
	for _, size := range []render.Rect{{W: 120, H: 40}, {W: 60, H: 20}} {
		p.Do(page.Settle{W: size.W, H: size.H}, s)
		p.Draw(page.Canvas{Screen: render.NewScreen(size.W, size.H), Area: size, Palette: render.DefaultPalette(), Live: true}, s)
	}
	if n != 0 {
		t.Fatalf("settling and drawing read records %d times, want 0", n)
	}
}
