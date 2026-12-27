package presenter

import (
	"reflect"
	"testing"
)

var (
	_ ItemPresenter       = item{}
	_ ItemPresenter       = row{}
	_ CollectionPresenter = collection{}
	_ CollectionPresenter = group{}
	_ CompositePresenter  = group{}
	_ FormPresenter       = form{}
)

// What is behind a presenter stays behind it. The test of package views walks everything that a view gets.
func TestAPresenterShowsNoneOfItsFields(t *testing.T) {
	for _, x := range []reflect.Type{
		reflect.TypeFor[item](), reflect.TypeFor[row](), reflect.TypeFor[collection](), reflect.TypeFor[group](), reflect.TypeFor[form](),
	} {
		for i := range x.NumField() {
			if f := x.Field(i); f.IsExported() || f.Anonymous {
				t.Errorf("%v shows %s", x, f.Name)
			}
		}
	}
}

func TestTheContractsHaveTheirMethodsAndNoMore(t *testing.T) {
	for _, c := range []struct {
		is   reflect.Type
		want int
	}{
		{reflect.TypeFor[ItemPresenter](), 7}, {reflect.TypeFor[CollectionPresenter](), 9}, {reflect.TypeFor[FormPresenter](), 9},
		{reflect.TypeFor[CompositePresenter](), 2}, {reflect.TypeFor[Dataset](), 5},
	} {
		if got := c.is.NumMethod(); got != c.want {
			t.Errorf("%v has %d methods, want %d", c.is, got, c.want)
		}
	}
}
