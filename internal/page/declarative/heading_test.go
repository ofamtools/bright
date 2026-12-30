package declarative

import (
	"testing"

	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

func renderHost(t *testing.T, viewJSON string, read func(page.Snapshot) Reading, w, h int) []string {
	t.Helper()
	host := New(Spec{
		View:    []byte(viewJSON),
		Arrange: presenter.NewList,
		Read:    read,
		Do:      func(page.Intent, page.Snapshot) ([]page.Effect, bool) { return nil, true },
	})
	host.Refresh(nil)
	host.Do(page.Settle{W: w, H: h}, nil)
	scr := render.NewScreen(w, h)
	host.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: w, H: h}, Palette: render.DefaultPalette(), Live: true}, nil)
	out := make([]string, h)
	for y := range h {
		row := make([]rune, w)
		for x := range w {
			c := scr.CellAt(x, y)
			if c.Rune == 0 {
				row[x] = ' '
			} else {
				row[x] = c.Rune
			}
		}
		out[y] = string(row)
	}
	return out
}

func TestHeadingComponentUniversalDefaultSpacing(t *testing.T) {
	view := `{
		"ID": "test.heading",
		"Shape": "card",
		"Sources": [{"Name": "rows", "From": "rows"}],
		"Root": {
			"use": "rows",
			"args": {"tracks": ["auto", "*"]},
			"children": [
				{"use": "heading", "args": {"text": "TOPICS", "metaProp": "count", "padLeft": 2}},
				{"use": "text", "args": {"text": "first item"}}
			]
		}
	}`
	lines := renderHost(t, view, func(page.Snapshot) Reading {
		return Reading{Values: func() []value.Field { return []value.Field{Text("count", "3")} }}
	}, 30, 5)
	if got := lines[0]; got != "                              " {
		t.Errorf("line 0 should be blank spaceBefore, got %q", got)
	}
	if got := lines[1]; got[:12] != "  TOPICS   3" {
		t.Errorf("line 1 should hold heading + meta, got %q", got)
	}
	if got := lines[2]; got != "                              " {
		t.Errorf("line 2 should be blank spaceAfter, got %q", got)
	}
	if got := lines[3]; got[:10] != "first item" {
		t.Errorf("line 3 should hold body content, got %q", got)
	}
}

func TestHeadingComponentOverrideSpacingAndHeaderAlias(t *testing.T) {
	view := `{
		"ID": "test.header.override",
		"Shape": "card",
		"Sources": [{"Name": "rows", "From": "rows"}],
		"Root": {
			"use": "rows",
			"args": {"tracks": ["auto", "*"]},
			"children": [
				{"use": "header", "args": {"text": "COMPACT", "space": 0}},
				{"use": "text", "args": {"text": "immediately below"}}
			]
		}
	}`
	lines := renderHost(t, view, func(page.Snapshot) Reading { return Reading{} }, 30, 3)
	if got := lines[0]; got[:7] != "COMPACT" {
		t.Errorf("space=0 should remove spaceBefore, line 0 got %q", got)
	}
	if got := lines[1]; got[:17] != "immediately below" {
		t.Errorf("space=0 should remove spaceAfter, line 1 got %q", got)
	}
}
