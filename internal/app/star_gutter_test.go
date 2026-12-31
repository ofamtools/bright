package app

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/page/data"
	"ofam.dev/mabuchii/internal/page/tasks"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-term/vt"
)

func findCellText(a *App, needle string) (x, y int, ok bool) {
	w, _ := a.screen.Size()
	return findCellTextInCols(a, needle, 0, w)
}

func findCellTextInCols(a *App, needle string, minX, maxX int) (x, y int, ok bool) {
	w, h := a.screen.Size()
	lo := max(0, minX)
	hi := min(w, maxX)
	for row := 0; row < h; row++ {
		var sb strings.Builder
		colMap := make([]int, 0, hi-lo)
		for col := lo; col < hi; col++ {
			c := a.screen.CellAt(col, row)
			if c.Width == 0 {
				continue
			}
			r := c.Rune
			if r == 0 {
				r = ' '
			}
			sb.WriteRune(r)
			colMap = append(colMap, col)
		}
		line := sb.String()
		if idx := strings.Index(line, needle); idx >= 0 {
			runeIdx := len([]rune(line[:idx]))
			if runeIdx < len(colMap) {
				return colMap[runeIdx], row, true
			}
		}
	}
	return 0, 0, false
}

func TestPaneContextSidebarStarGutterAlignmentAndDistinctStyle(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}

	tk, _ := st.Create(ctx, "task", "task-ctx-star", map[string]any{
		"title":   "Parent task for sidebar",
		"status":  "in_progress",
		"starred": true,
	})
	_, _ = st.Create(ctx, "document", "doc-starred", map[string]any{
		"title":   "STARRED_ARTIFACT_ONE",
		"taskId":  tk.ID,
		"paneId":  "pane-ctx-1",
		"starred": true,
	})
	_, _ = st.Create(ctx, "document", "doc-plain", map[string]any{
		"title":  "PLAIN_ARTIFACT_TWO",
		"taskId": tk.ID,
		"paneId": "pane-ctx-1",
	})

	cat := catalog.NewDefault()
	m := mux.New(nil)
	defer m.StopAll()
	if _, err := m.Spawn(mux.SpawnOptions{
		ID:      "pane-ctx-1",
		Title:   "Worker",
		Harness: "shell",
		Command: "sh",
		TaskID:  tk.ID,
		Cols:    60,
		Rows:    20,
	}); err != nil {
		t.Fatal(err)
	}

	pipe := pipeline.NewEngine(st, m, nil)
	disp := dispatch.New(st, cat, m, pipe)
	if _, err := st.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: domain.NestedPaneNavSetting}, "value", false); err != nil {
		t.Fatal(err)
	}
	a := New(Options{Store: st, Catalog: cat, Mux: m, Pipeline: pipe, Dispatcher: disp})
	a.SetSize(160, 36)
	a.ui.page = pageAgents
	a.refreshCacheIfNeeded()

	var sink bytes.Buffer
	a.RenderFrame(&sink)

	sx, sy, okS := findCellText(a, "STARRED_ARTIFACT_ONE")
	px, py, okP := findCellText(a, "PLAIN_ARTIFACT_TWO")
	if !okS || !okP {
		t.Fatalf("expected both artifacts in Pane Context sidebar:\n%s", screenText(a))
	}
	if sx != px {
		t.Fatalf("starred artifact X=%d != plain artifact X=%d (gutter must keep content aligned!)\n%s", sx, px, screenText(a))
	}

	// Gutter cell (4 cols left of title: 2 for noun glyph + 2 for star gutter) must show 1-char ★ for starred, blank ' ' for plain.
	gutterX := sx - 4
	pal := render.DefaultPalette()
	starCell := a.screen.CellAt(gutterX, sy)
	plainCell := a.screen.CellAt(gutterX, py)
	if starCell.Rune != '★' || starCell.FG != pal.Amber {
		t.Fatalf("expected 1-char Amber ★ in starred gutter at (%d,%d), got %+v", gutterX, sy, starCell)
	}
	if plainCell.Rune != ' ' {
		t.Fatalf("expected blank space in unstarred gutter at (%d,%d), got %+v", gutterX, py, plainCell)
	}

	// Starred artifact must be styled distinctly (Amber + Bold + SurfaceHi bg) vs plain artifact (Text + Surface bg).
	starTitleCell := a.screen.CellAt(sx, sy)
	plainTitleCell := a.screen.CellAt(px, py)
	if starTitleCell.FG != pal.Amber || starTitleCell.Attrs&vt.AttrBold == 0 || starTitleCell.BG != pal.SurfaceHi {
		t.Fatalf("expected distinct starred artifact styling (Amber+Bold+SurfaceHi), got %+v", starTitleCell)
	}
	if plainTitleCell.FG == pal.Amber || plainTitleCell.BG != pal.Surface {
		t.Fatalf("expected plain artifact default styling, got %+v", plainTitleCell)
	}
}

