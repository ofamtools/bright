package composer

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

type flagSnap struct {
	page.Snapshot
	flags map[string]bool
}

func (f flagSnap) Flag(setting string, fallback bool) bool {
	if v, ok := f.flags[setting]; ok {
		return v
	}
	return fallback
}

func screenRow(sc *render.Screen, y, w int) string {
	var b strings.Builder
	for x := range w {
		c := sc.CellAt(x, y)
		if c.Width == 0 && c.Rune == 0 {
			continue
		}
		b.WriteRune(max(' ', c.Rune))
	}
	return b.String()
}

func findRuneCol(sc *render.Screen, y, w int, target rune) int {
	for x := range w {
		if sc.CellAt(x, y).Rune == target {
			return x
		}
	}
	return -1
}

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
	b.SetProject("proj-1")
	b.SetCwd("/tmp/work")
	b.SaveDraft("t-1")
	if b.Draft("t-1") != "saved draft" {
		t.Fatalf("draft = %q", b.Draft("t-1"))
	}
	kept := b.Keep()
	b.ResetAfterSubmit(true)
	if b.Text() != "" || b.Task() != "" || b.Target() != "" || b.Profile() != "prof-1" || b.Project() != "proj-1" || b.Cwd() != "/tmp/work" {
		t.Fatalf("after reset: text=%q task=%q target=%q profile=%q project=%q cwd=%q", b.Text(), b.Task(), b.Target(), b.Profile(), b.Project(), b.Cwd())
	}
	b.ClearProject()
	if !b.ProjectCleared() || b.Project() != "" {
		t.Fatalf("after ClearProject: cleared=%v project=%q", b.ProjectCleared(), b.Project())
	}
	b.Return(kept)
	if b.Project() != "proj-1" || b.ProjectCleared() || b.Cwd() != "/tmp/work" {
		t.Fatalf("after Return: project=%q cleared=%v cwd=%q", b.Project(), b.ProjectCleared(), b.Cwd())
	}
}

