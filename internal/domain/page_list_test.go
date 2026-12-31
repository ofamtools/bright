package domain

import (
	"slices"
	"strings"
	"testing"
	"time"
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

func TestCustomPagesReserveAgentTabsAndCapPinsBeforeRecent(t *testing.T) {
	now := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	in := PageListInput{Now: now, NewTabs: true, Pages: []Record{
		{Kind: "page", ID: "old", UpdatedAt: now.Add(-time.Hour)},
		{Kind: "page", ID: "fresh", UpdatedAt: now, Props: map[string]any{"newsAt": now.Format(time.RFC3339), "news": PageNew, "unread": true}},
		{Kind: "page", ID: "recent", UpdatedAt: now},
		{Kind: "page", ID: "pin-b", Props: map[string]any{"pinned": true}},
		{Kind: "page", ID: "pin-a", Props: map[string]any{"pinned": true}},
		{Kind: "page", ID: "gone", Props: map[string]any{"archived": true, "pinned": true}},
		{Kind: "page", ID: "private", Props: map[string]any{"hidden": true, "pinned": true}},
	}}
	order := ParsePageOrder("= new\n= pinned\npage:old\npage:fresh\npage:pin-b")
	for _, tc := range []struct{ mode, limit, want string }{
		{"none", "", "fresh"},
		{"pinned_only", "1", "fresh pin-a"},
		{"pinned_only", "0", "fresh pin-a pin-b"},
		{"pinned_then_recent", "3", "fresh pin-a pin-b recent"},
		{"pinned_then_recent", "0", "fresh pin-a pin-b recent old"},
	} {
		settings := map[string]string{SideNavCustomPagesSetting: tc.mode, SideNavCustomPagesMaxSetting: tc.limit}
		in.ConfigureNavigation(nil, func(id string) string { return settings[id] })
		layout := order.Lay(in.OrderRows())
		var ids []string
		for _, row := range layout.Rows() {
			if (row.Group == PagesNew) != (row.ID == "fresh") {
				t.Fatalf("wrong group for %+v", row)
			}
			ids = append(ids, row.ID)
		}
		if got := strings.Join(ids, " "); got != tc.want {
			t.Errorf("%+v, got %q", tc, got)
		}
		if len(layout.Hidden) != 1 || layout.Hidden[0].ID != "private" {
			t.Fatalf("restore picker: %+v", layout.Hidden)
		}
	}
}

func TestNavigationPinsRemainInMainAndHiddenPagesCanBeRestored(t *testing.T) {
	pins := []string{"agents", "focus", "replay", "undo_tree"}
	settings := map[string]string{HiddenPagesSetting: "feed", UndoTreePageSetting: "false"}
	in := PageListInput{}
	in.Main, in.Pinned = ListedPages(pins, func(id string) bool { return settings[id] != "false" })
	in.ConfigureNavigation(pins, func(id string) string { return settings[id] })
	for _, order := range []string{"", "focus\n= pinned Pinned\nreplay\nagents"} {
		l := ParsePageOrder(order).Lay(in.OrderRows())
		for _, id := range []string{"focus", "agents", "replay", "pages"} {
			row, ok := l.Row(id)
			if !ok || row.Group != PagesMain || row.Pinned != (id != "pages") {
				t.Errorf("%s with order %q: %+v", id, order, row)
			}
		}
		for _, id := range []string{"feed", "undo_tree"} {
			match := func(row PageRow) bool { return row.ID == id }
			if slices.ContainsFunc(l.Rows(), match) || !slices.ContainsFunc(l.Hidden, match) {
				t.Errorf("visibility of %s with order %q", id, order)
			}
		}
	}
}