func TestListStarGutterAlignsStarredAndUnstarredAcrossPages(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}

	_, _ = st.Create(ctx, "task", "t-1", map[string]any{"title": "ALPHA_STARRED_TASK", "status": "todo", "level": 1, "order": 10, "starred": true})
	_, _ = st.Create(ctx, "task", "t-2", map[string]any{"title": "BETA_PLAIN_TASK", "status": "todo", "level": 1, "order": 20})

	cat := catalog.NewDefault()
	m := mux.New(nil)
	defer m.StopAll()
	pipe := pipeline.NewEngine(st, m, nil)
	disp := dispatch.New(st, cat, m, pipe)
	if _, err := st.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: domain.NestedPaneNavSetting}, "value", false); err != nil {
		t.Fatal(err)
	}
	a := New(Options{Store: st, Catalog: cat, Mux: m, Pipeline: pipe, Dispatcher: disp})
	tabsAtTop(t, a)
	a.SetSize(140, 34)
	a.refreshCacheIfNeeded()

	// 1. [4] Tasks Outline
	a.ui.page = pageTasks
	a.tell(pageTasks, tasks.SelectTask(1)) // focus plain task so starred task is unfocused
	var sink bytes.Buffer
	a.RenderFrame(&sink)

	sx, sy, okS := findCellTextInCols(a, "ALPHA_STARRED_TASK", 0, 70)
	px, py, okP := findCellTextInCols(a, "BETA_PLAIN_TASK", 0, 70)
	if !okS || !okP {
		t.Fatalf("expected both tasks on [4] Tasks:\n%s", screenText(a))
	}
	if sx != px {
		t.Fatalf("[4] Tasks alignment broken: starred X=%d != plain X=%d\n%s", sx, px, screenText(a))
	}
	pal := render.DefaultPalette()
	if c := a.screen.CellAt(sx-4, sy); c.Rune != '★' || c.FG != pal.Amber {
		t.Fatalf("expected ★ in Tasks outline gutter at (%d,%d), got %+v", sx-4, sy, c)
	}
	if c := a.screen.CellAt(px-4, py); c.Rune != ' ' {
		t.Fatalf("expected blank gutter for unstarred task at (%d,%d), got %+v", px-4, py, c)
	}

	// 2. [6] Data Table (kind=task)
	for i, sc := range newPageSnapshot(a).Schemas() {
		if sc.Kind == "task" {
			a.openHostedPage(pageData, data.Noun(i))
			break
		}
	}
	a.refreshCacheIfNeeded()
	a.RenderFrame(&sink)

	dxS, dyS, okDS := findCellTextInCols(a, "ALPHA_STAR", 20, 100)
	dxP, dyP, okDP := findCellTextInCols(a, "BETA_PLAIN", 20, 100)
	if !okDS || !okDP {
		t.Fatalf("expected both tasks on [6] Data:\n%s", screenText(a))
	}
	if dxS != dxP {
		t.Fatalf("[6] Data alignment broken: starred X=%d != plain X=%d\n%s", dxS, dxP, screenText(a))
	}
	if c := a.screen.CellAt(dxS-2, dyS); c.Rune != '★' || c.FG != pal.Amber {
		t.Fatalf("expected ★ in Data table gutter at (%d,%d), got %+v", dxS-2, dyS, c)
	}
	if c := a.screen.CellAt(dxP-2, dyP); c.Rune != ' ' {
		t.Fatalf("expected blank gutter for unstarred Data row at (%d,%d), got %+v", dxP-2, dyP, c)
	}
}
