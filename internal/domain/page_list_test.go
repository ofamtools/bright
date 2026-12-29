package domain

import (
	"slices"
	"testing"
)

func TestWhereTheListOfPagesHasLanes(t *testing.T) {
	for _, c := range []struct{ own, pipelines, main, pinned bool }{
		{own: true, pipelines: true, main: true},
		{own: true, main: true},
		{pipelines: true, pinned: true},
		{},
	} {
		main, pinned := ListedPages([]string{"lanes"}, func(id string) bool {
			return (id != LanesOwnPageSetting || c.own) && (id != PipelinesPageSetting || c.pipelines)
		})
		isLanes := func(p BuiltinPage) bool { return p.ID == "lanes" }
		if m, p := slices.ContainsFunc(main, isLanes), slices.ContainsFunc(pinned, isLanes); m != c.main || p != c.pinned {
			t.Errorf("%+v: in the list %v, pinned %v", c, m, p)
		}
	}
}
