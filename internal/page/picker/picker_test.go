package picker

import (
	"reflect"
	"testing"

	"bright/internal/page"
)

type snap struct {
	page.Snapshot
	mode string
}

func (s snap) FilterMode() string { return s.mode }

func open(ask Ask) (*Page, func(mode string, s page.Snapshot, names ...string) []page.Effect) {
	spec := Spec(ask)
	p := spec.New().(*Page)
	return p, func(mode string, s page.Snapshot, names ...string) (out []page.Effect) {
		for _, name := range names {
			for _, k := range spec.Keys {
				if k.Name == name && k.Mode == mode {
					out = append(out, p.Do(k.Intent, s)...)
				}
			}
		}
		return out
	}
}

func TestFilterAndConfirm(t *testing.T) {
	items := []Item{
		{ID: "t1", Label: "Alpha Task"},
		{ID: "t2", Label: "Beta Bug"},
		{ID: "t3", Label: "Gamma Build"},
	}
	p, press := open(Ask{Title: "Pick", Items: items, Insert: true})
	s := snap{mode: "fuzzy"}

	for _, r := range "bb" {
		p.Do(page.Type{Rune: r}, s)
	}
	if got := p.Filtered(s); len(got) != 1 || got[0].ID != "t2" {
		t.Fatalf("fuzzy filter got %+v", got)
	}
	if got := press("insert", s, "enter"); !reflect.DeepEqual(got, []page.Effect{page.Result{Value: Picked{items[1]}}}) {
		t.Fatalf("confirm gave %+v", got)
	}
}

func TestDrillAndBack(t *testing.T) {
	items := []Item{{ID: "doc", Label: "Documents"}}
	p, press := open(Ask{Title: "Nouns", Items: items, CanDrill: true, HasParent: true, Insert: true})
	press("insert", nil, "esc")
	if p.Facts(nil).Editing {
		t.Fatal("esc should leave insert mode")
	}
	if got := p.Do(page.Column{Step: 1}, nil); !reflect.DeepEqual(got, []page.Effect{page.Result{Value: Drilled{Item: items[0], Insert: false}}}) {
		t.Fatalf("l gave %+v", got)
	}
	wantBack := []page.Effect{page.Close{}, page.Result{Value: Back{}}}
	if got := p.Do(page.Column{Step: -1}, nil); !reflect.DeepEqual(got, wantBack) {
		t.Fatalf("h gave %+v", got)
	}
}

func TestCreateAndEmptyConfirm(t *testing.T) {
	p, press := open(Ask{Title: "Tasks", Items: []Item{{ID: "t1", Label: "One"}}, Insert: true, CreateKinds: []string{"task"}})
	for _, r := range "new item" {
		p.Do(page.Type{Rune: r}, nil)
	}
	if got := press("insert", nil, "enter"); got != nil {
		t.Fatalf("empty confirm should do nothing, got %+v", got)
	}
	want := []page.Effect{page.Result{Value: Create{Query: "new item", Kinds: []string{"task"}, Insert: true}}}
	if got := press("insert", nil, "ctrl+s"); !reflect.DeepEqual(got, want) {
		t.Fatalf("ctrl+s gave %+v", got)
	}
}
