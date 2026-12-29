package data

import (
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

func TestDataExplorerQueryBuilderFiltersSortSavedQueriesAndSchema(t *testing.T) {
	s := newExplorerWorld()
	p := Spec().New().(*Page)
	p.Do(Table(), s)
	p.Do(page.Settle{W: 120, H: 24}, s)

	// 1. Add condition via Query Builder flow: field -> op -> value (priority < 5).
	fx := p.Do(page.Command{Name: "query_add_filter"}, s)
	if len(fx) != 1 {
		t.Fatalf("query_add_filter returned %#v", fx)
	}
	if _, ok := fx[0].(page.Pick); !ok {
		t.Fatalf("expected Pick for filter field, got %#v", fx[0])
	}
	p.Do(page.Command{Name: "query_pick_field", Arg: "priority"}, s)
	p.Do(page.Command{Name: "query_pick_op", Arg: "<"}, s)
	p.Do(page.Command{Name: "query_pick_value", Arg: "5"}, s)

	gotIDs := func() []string {
		recs := p.records(s)
		out := make([]string, len(recs))
		for i, r := range recs {
			out[i] = r.ID
		}
		return out
	}
	if ids := gotIDs(); !slices.Equal(ids, []string{"task-1", "task-2"}) {
		t.Fatalf("priority < 5 matched %v, want [task-1 task-2]", ids)
	}
	if f := p.Facts(s); f.Extra["queryFilters"] != "1" || f.Extra["queryMatch"] != "and" {
		t.Fatalf("Facts query metadata = %+v", f.Extra)
	}

	// Render frame and verify Query Bar renders clean filter chip (zero raw JSON).
	sc := render.NewScreen(120, 24)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 120, H: 24}, Palette: render.DefaultPalette(), Live: true}, s)
	txt := renderText(sc)
	if !strings.Contains(txt, "QUERY") || !strings.Contains(txt, "priority < 5") {
		t.Fatalf("expected Query Bar chip 'priority < 5':\n%s", txt)
	}

	// 2. Add second condition (status = done) -> AND matches only task-2; toggle OR -> matches task-1 & task-2.
	p.Do(page.Command{Name: "query_pick_field", Arg: "status"}, s)
	p.Do(page.Command{Name: "query_pick_op", Arg: "="}, s)
	p.Do(page.Command{Name: "query_pick_value", Arg: "done"}, s)
	if ids := gotIDs(); !slices.Equal(ids, []string{"task-2"}) {
		t.Fatalf("AND query matched %v, want [task-2]", ids)
	}
	p.Do(page.Command{Name: "query_menu_pick", Arg: queryMenuToggleMatch}, s)
	if ids := gotIDs(); !slices.Equal(ids, []string{"task-1", "task-2"}) {
		t.Fatalf("OR query matched %v, want [task-1 task-2]", ids)
	}

	// 3. Save query emits query.save Run effect with structured props.
	saveFx := p.Do(page.Command{Name: "query_save_submit", Arg: "Active Low Priority"}, s)
	if len(saveFx) != 1 {
		t.Fatalf("query_save_submit returned %#v", saveFx)
	}
	if run, ok := saveFx[0].(page.Run); !ok || run.Action != "query.save" || run.Args["targetKind"] != "task" {
		t.Fatalf("expected query.save Run effect, got %#v", saveFx[0])
	}

	// 4. Schema Inspector drawer displays noun properties and ad-hoc JSON props cleanly.
	p.Do(page.Command{Name: "query_menu_pick", Arg: queryMenuSchema}, s)
	if p.Facts(s).Extra["schemaOpen"] != "true" {
		t.Fatalf("expected schemaOpen=true")
	}
	sc2 := render.NewScreen(120, 24)
	p.Draw(page.Canvas{Screen: sc2, Area: render.Rect{W: 120, H: 24}, Palette: render.DefaultPalette(), Live: true}, s)
	txt2 := renderText(sc2)
	if !strings.Contains(txt2, "SCHEMA task") || !strings.Contains(txt2, "status[enum(") {
		t.Fatalf("expected Schema Inspector panel:\n%s", txt2)
	}

	// Keys that other actions already have on this page stay theirs (V: artifacts.browse; S, X: minor modes).
	for _, k := range Spec().Keys {
		if k.Name == "V" || k.Name == "S" || k.Name == "X" {
			t.Errorf("Data page takes %q from the action that has it", k.Name)
		}
	}

	// 5. Clear filters restores all 3 tasks.
	p.Do(page.Command{Name: "query_menu_pick", Arg: queryMenuClearAll}, s)
	if len(gotIDs()) != 3 {
		t.Fatalf("expected 3 tasks after clearing filters, got %v", gotIDs())
	}

	// 6. Formatted structured cell values never dump raw map/slice syntax.
	qRec := domain.Record{
		Kind: "query", ID: "q-1",
		Props: map[string]any{
			"conditions": []any{map[string]any{"field": "status", "op": "=", "value": "todo"}},
		},
	}
	if got := cellTextSingleLine(s, qRec, "conditions"); got != "status = todo" {
		t.Fatalf("query.conditions formatted as %q, want 'status = todo'", got)
	}
}
