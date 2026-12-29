package show

import (
	"slices"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

type compactWorld struct {
	*world
	compact bool
}

func (w *compactWorld) Flag(setting string, fallback bool) bool {
	if setting == "ui.show_hide_empty_props" {
		return w.compact
	}
	return w.world.Flag(setting, fallback)
}

func TestShowHideEmptyPropsOptOut(t *testing.T) {
	rec := domain.Record{
		Kind: "task",
		ID:   "t-empty",
		Props: map[string]any{
			"title":   "Populated Title",
			"summary": "",
			"notes":   "   ",
			"done":    false,
		},
	}
	base := &world{
		epoch:  1,
		twoHop: false,
		graphs: map[domain.Ref]page.Graph{
			rec.Ref(): {Root: rec},
		},
	}

	p := Spec().New().(*Page)
	cw := &compactWorld{world: base, compact: false}
	p.Do(page.OpenRecord{Ref: rec.Ref(), From: "tasks"}, cw)
	_, bAll, _ := p.current(cw)
	var allProps []string
	for _, sp := range bAll.Spots() {
		if sp.Property() != "" {
			allProps = append(allProps, sp.Property())
		}
	}
	for _, want := range []string{"title", "summary", "notes", "done", "id", "kind"} {
		if !slices.Contains(allProps, want) {
			t.Fatalf("default (false) should include property %q; got %v", want, allProps)
		}
	}

	cw.compact = true
	_, bCompact, _ := p.current(cw)
	var compactProps []string
	for _, sp := range bCompact.Spots() {
		if sp.Property() != "" {
			compactProps = append(compactProps, sp.Property())
		}
	}
	for _, forbid := range []string{"summary", "notes"} {
		if slices.Contains(compactProps, forbid) {
			t.Fatalf("ui.show_hide_empty_props=true should omit empty property %q; got %v", forbid, compactProps)
		}
	}
	for _, want := range []string{"title", "done", "id", "kind"} {
		if !slices.Contains(compactProps, want) {
			t.Fatalf("ui.show_hide_empty_props=true should keep non-empty property %q; got %v", want, compactProps)
		}
	}
}
