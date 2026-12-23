package config

import (
	"iter"
	"slices"
	"testing"

	"bright/internal/domain"
	"bright/internal/page"
)

// world holds the same two records for every noun.
type world struct {
	page.Snapshot // unused methods
}

func (world) Records(kind string) iter.Seq[domain.Record] {
	return slices.Values([]domain.Record{
		{Kind: kind, ID: "one", Props: map[string]any{"title": "Alpha", "label": "Alpha"}},
		{Kind: kind, ID: "two", Props: map[string]any{"title": "Beta", "label": "Beta"}},
	})
}

func TestTabsWrapAndStartAtTheFirstRow(t *testing.T) {
	s, p := world{}, Spec().New()
	p.Do(page.Select{Index: 1}, s)
	for _, step := range []struct {
		in   page.Intent
		kind string
	}{
		{page.Column{Step: 1}, "binding"},
		{page.Column{Step: -2}, "pomodoro"},
		{page.Column{Step: 8}, "mode"},
		{Tab(3), "setting"},
	} {
		p.Do(step.in, s)
		if f := p.Facts(s); f.Focused.Kind != step.kind || f.Cursor.At != 0 {
			t.Fatalf("%+v went to %s row %d, want %s row 0", step.in, f.Focused.Kind, f.Cursor.At, step.kind)
		}
		p.Do(page.Select{Index: 1}, s)
	}
}

func TestActivateDependsOnTheNoun(t *testing.T) {
	s, p := world{}, Spec().New()
	run := func(index int) []page.Effect {
		p.Do(Tab(index), s)
		return p.Do(page.Command{Name: "activate"}, s)
	}
	for index, action := range map[int]string{0: "ui.minor_mode.toggle", 2: "record.set", 5: "schedule.toggle", 6: "pomodoro.toggle"} {
		got := run(index)
		if r, ok := got[0].(page.Run); !ok || r.Action != action {
			t.Errorf("tab %d asked for %+v, want %s", index, got, action)
		}
	}
	if got := run(4); got[0] != (page.UseProfile{ID: "one"}) {
		t.Errorf("a profile must become the active one, got %+v", got)
	}
	for _, index := range []int{1, 3} {
		if f, ok := run(index)[0].(page.Form); !ok || f.Record.ID != "one" {
			t.Errorf("tab %d must open the record's form", index)
		}
	}
}

func TestSearchNarrowsEveryTab(t *testing.T) {
	s, p := world{}, Spec().New()
	p.Do(page.Select{Index: 1}, s)
	for _, r := range "BET" {
		p.Do(page.Search{Rune: r}, s)
	}
	p.Do(Tab(1), s)
	if f := p.Facts(s); f.Cursor.Size != 1 || f.Focused.ID != "two" {
		t.Fatalf("the search must follow to the next tab, got %+v", f)
	}
	for range "BET" {
		p.Do(page.Search{Op: "backspace"}, s)
	}
	p.Do(page.Search{Rune: 'z'}, s)
	p.Do(page.Search{Rune: 'z'}, s)
	if f := p.Facts(s); f.HasFocused || p.Do(page.Command{Name: "activate"}, s) != nil {
		t.Fatal("no match must leave nothing to activate")
	}
}