func TestComposerDrawsProjectAndDirPills(t *testing.T) {
	b := New()
	scr := render.NewScreen(140, 10)
	c := page.Canvas{Screen: scr, Area: render.Rect{X: 1, Y: 1, W: 136, H: 8}, Palette: render.DefaultPalette()}
	b.Draw(c, Info{
		TaskLabel:    "Ship",
		ProfileLabel: "Claude",
		ProjectLabel: "Mabuchii",
		CwdLabel:     "gemini-neon",
	})
	row := screenRow(scr, 4, 140)
	for _, want := range []string{"K Task", "Ship", "t p Target", "New pane", "m Profile", "Claude", "t @ Project", "Mabuchii", "t w Dir", "gemini-neon"} {
		if !strings.Contains(row, want) {
			t.Errorf("pills row missing %q:\n%s", want, row)
		}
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

func TestComposerDefaultOneLineExpandModesAndCompactPreview(t *testing.T) {
	s := flagSnap{}
	b := New()

	// Empty composer always starts at 1 compact line (height = 1 + 4 = 5).
	if h := b.HeightFor(60, Info{Typing: true, Snapshot: s}); h != 5 {
		t.Fatalf("empty insert height = %d, want 5", h)
	}
	if h := b.HeightFor(60, Info{Typing: false, ExpandMode: ExpandAlways, Snapshot: s}); h != 5 {
		t.Fatalf("empty always height = %d, want 5", h)
	}

	// Edit("newline") inserts newline and grows height in insert mode.
	b.Insert("first line")
	if !b.Edit("newline") {
		t.Fatal("Edit(newline) should succeed")
	}
	b.Insert("second line")
	if !b.Edit("newline") {
		t.Fatal("2nd Edit(newline) should succeed")
	}
	b.Insert("third line")
	if b.Text() != "first line\nsecond line\nthird line" {
		t.Fatalf("composer text = %q", b.Text())
	}

	// Default ExpandInsert: stays 1 compact line in normal mode (even if Focused=true) and renders `first line… (+2L)`.
	if h := b.HeightFor(60, Info{Typing: false, Focused: true, Snapshot: s}); h != 5 {
		t.Fatalf("ExpandInsert normal focused height = %d, want 5", h)
	}
	scr := render.NewScreen(80, 12)
	c := page.Canvas{Screen: scr, Area: render.Rect{X: 2, Y: 1, W: 60, H: 10}, Palette: render.DefaultPalette()}
	h := b.Draw(c, Info{Typing: false, Focused: true, Snapshot: s, TaskLabel: "Alpha", ProfileLabel: "Claude"})
	if h != 5 {
		t.Fatalf("drawn normal collapsed height = %d, want 5", h)
	}
	if row := screenRow(scr, 3, 80); !strings.Contains(row, "first line… (+2L)") {
		t.Fatalf("collapsed composer row = %q, want `first line… (+2L)`", row)
	}

	// ExpandInsert expands when Typing=true (insert mode).
	if h := b.HeightFor(60, Info{Typing: true, Snapshot: s}); h != 7 {
		t.Fatalf("ExpandInsert insert height = %d, want 7", h)
	}

	// ExpandFocus stays 1 line when unfocused, expands on normal-mode focus!
	if h := b.HeightFor(60, Info{Typing: false, Focused: false, ExpandMode: ExpandFocus, Snapshot: s}); h != 5 {
		t.Fatalf("ExpandFocus unfocused height = %d, want 5", h)
	}
	if h := b.HeightFor(60, Info{Typing: false, Focused: true, ExpandMode: ExpandFocus, Snapshot: s}); h != 7 {
		t.Fatalf("ExpandFocus focused height = %d, want 7", h)
	}

	// ExpandAlways expands even unfocused.
	if h := b.HeightFor(60, Info{Typing: false, Focused: false, ExpandMode: ExpandAlways, Snapshot: s}); h != 7 {
		t.Fatalf("ExpandAlways unfocused height = %d, want 7", h)
	}

	// Explicit Compact=true overrides expansion and still shows `(+2L)` preview.
	scr2 := render.NewScreen(80, 12)
	c2 := page.Canvas{Screen: scr2, Area: render.Rect{X: 2, Y: 1, W: 30, H: 10}, Palette: render.DefaultPalette()}
	if h := b.Draw(c2, Info{Typing: true, Compact: true, Snapshot: s}); h != 5 {
		t.Fatalf("explicit compact drawn height = %d, want 5", h)
	}
	if row := screenRow(scr2, 3, 80); !strings.Contains(row, "(+2L)") {
		t.Fatalf("compact narrow composer row = %q, want (+2L)", row)
	}

	// Global opt-out ui.multiline_compact_fields=false expands in normal mode without collapsing.
	noCompact := flagSnap{flags: map[string]bool{"ui.multiline_compact_fields": false}}
	if h := b.HeightFor(60, Info{Typing: false, Snapshot: noCompact}); h != 7 {
		t.Fatalf("opt-out ui.multiline_compact_fields=false height = %d, want 7", h)
	}
}

func TestComposerAttachmentPillsAndOptOut(t *testing.T) {
	pal := render.DefaultPalette()
	rawPath := "/Users/alice/.local/share/bright/attachments/20261224-165439-a1b2c3d4-diagram.png"
	rawText := "Check @" + rawPath + " please"

	// Token detection ignores emails and matches absolute attachment mentions.
	toks := FindAttachmentTokens("email user@example.com and @" + rawPath + " plus @/tmp/shot.png")
	if len(toks) != 2 {
		t.Fatalf("expected 2 attachment tokens, got %d: %+v", len(toks), toks)
	}
	if toks[0].Label != "[📎 diagram.png]" || toks[1].Label != "[📎 shot.png]" {
		t.Fatalf("unexpected pill labels: %+v", toks)
	}

	b := New()
	b.Set(rawText)
	if b.Text() != rawText {
		t.Fatalf("buffer must preserve verbatim path, got %q", b.Text())
	}

	// Default ui.attachment_pills=true renders compact pill and keeps 1 line height even in a 52-col box.
	s := flagSnap{}
	if h := b.HeightFor(52, Info{Typing: true, Snapshot: s}); h != 5 {
		t.Fatalf("pill-shortened composer height = %d, want 5 (1 line)", h)
	}
	scr := render.NewScreen(60, 10)
	c := page.Canvas{Screen: scr, Area: render.Rect{X: 1, Y: 1, W: 52, H: 8}, Palette: pal}
	b.Draw(c, Info{Typing: true, Snapshot: s, TaskLabel: "Alpha", ProfileLabel: "Claude"})
	row := screenRow(scr, 3, 60)
	if !strings.Contains(row, "[📎 diagram.png]") {
		t.Fatalf("expected compact pill in composer insert row, got %q", row)
	}
	if strings.Contains(row, "/Users/alice/") {
		t.Fatalf("raw path should be shortened to pill, got %q", row)
	}
	// Verify pill cells NEVER use pal.Focus or pal.FocusBg.
	pillStart := findRuneCol(scr, 3, 60, '[')
	if pillStart < 0 {
		t.Fatalf("pill bracket not found in row %q", row)
	}
	cell := scr.CellAt(pillStart, 3)
	if cell.BG == pal.Focus || cell.BG == pal.FocusBg || cell.FG == pal.Focus {
		t.Fatalf("attachment pill must never use Focus colors, got FG=%v BG=%v", cell.FG, cell.BG)
	}
	// Underlying buffer still holds exact verbatim @abs_path for agent submission.
	if b.Text() != rawText {
		t.Fatalf("buffer mutated during draw: got %q, want %q", b.Text(), rawText)
	}

	// Collapsed normal mode also renders compact pill.
	scr2 := render.NewScreen(60, 10)
	b.Draw(page.Canvas{Screen: scr2, Area: render.Rect{X: 1, Y: 1, W: 52, H: 8}, Palette: pal}, Info{Typing: false, Snapshot: s})
	if row2 := screenRow(scr2, 3, 60); !strings.Contains(row2, "[📎 diagram.png]") {
		t.Fatalf("expected compact pill in collapsed normal composer row, got %q", row2)
	}

	// Opt-out ui.attachment_pills=false renders raw @path text instead of pills.
	noPills := flagSnap{flags: map[string]bool{"ui.attachment_pills": false}}
	scr3 := render.NewScreen(100, 10)
	b.Draw(page.Canvas{Screen: scr3, Area: render.Rect{X: 1, Y: 1, W: 96, H: 8}, Palette: pal}, Info{Typing: true, Snapshot: noPills})
	row3 := screenRow(scr3, 3, 100)
	if strings.Contains(row3, "[📎") || !strings.Contains(row3, "@"+rawPath) {
		t.Fatalf("opt-out ui.attachment_pills=false should draw raw path, got %q", row3)
	}
}

func TestComposerNewlineEditAndShiftEnterHint(t *testing.T) {
	b := New()
	b.Insert("first")
	if !b.Edit("newline") {
		t.Fatal("Edit(newline) should succeed")
	}
	b.Insert("second")
	if b.Text() != "first\nsecond" {
		t.Fatalf("text = %q, want %q", b.Text(), "first\nsecond")
	}
	scr := render.NewScreen(100, 10)
	b.Draw(page.Canvas{Screen: scr, Area: render.Rect{X: 0, Y: 0, W: 100, H: 10}, Palette: render.DefaultPalette()}, Info{Typing: true})
	if hdr := screenRow(scr, 1, 100); !strings.Contains(hdr, "shift+enter newline") {
		t.Fatalf("composer header = %q, want shift+enter newline hint", hdr)
	}
}

func TestComposerVisualLineReadlineOperations(t *testing.T) {
	b := New()
	// W=24 -> textW=20: line 0 = [0,20), line 1 = [20,25) "KLMNO".
	const sample = "0123456789abcdefghijKLMNO"
	b.Set(sample)
	scr := render.NewScreen(30, 12)
	c := page.Canvas{Screen: scr, Area: render.Rect{W: 24, H: 10}, Palette: render.DefaultPalette()}
	b.Draw(c, Info{Typing: true, Snapshot: flagSnap{}})

	b.Edit("start")
	if at, _ := b.Caret(); at != 20 {
		t.Fatalf("ctrl+a caret = %d, want 20", at)
	}
	b.Edit("end")
	if at, _ := b.Caret(); at != 25 {
		t.Fatalf("ctrl+e caret = %d, want 25", at)
	}
	b.Edit("kill-start")
	if got := b.Text(); got != "0123456789abcdefghij" {
		t.Fatalf("ctrl+u text = %q, want %q", got, "0123456789abcdefghij")
	}

	b.Set(sample)
	b.Edit("start") // 20
	b.Edit("left")  // 19 (line 0)
	b.Edit("start") // 0
	b.Edit("right") // 1
	b.Edit("end")   // soft-end of line 0 -> 19
	if at, _ := b.Caret(); at != 19 {
		t.Fatalf("ctrl+e on soft-wrapped line 0 = %d, want 19", at)
	}
	b.Edit("start") // 0
	b.Edit("right") // 1
	b.Edit("kill-end")
	if got := b.Text(); got != "0KLMNO" {
		t.Fatalf("ctrl+k text = %q, want %q", got, "0KLMNO")
	}

	// Opt-out ui.readline_visual_lines=false falls back to logical lines.
	noVis := flagSnap{flags: map[string]bool{"ui.readline_visual_lines": false}}
	b.Set(sample)
	b.Draw(c, Info{Typing: true, Snapshot: noVis})
	b.Edit("start")
	if at, _ := b.Caret(); at != 0 {
		t.Fatalf("ctrl+a with ui.readline_visual_lines=false = %d, want 0", at)
	}
}
