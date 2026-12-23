package form

import (
	"reflect"
	"testing"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/picker"
)

func openForm(ask Ask) (*Page, func(mode string, names ...string) []page.Effect) {
	spec := Spec(ask)
	p := spec.New().(*Page)
	return p, func(mode string, names ...string) (out []page.Effect) {
		for _, name := range names {
			for _, k := range spec.Keys {
				if k.Name == name && k.Mode == mode {
					out = append(out, p.Do(k.Intent, nil)...)
				}
			}
		}
		return out
	}
}

func TestLiveFieldCommitsAndDraftValidation(t *testing.T) {
	p, press := openForm(Ask{
		Record: domain.Record{Kind: "task", ID: "t1", Props: map[string]any{"title": "Old"}},
		Fields: []Field{
			{Name: "title", Label: "Title", Type: domain.PropString, Value: "Old"},
			{Name: "done", Label: "Done", Type: domain.PropBool, Value: false},
		},
	})
	press("normal", "enter")
	if !p.Facts(nil).Editing {
		t.Fatal("enter on string field should start editing")
	}
	p.Do(page.Type{Rune: '!'}, nil)
	got := press("insert", "enter")
	want := []page.Effect{page.Result{Value: CommitField{Index: 0, Name: "title", Value: "Old!"}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("save edit gave %+v", got)
	}
	press("normal", "tab")
	got = press("normal", "space")
	want = []page.Effect{page.Result{Value: CommitField{Index: 1, Name: "done", Value: true}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("bool toggle gave %+v", got)
	}

	// Draft form validates required fields and integer types, and clears dependent refs.
	d, dpress := openForm(Ask{
		Draft: true,
		Fields: []Field{
			{Name: "kind", Label: "kind", Type: domain.PropRef, TargetKind: "noun", Value: "task"},
			{Name: "id", Label: "id", Type: domain.PropRef, TargetKind: "task", Value: "t1"},
			{Name: "count", Label: "count", Type: domain.PropInt, Value: "abc"},
		},
		Required: map[string]bool{"id": true},
		Depends:  map[string]string{"id": "kind"},
	})
	d.Do(SetField(0, "project"), nil)
	if fs := d.Fields(); fs[1].TargetKind != "project" || fs[1].Value != nil {
		t.Fatalf("changing kind did not clear dependent id: %+v", fs[1])
	}
	if eff := dpress("normal", "ctrl+s"); len(eff) != 1 || eff[0] != (page.Status{Text: "id is required", IsErr: true}) {
		t.Fatalf("missing required gave %+v", eff)
	}
	d.Do(SetField(1, "p1"), nil)
	if eff := dpress("normal", "ctrl+s"); len(eff) != 1 || eff[0] != (page.Status{Text: "count must be an integer", IsErr: true}) {
		t.Fatalf("invalid int gave %+v", eff)
	}
}

func TestDropdownSingleMultiAndInlineCreate(t *testing.T) {
	spec := DropdownSpec(DropdownAsk{
		Title:       "Tags",
		MultiSelect: true,
		AllowCreate: true,
		Items:       []picker.Item{{ID: "ops", Label: "#ops"}, {ID: "ui", Label: "#ui"}},
		Selected:    map[string]bool{"ops": true},
	})
	dd := spec.New().(*Dropdown)
	for _, r := range "newtag" {
		dd.Do(page.Type{Rune: r}, nil)
	}
	if eff := dd.Do(page.Command{Name: "confirm"}, nil); eff != nil {
		t.Fatalf("creating inline tag should keep dropdown open, got %+v", eff)
	}
	eff := dd.Do(page.Command{Name: "confirm"}, nil)
	want := []page.Effect{page.Close{}, page.Result{Value: DropdownConfirmed{Multi: true, Chosen: []string{"ops", "newtag"}}}}
	if !reflect.DeepEqual(eff, want) {
		t.Fatalf("multi confirm gave %+v", eff)
	}
}
