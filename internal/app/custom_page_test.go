package app

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mcp"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
)

func TestCustomPagesCLIMCPRoundTripAndTUIRendering(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}

	cat := catalog.NewDefault()
	m := mux.New(nil)
	defer m.StopAll()
	pipe := pipeline.NewEngine(st, m, nil)
	disp := dispatch.New(st, cat, m, pipe)
	mcpSrv := mcp.NewServer(cat, disp)
	a := New(Options{
		Store:      st,
		Catalog:    cat,
		Mux:        m,
		Pipeline:   pipe,
		Dispatcher: disp,
	})
	a.SetSize(110, 32)

	tk, _ := st.Create(ctx, "task", "tk-page-1", map[string]any{"title": "Ship Agent Pages", "status": "in_progress"})

	// 1. Agent creates a Markdown page via MCP `page.create` with slug + taskId.
	resMD, err := mcpSrv.CallTool(ctx, "page.create", map[string]any{
		"title":   "Architecture Audit",
		"slug":    "arch-audit",
		"kind":    "markdown",
		"summary": "Key audit findings",
		"body":    "# Overview\n\n- [x] Verified encapsulation\n- [ ] Ship v0.3.27\n\n```go\nfmt.Println(\"ok\")\n```",
		"taskId":  tk.ID,
		"pinned":  true,
	})
	if err != nil {
		t.Fatalf("mcp page.create markdown: %v", err)
	}
	mdRec, ok := resMD.Data.(domain.Record)
	if !ok || mdRec.ID != "arch-audit" {
		t.Fatalf("expected created page 'arch-audit', got %+v", resMD.Data)
	}

	// 2. Agent creates a Declarative JSON Blocks page (including live `records` query!) via MCP.
	resBlk, err := mcpSrv.CallTool(ctx, "page.create", map[string]any{
		"title": "Live Release Dashboard",
		"slug":  "release-dash",
		"kind":  "blocks",
		"blocks": []any{
			map[string]any{"type": "callout", "title": "Gate", "text": "All tests green", "tone": "success"},
			map[string]any{"type": "kv", "title": "Meta", "items": []any{map[string]any{"key": "Release", "value": "v0.3.27"}}},
			map[string]any{"type": "table", "title": "Suites", "columns": []any{"Pkg", "Status"}, "rows": []any{[]any{"archtest", "PASS"}}},
			map[string]any{"type": "checklist", "title": "Steps", "items": []any{map[string]any{"label": "Sign binary", "done": true}}},
			map[string]any{"type": "records", "title": "Live Tasks", "kind": "task", "limit": float64(5)},
		},
	})
	if err != nil {
		t.Fatalf("mcp page.create blocks: %v", err)
	}
	blkRec, ok := resBlk.Data.(domain.Record)
	if !ok || blkRec.ID != "release-dash" {
		t.Fatalf("expected created blocks page 'release-dash', got %+v", resBlk.Data)
	}

	// 3. Agent updates Markdown page via MCP `page.update`.
	if _, err := mcpSrv.CallTool(ctx, "page.update", map[string]any{
		"id":      "arch-audit",
		"summary": "Updated audit summary",
	}); err != nil {
		t.Fatalf("mcp page.update: %v", err)
	}

	// 4. `g v` opens Custom Pages picker showing pinned `arch-audit` first, Enter opens it in `pageCustom`!
	a.refreshCacheIfNeeded()
	a.HandleKeyForTest(keymap.Key{Name: "g", Rune: 'g'})
	a.HandleKeyForTest(keymap.Key{Name: "v", Rune: 'v'})
	if a.ui.overlay != overlayPicker || !a.over.dialogOpen() {
		t.Fatalf("expected g v to open Custom Pages picker, got overlay=%q", a.ui.overlay)
	}
	pickFocused(a)
	if open, _ := a.focusedRecord(); a.ui.page != pageCustom || open.ID != "arch-audit" {
		t.Fatalf("expected pageCustom on arch-audit, got page=%q id=%q", a.ui.page, open.ID)
	}
	var mdBuf bytes.Buffer
	if _, _, err := a.RenderFrame(&mdBuf); err != nil {
		t.Fatalf("render markdown custom page: %v", err)
	}
	if !strings.Contains(mdBuf.String(), "Architecture Audit") || !strings.Contains(mdBuf.String(), "Verified encapsulation") {
		t.Fatalf("expected markdown page title & checklist rendered")
	}

	// 5. Open the Blocks page and confirm live `records` block renders `Ship Agent Pages`!
	a.openCustomPage("release-dash")
	var blkBuf bytes.Buffer
	if _, _, err := a.RenderFrame(&blkBuf); err != nil {
		t.Fatalf("render blocks custom page: %v", err)
	}
	sw, sh := a.screen.Size()
	var sb strings.Builder
	for y := 0; y < sh; y++ {
		for x := 0; x < sw; x++ {
			r := a.screen.CellAt(x, y).Rune
			if r == 0 {
				r = ' '
			}
			sb.WriteRune(r)
		}
		sb.WriteByte('\n')
	}
	rendered := sb.String()
	for _, needle := range []string{"Live Release Dashboard", "All tests green", "v0.3.27", "archtest", "Sign binary", "Ship Agent Pages"} {
		if !strings.Contains(rendered, needle) {
			t.Fatalf("blocks custom page missing %q\nscreen:\n%s", needle, rendered)
		}
	}
}

func TestCustomPageShowsWritesOfAnotherProcess(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "bright.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	other, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	rec, err := st.Create(ctx, "page", "shared", map[string]any{"title": "Shared", "body": "first text"})
	if err != nil {
		t.Fatal(err)
	}
	cat := catalog.NewDefault()
	m := mux.New(nil)
	defer m.StopAll()
	pipe := pipeline.NewEngine(st, nil, nil)
	a := New(Options{Store: st, Catalog: cat, Mux: m, Pipeline: pipe, Dispatcher: dispatch.New(st, cat, nil, pipe)})
	frame := func() string {
		var out bytes.Buffer
		if _, _, err := a.RenderFrame(&out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	look := func() { // what the running app does by itself, every outsideEvery
		if _, err := st.CheckOutside(ctx); err != nil {
			t.Fatal(err)
		}
	}
	look()
	a.openCustomPage(rec.ID)
	if !strings.Contains(frame(), "first text") {
		t.Fatal("the page does not show its text")
	}
	if _, err := other.Patch(ctx, rec.Ref(), map[string]any{"body": "SECOND"}); err != nil {
		t.Fatal(err)
	}
	look()
	if !strings.Contains(frame(), "SECOND") {
		t.Fatal("the page still shows the old text")
	}
}

func TestDailySessionsOpensItsReport(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	cat, m := catalog.NewDefault(), mux.New(nil)
	defer m.StopAll()
	pipe := pipeline.NewEngine(st, m, nil)
	a := New(Options{Store: st, Catalog: cat, Mux: m, Pipeline: pipe, Dispatcher: dispatch.New(st, cat, m, pipe)})
	a.SetSize(110, 32)
	a.runAction("report.daily_sessions", map[string]any{"date": "2026-12-27"})
	if a.ui.page != pageCustom || a.activeCustomPageID() != "daily-sessions-2026-12-27" {
		t.Fatalf("on page %q with %q, overlay %q", a.ui.page, a.activeCustomPageID(), a.ui.overlay)
	}
}
