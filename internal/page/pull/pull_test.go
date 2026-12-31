package pull

import (
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

type data struct {
	page.Snapshot
	search string
}

func (d data) Search() string                        { return d.search }
func (data) FilterMode(string) domain.FilterModeSpec { return domain.ResolveFilterMode(nil, "") }

func (data) Flag(_ string, fallback bool) bool { return fallback }

func (data) Now() time.Time          { return time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC) }
func (data) TaskTitle(string) string { return "" }
func (data) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return nil, render.DotRenderOptions{Style: domain.DotStyleOff, FocusIdx: -1}
}
func (data) Record(ref domain.Ref) (domain.Record, bool) {
	return domain.Record{Kind: ref.Kind, ID: ref.ID, Props: map[string]any{"url": "u"}}, ref.Kind == "pr"
}

func frame(p page.Page, w, h int) []string {
	screen := render.NewScreen(w, h)
	p.Draw(page.Canvas{Screen: screen, Area: render.Rect{W: w, H: h}, Palette: render.DefaultPalette(), Live: true}, data{})
	lines := make([]string, h)
	for y := range lines {
		var b strings.Builder
		for x := range w {
			if c := screen.CellAt(x, y); c.Rune != 0 {
				b.WriteRune(c.Rune)
			} else {
				b.WriteByte(' ')
			}
		}
		lines[y] = strings.TrimRight(b.String(), " ")
	}
	return lines
}

// A comment is one line until enter shows all of it, with its own lines. The rows below it stay in sight
// as far as the list says so.
func TestEnterShowsAllOfAComment(t *testing.T) {
	const w, h = 60, 16
	p := Spec().New()
	do := func(in page.Intent) { p.Do(in, data{}) }
	do(page.Settle{W: w, H: h})
	do(page.OpenRecord{Ref: domain.Ref{Kind: "pr", ID: "1"}})
	long := "First " + strings.Repeat("word ", 30) + "end.\n\nSecond part."
	do(page.ShowPull{Key: "u", Known: true, Detail: domain.PullDetail{
		Checks:   []domain.PullCheck{{Name: "build"}},
		Comments: []domain.PullComment{{Who: "ann", Text: long}, {Who: "bob", Text: "Fine."}},
	}})
	at := func(lines []string, text string) int {
		return slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, text) })
	}
	lines := frame(p, w, h)
	if a, b := at(lines, "ann"), at(lines, "bob"); a < 0 || b != a+2 || !strings.HasSuffix(lines[a+1], "…") {
		t.Fatalf("closed, ann is at %d and bob at %d:\n%s", a, b, strings.Join(lines, "\n"))
	}
	if n := at(lines, "CHECKS"); n < 1 || lines[n-1] != "" || lines[n-2] == "" {
		t.Errorf("not one line is free above the first part:\n%s", strings.Join(lines, "\n"))
	}
	do(page.Select{Index: 1})
	do(page.Command{Name: "open"})
	lines = frame(p, w, h)
	end, second := at(lines, "end."), at(lines, "Second part.")
	if end < 0 || second != end+2 || lines[end+1] != "" {
		t.Errorf("open, it has not its own lines:\n%s", strings.Join(lines, "\n"))
	}
	do(page.Select{Index: 2})
	if lines = frame(p, w, h); at(lines, "Fine.") < 0 {
		t.Errorf("the row of the cursor is cut:\n%s", strings.Join(lines, "\n"))
	}
}

// Going back sends a Select to a page that is in the history, and that would drop the place this page
// still has to go back to.
func TestThePlaceThatIsHeldIsNotInTheHistory(t *testing.T) {
	p := Spec().New()
	f := p.Facts(data{})
	if f.Cursor.InHistory {
		t.Error("the shell would move the cursor on the way back")
	}
	if f.Extra["nestedNav"] != "true" {
		t.Errorf("nestedNav = %q, want true", f.Extra["nestedNav"])
	}
	if eff := p.Do(page.Command{Name: "esc"}, data{}); len(eff) != 1 {
		t.Fatalf("esc effects = %#v, want page.Back", eff)
	} else if _, ok := eff[0].(page.Back); !ok {
		t.Fatalf("esc effect = %T, want page.Back", eff[0])
	}
}

func TestPullFileRowFactsExposeFileRecord(t *testing.T) {
	p := Spec().New()
	do := func(in page.Intent) { p.Do(in, data{}) }
	do(page.Settle{W: 80, H: 20})
	do(page.OpenRecord{Ref: domain.Ref{Kind: "pr", ID: "1"}})
	src := domain.FileSource{Kind: domain.FilesPull, ID: "u"}
	do(page.ShowPull{Key: "u", Known: true, Detail: domain.PullDetail{
		Files: domain.NewFileList(src, []domain.ChangedFile{
			{Path: "tax/lookup.go", Letter: domain.LetterModified, Added: 3, Removed: 1},
		}, 1, nil),
		Checks: []domain.PullCheck{{Name: "build"}},
	}})

	// Row 0 is the changed file -> file record while keeping Extra["file"].
	f := p.Facts(data{})
	if !f.HasFocused || f.Focused.Kind != "file" || f.Extra["file"] != "tax/lookup.go" {
		t.Fatalf("pull file row focused = %v (has=%v) extra=%v", f.Focused.Ref(), f.HasFocused, f.Extra)
	}
	if f.Focused.StringProp("path") != "tax/lookup.go" || f.Focused.StringProp("dirname") != "tax" || f.Focused.Title() != "lookup.go" || f.Focused.StringProp("gitStatus") != "M" {
		t.Fatalf("pull file props = %v", f.Focused.Props)
	}

	// Row 1 is a check -> falls back to the PR record.
	do(page.Select{Index: 1})
	if f = p.Facts(data{}); !f.HasFocused || f.Focused.Ref() != (domain.Ref{Kind: "pr", ID: "1"}) || f.Extra["file"] != "" {
		t.Fatalf("check row focused = %v extra=%v, want pr:1", f.Focused.Ref(), f.Extra)
	}
}

func TestPullLiveSearchFiltersSections(t *testing.T) {
	p := Spec().New().(*Page)
	s := data{}
	p.Do(page.OpenRecord{Ref: domain.Ref{Kind: "pr", ID: "pr1"}}, s)
	p.Do(page.ShowPull{Key: "u", Known: true, Detail: domain.PullDetail{
		Files: domain.FileList{Count: 2, Files: []domain.ChangedFile{
			{Path: "internal/app/search.go"},
			{Path: "README.md"},
		}},
		Checks: []domain.PullCheck{
			{Name: "unit-tests", State: domain.CheckPassed},
			{Name: "lint-check", State: domain.CheckFailed},
		},
	}}, s)
	f := p.Facts(s)
	if f.ModeFor != "*" || f.NewKind != "pr" || f.Cursor.Size != 4 {
		t.Fatalf("initial pull facts: modeFor=%q newKind=%q size=%d", f.ModeFor, f.NewKind, f.Cursor.Size)
	}
	s.search = "lint-check"
	if f = p.Facts(s); f.Cursor.Size != 1 {
		t.Fatalf("filtered pull size = %d, want 1", f.Cursor.Size)
	}
}
