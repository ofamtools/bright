package input

import (
	"reflect"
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

// open returns the dialog and a function that presses its keys. Runes without a key are typed.
func open(ask Prompt) (*Page, func(mode string, names ...string) []page.Effect) {
	spec := Spec(ask)
	p := spec.New().(*Page)
	return p, func(mode string, names ...string) (out []page.Effect) {
		for _, name := range names {
			for _, k := range spec.Keys {
				if k.Name == name && k.Mode == mode && k.When != "pasting" {
					out = append(out, p.Do(k.Intent, nil)...)
				}
			}
		}
		return out
	}
}

func TestSubmitAndCancelGiveTheText(t *testing.T) {
	p, press := open(Prompt{Title: "Ask", Text: "one"})
	p.Do(page.Edit{Op: "newline"}, nil)
	p.Do(page.Type{Rune: 'x'}, nil)
	want := []page.Effect{page.Close{}, page.Result{Value: Submitted{"one\nx"}}}
	if got := press("insert", "enter"); !reflect.DeepEqual(got, want) {
		t.Errorf("enter gave %v", got)
	}
	if got := press("insert", "esc"); got != nil || p.Facts(nil).Editing {
		t.Errorf("the first esc should only leave insert mode, got %v", got)
	}
	want[1] = page.Result{Value: Cancelled{"one\nx"}}
	if got := press("normal", "esc"); !reflect.DeepEqual(got, want) {
		t.Errorf("the second esc gave %v", got)
	}
}

func TestVimMotionsMoveTheCaret(t *testing.T) {
	p, press := open(Prompt{Text: "one two"})
	press("insert", "esc")
	p.Do(page.Caret{Key: "0", Count: 1}, nil)
	press("normal", "w", "x", "i")
	p.Do(page.Type{Rune: 'T'}, nil)
	if f := p.Facts(nil); p.text.String() != "one Two" || !f.Editing || f.Caret != 5 {
		t.Errorf("text %q, facts %+v", p.text.String(), f)
	}
}

func TestLongContextScrolls(t *testing.T) {
	p, press := open(Prompt{Title: "Ask", Body: strings.Repeat("line\n", 40)})
	press("insert", "esc")
	p.Do(page.Settle{W: 40, H: 12}, nil)
	size := p.Facts(nil).Cursor.Size
	p.Do(page.Select{Index: size - 1}, nil)
	p.Do(page.Settle{W: 40, H: 12}, nil)
	if at := p.Facts(nil).Cursor.At; at <= 0 || at >= size-1 {
		t.Errorf("the last page of %d lines starts at %d", size, at)
	}
}

func TestInputStartsAsOneLineAndExpandsByMode(t *testing.T) {
	s := flagSnap{}
	p, press := open(Prompt{Title: "Ask"})

	// Starts displayed as 1 compact line when empty, even in insert mode.
	if h := p.EditorHeight(50, 8, s); h != 1 {
		t.Fatalf("empty input editor height = %d, want 1", h)
	}

	// Inserting newlines grows the editor dynamically in insert mode.
	for _, r := range "line one" {
		p.Do(page.Type{Rune: r}, s)
	}
	p.Do(page.Edit{Op: "newline"}, s)
	for _, r := range "line two" {
		p.Do(page.Type{Rune: r}, s)
	}
	p.Do(page.Edit{Op: "newline"}, s)
	for _, r := range "line three" {
		p.Do(page.Type{Rune: r}, s)
	}
	if h := p.EditorHeight(50, 8, s); h != 3 {
		t.Fatalf("3-line insert editor height = %d, want 3", h)
	}

	// Default ExpandInsert: leaving insert mode collapses to 1 compact line with (+2L) preview.
	press("insert", "esc")
	if h := p.EditorHeight(50, 8, s); h != 1 {
		t.Fatalf("ExpandInsert normal mode height = %d, want 1", h)
	}
	sc := render.NewScreen(60, 14)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 60, H: 14}, Palette: render.DefaultPalette(), Live: true}, s)
	foundPreview := false
	for y := range 14 {
		if strings.Contains(screenRow(sc, y, 60), "line one… (+2L)") {
			foundPreview = true
			break
		}
	}
	if !foundPreview {
		t.Fatal("expected collapsed normal-mode input to render `line one… (+2L)`")
	}

	// Re-entering insert mode expands back to 3 lines.
	press("normal", "i")
	if h := p.EditorHeight(50, 8, s); h != 3 {
		t.Fatalf("re-entered insert mode height = %d, want 3", h)
	}

	// ExpandFocus stays expanded in normal mode when content has multiple lines, still 1 line when empty.
	pf, pressF := open(Prompt{Title: "Ask", Text: "a\nb\nc", ExpandMode: ExpandFocus})
	pressF("insert", "esc")
	if h := pf.EditorHeight(50, 8, s); h != 3 {
		t.Fatalf("ExpandFocus normal mode height = %d, want 3", h)
	}
	pfEmpty, pressFE := open(Prompt{Title: "Ask", ExpandMode: ExpandFocus})
	pressFE("insert", "esc")
	if h := pfEmpty.EditorHeight(50, 8, s); h != 1 {
		t.Fatalf("ExpandFocus empty normal height = %d, want 1", h)
	}

	// Global opt-out ui.multiline_compact_fields=false fills maxH (legacy behavior).
	noCompact := flagSnap{flags: map[string]bool{"ui.multiline_compact_fields": false}}
	if h := p.EditorHeight(50, 8, noCompact); h != 8 {
		t.Fatalf("opt-out ui.multiline_compact_fields=false height = %d, want 8", h)
	}
}

