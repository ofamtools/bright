package custom

import (
	"iter"
	"slices"
	"strings"
	"testing"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
)

type data struct {
	page.Snapshot
	pages map[string]domain.Record
	tasks []domain.Record
	runs  []domain.Record
}

func (d data) Record(ref domain.Ref) (domain.Record, bool) {
	rec, ok := d.pages[ref.ID]
	return rec, ok && ref.Kind == rec.Kind
}
func (d data) Latest(kind string, limit int) []domain.Record {
	return d.tasks[:min(limit, len(d.tasks))]
}
func (d data) TaskTitle(id string) string { return id }

func (d data) Records(string) iter.Seq[domain.Record] { return slices.Values(d.runs) }
func (d data) Schemas() []domain.NounSchema           { return nil }
func (d data) Now() time.Time                         { return time.Time{} }
func (d data) Steps(domain.Record) []page.Step {
	return []page.Step{{Name: "Wash"}, {Name: "Dry"}}
}
func (d data) Run(r domain.Record) page.RunInfo {
	return page.RunInfo{Results: []page.StepResult{{ID: "w", Name: "Wash", Status: "passed", Output: r.ID + " is clean", DurationMs: 61000}}}
}

func doc(id string, props map[string]any) domain.Record {
	props["title"] = "Page " + id
	return domain.Record{Kind: "page", ID: id, Props: props}
}

func TestScrollStaysInTheTextAndResetsForAnotherPage(t *testing.T) {
	long, short := doc("long", map[string]any{"body": strings.Repeat("word\n", 49) + "end"}), doc("short", map[string]any{"body": "one"})
	s := data{pages: map[string]domain.Record{"long": long, "short": short}}
	p := &Page{}
	if f := p.Facts(s); f.HasFocused || f.Cursor.RowHeight != 0 {
		t.Fatalf("nothing is open, got %+v", f)
	}
	p.Do(page.Show{Record: long}, s)
	p.Do(page.Settle{W: 80, H: 14}, s)
	if f := p.Facts(s); f.Focused.ID != "long" || f.Cursor.Size != 50 || f.Cursor.At != 0 {
		t.Fatalf("facts = %+v, want 50 lines from the top", f.Cursor)
	}
	p.Do(page.Select{Index: 49}, s)
	p.Do(page.Settle{W: 80, H: 14}, s)
	if at := p.Facts(s).Cursor.At; at != 40 { // 50 lines, 10 visible
		t.Fatalf("the last page starts at line %d, want 40", at)
	}

	before := *p
	screen := render.NewScreen(80, 14)
	p.Draw(page.Canvas{Screen: screen, Area: render.Rect{W: 80, H: 14}}, s)
	if *p != before {
		t.Fatal("Draw changed the page")
	}
	if got := string([]rune{screen.CellAt(2, 12).Rune, screen.CellAt(3, 12).Rune, screen.CellAt(4, 12).Rune}); got != "end" {
		t.Fatalf("last visible line = %q, want end", got)
	}

	p.Do(page.Show{Record: short}, s)
	if at := p.Facts(s).Cursor.At; at != 0 {
		t.Fatalf("another page opens at line %d, want 0", at)
	}
}

func TestBlocksPageListsLatestRecords(t *testing.T) {
	s := data{tasks: []domain.Record{
		{Kind: "task", ID: "1", Props: map[string]any{"title": "First", "status": "open"}},
		{Kind: "task", ID: "2", Props: map[string]any{"title": "Second"}},
	}}
	rec := doc("b", map[string]any{"pageKind": "blocks", "blocks": []any{
		map[string]any{"type": "checklist", "items": []any{map[string]any{"label": "Signed", "done": "on"}}},
		map[string]any{"type": "records", "kind": "task", "limit": 1.0},
	}})
	var text []string
	for _, l := range pageLines(rec, 60, render.Palette{}, s) {
		text = append(text, strings.TrimSpace(l.text))
	}
	if want := []string{"✓ Signed", "", "Live task records", "open         First", ""}; !slices.Equal(text, want) {
		t.Fatalf("lines = %q, want %q", text, want)
	}
}

func TestAPageShowsTheLastRunAndThePipelineOfIt(t *testing.T) {
	run := func(id, pipe string, at int64) domain.Record {
		return domain.Record{Kind: "run", ID: id, CreatedAt: time.Unix(at, 0), Props: map[string]any{"title": "Run " + id, "pipelineId": pipe}}
	}
	key := domain.Record{Kind: "binding", ID: "k", Props: map[string]any{"key": "L", "mode": "normal", "action": "pipeline.run", "label": "wash it", "args": map[string]any{"id": "laundry"}}}
	s := data{runs: []domain.Record{run("old", "laundry", 1), run("new", "laundry", 2), run("other", "garden", 3), key},
		pages: map[string]domain.Record{"laundry": {Kind: "pipeline", ID: "laundry", Props: map[string]any{"title": "Laundry"}}}}
	rec := doc("wash", map[string]any{"pageKind": "blocks", "blocks": []any{
		map[string]any{"type": "run", "pipelineId": "laundry"}, map[string]any{"type": "run", "pipelineId": "never"}, map[string]any{"type": "pipeline", "id": "laundry"},
	}})
	var got []string
	for _, l := range pageLines(rec, 60, render.Palette{}, s) {
		if l.text != "" {
			got = append(got, strings.Join(strings.Fields(l.text), " "))
		}
	}
	want := []string{"Run new", "1 ✓ Wash new is clean 1m 01s", "Run", "(it has not run yet)", "Laundry", "L wash it", "1 Wash", "2 Dry"}
	if !slices.Equal(got, want) {
		t.Errorf("the page has %q, want %q", got, want)
	}
}
