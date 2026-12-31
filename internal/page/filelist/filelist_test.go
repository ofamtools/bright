package filelist

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

func screenText(scr *render.Screen) string {
	w, h := scr.Size()
	var b strings.Builder
	for y := range h {
		for x := range w {
			r := scr.CellAt(x, y).Rune
			if r == 0 {
				r = ' '
			}
			b.WriteRune(r)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func TestFileListAndDiffViewDeclarative(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	pal := render.DefaultPalette()
	scr := render.NewScreen(120, 14)
	scr.BeginFrame(pal.Bg)

	f := domain.ChangedFile{
		Path: "internal/page/usage/draw.go", Letter: domain.LetterAdded,
		Added: 42, Removed: 12, Staged: "staged",
		By:        domain.ChangedBy{Sureness: domain.WhoLikely, Panes: []domain.WorkPane{{ID: "p1", Name: "worker-1"}}},
		ChangedAt: now.Add(-5 * time.Minute),
	}
	cols := Columns(4, 114, false)
	Heads(Pen{Screen: scr, Palette: pal, BG: pal.Bg, Y: 0}, cols)
	var fl List
	rows := Files(domain.FileList{Source: domain.FileSource{Kind: domain.FilesDirty, ID: "wt-1"}, Files: []domain.ChangedFile{f}})
	fl.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: 120, H: 4}, Palette: pal, Live: true}, Place{X: 4, Y: 1, W: 114, H: 3, Gutter: 3}, rows, cols, now, nil, nil)

	var dv DiffView
	dv.Settle(8)
	dv.Show(domain.FileDiff{
		Path: f.Path,
		Parts: []domain.DiffPart{{
			Title: "@@ -1,2 +1,2 @@",
			Lines: []domain.DiffLine{
				{Kind: "-", Old: 1, Text: "oldLine()"},
				{Kind: "+", New: 1, Text: "newLine()"},
			},
		}},
	}, nil)
	dv.Draw(page.Canvas{Screen: scr, Area: render.Rect{X: 0, Y: 5, W: 120, H: 8}, Palette: pal, Live: true}, render.Rect{X: 0, Y: 5, W: 120, H: 8}, f, "since the last commit")

	out := screenText(scr)
	for _, want := range []string{"FILE", "ADDED", "GONE", "▌", "draw.go", "+42", "−12", "staged", "5m", "since the last commit", "@@ -1,2 +1,2 @@", "oldLine()", "newLine()"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if _, ok := scr.FindHit("page", "region", "diff", 0); !ok {
		t.Error("missing diff region hit zone")
	}
}

func TestRecordBuildsFileRecordWithGitMetadata(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	src := domain.FileSource{Kind: domain.FilesDirty, ID: "wt-1", Dir: "/repo/shop"}
	cf := domain.ChangedFile{
		Path: "pkg/cart.go", Letter: domain.LetterModified,
		Staged: domain.AllStaged, Added: 7, Removed: 2, ChangedAt: now,
	}
	rec, ok := Record(nil, src, cf)
	if !ok {
		t.Fatal("expected file record")
	}
	if rec.Kind != "file" || rec.ID != domain.FileRecordID("/repo/shop/pkg/cart.go") {
		t.Fatalf("ref = %v, want file:%s", rec.Ref(), domain.FileRecordID("/repo/shop/pkg/cart.go"))
	}
	if rec.Title() != "cart.go" || rec.StringProp("path") != "/repo/shop/pkg/cart.go" || rec.StringProp("dirname") != "/repo/shop/pkg" {
		t.Fatalf("path props = %v", rec.Props)
	}
	if rec.StringProp("gitStatus") != "M" || rec.StringProp("changeKind") != "changed" || rec.StringProp("staged") != "staged" || rec.StringProp("source") != "dirty:wt-1" {
		t.Fatalf("git props = %v", rec.Props)
	}
}