func TestInputBracketedPastePreservesNewlines(t *testing.T) {
	spec := Spec(Prompt{Title: "Ask", Text: "first"})
	p := spec.New().(*Page)
	var pasteIntent page.Intent
	for _, k := range spec.Keys {
		if k.Name == "enter" && k.Mode == "insert" && k.When == "pasting" {
			pasteIntent = k.Intent
		}
	}
	if pasteIntent == nil {
		t.Fatal("missing pasting enter binding in input keys")
	}
	if eff := p.Do(pasteIntent, nil); eff != nil {
		t.Fatalf("pasting enter should not close dialog, got %+v", eff)
	}
	p.Do(page.Type{Rune: '2'}, nil)
	if got := p.text.String(); got != "first\n2" {
		t.Fatalf("pasted text = %q, want %q (newlines must not be collapsed to space)", got, "first\n2")
	}
}

func TestInputAttachmentPillsAndOptOut(t *testing.T) {
	pal := render.DefaultPalette()
	raw := "See @/Users/alice/.local/share/bright/attachments/foo.png now"
	p, press := open(Prompt{Title: "Reply", Text: raw})
	s := flagSnap{}

	// Render in insert mode — shows compact pill while keeping exact verbatim text in buffer.
	sc := render.NewScreen(70, 14)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 70, H: 14}, Palette: pal, Live: true}, s)
	foundPill := false
	pillY, pillX := -1, -1
	for y := range 14 {
		row := screenRow(sc, y, 70)
		if strings.Contains(row, "[📎 foo.png]") {
			foundPill = true
			pillY, pillX = y, findRuneCol(sc, y, 70, '[')
			if strings.Contains(row, "/Users/alice/") {
				t.Fatalf("raw path leaked in pill mode: %q", row)
			}
			break
		}
	}
	if !foundPill {
		t.Fatal("expected input editor to render compact [📎 foo.png] pill")
	}
	cell := sc.CellAt(pillX, pillY)
	if cell.BG == pal.Focus || cell.BG == pal.FocusBg || cell.FG == pal.Focus {
		t.Fatalf("input attachment pill used Focus color: FG=%v BG=%v", cell.FG, cell.BG)
	}

	// Submitting still emits the exact verbatim @<abs_path>.
	eff := press("insert", "enter")
	want := []page.Effect{page.Close{}, page.Result{Value: Submitted{Text: raw}}}
	if !reflect.DeepEqual(eff, want) {
		t.Fatalf("submit emitted %+v, want %+v", eff, want)
	}

	// Opt-out ui.attachment_pills=false renders raw path verbatim.
	noPills := flagSnap{flags: map[string]bool{"ui.attachment_pills": false}}
	sc2 := render.NewScreen(90, 14)
	p.Draw(page.Canvas{Screen: sc2, Area: render.Rect{W: 90, H: 14}, Palette: pal, Live: true}, noPills)
	foundRaw := false
	for y := range 14 {
		row := screenRow(sc2, y, 90)
		if strings.Contains(row, "[📎") {
			t.Fatalf("opt-out ui.attachment_pills=false must not render pills: %q", row)
		}
		if strings.Contains(row, "@/Users/alice/.local/share/bright/attachments/foo.png") {
			foundRaw = true
		}
	}
	if !foundRaw {
		t.Fatal("expected opt-out input editor to render verbatim @path")
	}
}

