package composer

import (
	"testing"

	"bright/internal/page"
	"bright/internal/render"
)

func TestComposerEditHistoryAndDrafts(t *testing.T) {
	b := New()
	b.Load("saved draft", []string{"first", "second"})
	if b.Text() != "saved draft" {
		t.Fatalf("loaded text = %q", b.Text())
	}
	if !b.Edit("previous") || b.Text() != "second" {
		t.Fatalf("previous = %q, want second", b.Text())
	}
	if !b.Edit("previous") || b.Text() != "first" {
		t.Fatalf("2nd previous = %q, want first", b.Text())
	}
	if !b.Edit("next") || b.Text() != "second" {
		t.Fatalf("next = %q, want second", b.Text())
	}
	if !b.Edit("next") || b.Text() != "saved draft" {
		t.Fatalf("2nd next = %q, want saved draft", b.Text())
	}

	b.RecordHistory("third")
	b.RecordHistory("third") // duplicate ignored
	if got := b.History(); len(got) != 3 || got[2] != "third" {
		t.Fatalf("history = %v", got)
	}

	b.SetTask("t-1")
	b.SetTarget("p-1")
	b.SetProfile("prof-1")
	b.SaveDraft("t-1")
	if b.Draft("t-1") != "saved draft" {
		t.Fatalf("draft = %q", b.Draft("t-1"))
	}
	b.ResetAfterSubmit(true)
	if b.Text() != "" || b.Task() != "" || b.Target() != "" || b.Profile() != "prof-1" {
		t.Fatalf("after reset: text=%q task=%q target=%q profile=%q", b.Text(), b.Task(), b.Target(), b.Profile())
	}
}

func TestComposerDrawCompactAndExpanded(t *testing.T) {
	b := New()
	b.Set("line 1\nline 2\nline 3")
	if h := b.Height(60, false); h != 7 {
		t.Fatalf("height = %d, want 7", h)
	}
	if h := b.Height(60, true); h != 5 {
		t.Fatalf("compact height = %d, want 5", h)
	}
	scr := render.NewScreen(80, 12)
	c := page.Canvas{Screen: scr, Area: render.Rect{X: 2, Y: 1, W: 70, H: 10}, Palette: render.DefaultPalette()}
	h := b.Draw(c, Info{Typing: true, TaskLabel: "Alpha", ProfileLabel: "Claude"})
	if h != 7 {
		t.Fatalf("drawn height = %d, want 7", h)
	}
	if _, _, vis := scr.Cursor(); !vis {
		t.Fatal("expected cursor visible while typing")
	}
}