func TestInputNewlineEditKeepsInsertAndShowsShiftEnterHint(t *testing.T) {
	p, press := open(Prompt{Title: "Ask", Text: "line1"})
	if eff := p.Do(page.Edit{Op: "newline"}, nil); eff != nil {
		t.Fatalf("newline edit should not close dialog, got %+v", eff)
	}
	p.Do(page.Type{Rune: '2'}, nil)
	if got := p.Text(); got != "line1\n2" {
		t.Fatalf("text = %q, want %q", got, "line1\n2")
	}
	sc := render.NewScreen(90, 14)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 90, H: 14}, Palette: render.DefaultPalette(), Live: true}, flagSnap{})
	if foot := screenRow(sc, 12, 90); !strings.Contains(foot, "shift+enter newline") {
		t.Fatalf("input footer = %q, want shift+enter newline hint", foot)
	}
	eff := press("insert", "enter")
	want := []page.Effect{page.Close{}, page.Result{Value: Submitted{Text: "line1\n2"}}}
	if !reflect.DeepEqual(eff, want) {
		t.Fatalf("submit = %+v, want %+v", eff, want)
	}
}

func TestInputVisualLineReadlineOperations(t *testing.T) {
	// W=22 -> w=18 -> editor width=16: line 0 = [0,16), line 1 = [16,21) "GHIJK".
	const sample = "0123456789abcdefGHIJK"
	s := flagSnap{}
	p, _ := open(Prompt{Title: "Ask", Text: sample})
	sc := render.NewScreen(22, 14)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 22, H: 14}, Palette: render.DefaultPalette(), Live: true}, s)

	p.Do(page.Edit{Op: "start"}, s)
	if at := p.Facts(s).Caret; at != 16 {
		t.Fatalf("ctrl+a caret = %d, want 16", at)
	}
	p.Do(page.Edit{Op: "end"}, s)
	if at := p.Facts(s).Caret; at != 21 {
		t.Fatalf("ctrl+e caret = %d, want 21", at)
	}
	p.Do(page.Edit{Op: "kill-start"}, s)
	if got := p.Text(); got != "0123456789abcdef" {
		t.Fatalf("ctrl+u text = %q, want %q", got, "0123456789abcdef")
	}

	// Verify Settle also wires wrap width and ctrl+k kills only the current visual line.
	p2, _ := open(Prompt{Title: "Ask", Text: sample})
	p2.Do(page.Settle{W: 22, H: 14}, s)
	p2.Do(page.Edit{Op: "start"}, s) // 16
	p2.Do(page.Edit{Op: "left"}, s)  // 15 (line 0)
	p2.Do(page.Edit{Op: "start"}, s) // 0
	p2.Do(page.Edit{Op: "right"}, s) // 1
	p2.Do(page.Edit{Op: "kill-end"}, s)
	if got := p2.Text(); got != "0GHIJK" {
		t.Fatalf("ctrl+k text = %q, want %q", got, "0GHIJK")
	}

	// Opt-out ui.readline_visual_lines=false falls back to logical lines.
	noVis := flagSnap{flags: map[string]bool{"ui.readline_visual_lines": false}}
	p3, _ := open(Prompt{Title: "Ask", Text: sample})
	p3.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 22, H: 14}, Palette: render.DefaultPalette(), Live: true}, noVis)
	p3.Do(page.Edit{Op: "start"}, noVis)
	if at := p3.Facts(noVis).Caret; at != 0 {
		t.Fatalf("ctrl+a with ui.readline_visual_lines=false = %d, want 0", at)
	}
}
