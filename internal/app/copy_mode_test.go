package app

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/page/feed"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-term/vt"
)

func TestTerminalCopyModeLiveAndDetachedWithCtrlABracket(t *testing.T) {
	t.Setenv("MABUCHII_NO_EXEC", "1")
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	ctx := context.Background()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}

	cat := catalog.NewDefault()
	m := mux.New(nil)
	defer m.StopAll()
	pipe := pipeline.NewEngine(st, m, nil)
	disp := dispatch.New(st, cat, m, pipe)
	a := New(Options{
		Store:      st,
		Catalog:    cat,
		Mux:        m,
		Pipeline:   pipe,
		Dispatcher: disp,
	})
	a.SetSize(100, 28)

	// Spawn a live shell pane that produces 60 lines of history including a unique token.
	info, err := m.Spawn(mux.SpawnOptions{
		ID:      "pane-copy-1",
		Title:   "Copy Test Shell",
		Harness: "shell",
		Command: "i=1; while [ $i -le 60 ]; do echo \"LINE_$i alpha beta_token_$i gamma\"; i=$((i+1)); done; sleep 10",
		Cols:    80,
		Rows:    15,
	})
	if err != nil {
		t.Fatalf("spawn pane: %v", err)
	}
	_, _ = st.Upsert(ctx, "pane", info.ID, map[string]any{
		"title":     info.Title,
		"harness":   info.Harness,
		"runStatus": "running",
		"command":   info.Command,
	})

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if hist, err := m.SnapshotHistory(info.ID); err == nil && hist.Scrollback > 10 && strings.Contains(strings.Join(hist.Lines, "\n"), "LINE_60") {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	a.ui.page = pageAgents
	a.refreshCacheIfNeeded()

	// 1. Detached pane on Agents -> `ctrl+a [` enters copy mode!
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+a"})
	a.HandleKeyForTest(keymap.Key{Name: "[", Rune: '['})
	if a.ui.overlay != overlayCopyMode || a.copyMode == nil {
		t.Fatalf("expected ctrl+a [ from detached pane to open copy mode, got overlay=%q status=%q", a.ui.overlay, a.ui.statusMsg)
	}
	if a.copyMode.isReturnToLive() {
		t.Fatalf("expected returnToLive=false when opened from detached pane")
	}

	// Render a frame in copy mode to verify rendering works without panic.
	var buf bytes.Buffer
	if _, _, err := a.RenderFrame(&buf); err != nil {
		t.Fatalf("render copy mode frame: %v", err)
	}

	// Search backward with `?` for `beta_token_12`, verify jump, then yank line with `Enter`.
	a.HandleKeyForTest(keymap.Key{Name: "?", Rune: '?'})
	for _, r := range "beta_token_12" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if !strings.Contains(a.copyMode.currentLine(), "LINE_12") {
		t.Fatalf("expected backward search to land on LINE_12, got %q", a.copyMode.currentLine())
	}
	// Character-wise visual select (`v`, `e`) and yank (`y`) -> copies `beta_token_12` and exits to detached Normal mode!
	a.HandleKeyForTest(keymap.Key{Name: "v", Rune: 'v'})
	a.HandleKeyForTest(keymap.Key{Name: "e", Rune: 'e'})
	a.HandleKeyForTest(keymap.Key{Name: "y", Rune: 'y'})
	if a.ui.overlay != overlayNone {
		t.Fatalf("expected copy mode to close after yank, got overlay=%q", a.ui.overlay)
	}
	if a.ui.majorMode != "normal" {
		t.Fatalf("expected return to detached normal mode, got %q", a.ui.majorMode)
	}
	if a.ui.yankText != "beta_token_12" {
		t.Fatalf("expected yanked text %q, got %q", "beta_token_12", a.ui.yankText)
	}

	// 2. Attach live PTY (`i`) -> `ctrl+a [` enters copy mode with returnToLive=true!
	a.HandleKeyForTest(keymap.Key{Name: "i", Rune: 'i'})
	if a.ui.majorMode != "terminal" {
		t.Fatalf("expected live terminal attach, got mode=%q", a.ui.majorMode)
	}
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+a"})
	a.HandleKeyForTest(keymap.Key{Name: "[", Rune: '['})
	if a.ui.overlay != overlayCopyMode || a.copyMode == nil || !a.copyMode.isReturnToLive() {
		t.Fatalf("expected ctrl+a [ from live PTY to enter copy mode with returnToLive=true, got overlay=%q cm=%+v", a.ui.overlay, a.copyMode)
	}

	// Jump to top (`gg`), line-visual select 2 lines (`V`, `j`), yank (`y`) -> returns straight to LIVE PTY!
	a.HandleKeyForTest(keymap.Key{Name: "g", Rune: 'g'})
	a.HandleKeyForTest(keymap.Key{Name: "g", Rune: 'g'})
	if a.copyMode.cursorRow() != 0 {
		t.Fatalf("expected gg to move to row 0, got %d", a.copyMode.cursorRow())
	}
	a.HandleKeyForTest(keymap.Key{Name: "V", Rune: 'V'})
	a.HandleKeyForTest(keymap.Key{Name: "j", Rune: 'j'})
	a.HandleKeyForTest(keymap.Key{Name: "y", Rune: 'y'})
	if a.ui.overlay != overlayNone {
		t.Fatalf("expected copy mode closed after live yank, got overlay=%q", a.ui.overlay)
	}
	if a.ui.majorMode != "terminal" {
		t.Fatalf("expected return to live terminal mode after copy mode exit, got %q", a.ui.majorMode)
	}
	if !strings.Contains(a.ui.yankText, "\n") || !strings.Contains(a.ui.yankText, "LINE_1") || !strings.Contains(a.ui.yankText, "LINE_2") {
		t.Fatalf("expected 2-line visual yank containing LINE_1 and LINE_2, got %q", a.ui.yankText)
	}

	// 3. `ctrl+a [` from live PTY then `q` exits without copying and returns to live PTY!
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+a"})
	a.HandleKeyForTest(keymap.Key{Name: "[", Rune: '['})
	a.HandleKeyForTest(keymap.Key{Name: "q", Rune: 'q'})
	if a.ui.overlay != overlayNone || a.ui.majorMode != "terminal" {
		t.Fatalf("expected q from copy mode to return to live terminal, got overlay=%q mode=%q", a.ui.overlay, a.ui.majorMode)
	}
}

func findTextCellInRect(screen *render.Screen, r render.Rect, needle string) (x, y int, ok bool) {
	for ry := r.Y; ry < r.Y+r.H; ry++ {
		var sb strings.Builder
		for rx := r.X; rx < r.X+r.W; rx++ {
			c := screen.CellAt(rx, ry)
			if c.Width == 0 {
				continue
			}
			ch := c.Rune
			if ch == 0 {
				ch = ' '
			}
			sb.WriteRune(ch)
		}
		if idx := strings.Index(sb.String(), needle); idx >= 0 {
			runeCol := len([]rune(sb.String()[:idx]))
			return r.X + runeCol, ry, true
		}
	}
	return 0, 0, false
}

func spawnColoredCopyTestApp(t *testing.T) (*App, *store.Store, *mux.Multiplexer, mux.PaneInfo, domain.Record) {
	t.Helper()
	t.Setenv("MABUCHII_NO_EXEC", "1")
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	ctx := context.Background()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed defaults: %v", err)
	}
	cat := catalog.NewDefault()
	m := mux.New(nil)
	pipe := pipeline.NewEngine(st, m, nil)
	disp := dispatch.New(st, cat, m, pipe)
	a := New(Options{
		Store:      st,
		Catalog:    cat,
		Mux:        m,
		Pipeline:   pipe,
		Dispatcher: disp,
	})
	a.SetSize(110, 30)

	cmd := `printf '\033[1;38;2;255;90;40;48;2;12;34;56mCOLOR_RED_BOLD\033[0m plain\n'; ` +
		`printf '\033[38;5;46mGREEN_IDX\033[0m tail\n'; ` +
		`printf '\033[3;38;2;90;180;255mITALIC_BLUE\033[0m\n'; sleep 10`
	info, err := m.Spawn(mux.SpawnOptions{
		ID:      "pane-color-1",
		Title:   "Colored Copy Pane",
		Harness: "shell",
		Command: cmd,
		Cols:    80,
		Rows:    16,
	})
	if err != nil {
		t.Fatalf("spawn pane: %v", err)
	}
	rec, err := st.Upsert(ctx, "pane", info.ID, map[string]any{
		"title":     info.Title,
		"harness":   info.Harness,
		"runStatus": "running",
		"command":   info.Command,
	})
	if err != nil {
		t.Fatalf("upsert pane: %v", err)
	}

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if txt, err := m.SnapshotText(info.ID); err == nil && strings.Contains(txt, "ITALIC_BLUE") {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	return a, st, m, info, rec
}

func TestCopyModeInlinePreservesColorsAndViewportRect(t *testing.T) {
	a, st, m, info, _ := spawnColoredCopyTestApp(t)
	defer st.Close()
	defer m.StopAll()

	a.ui.page = pageAgents
	a.refreshCacheIfNeeded()

	// Render a detached Agents frame first to record the exact pane viewport rect.
	var buf bytes.Buffer
	if _, _, err := a.RenderFrame(&buf); err != nil {
		t.Fatalf("render agents frame: %v", err)
	}
	wantRect, ok := a.terms.lastRect(info.ID)
	if !ok || wantRect.W < 20 || wantRect.H < 6 {
		t.Fatalf("expected recorded Agents pane viewport rect, got %+v ok=%v", wantRect, ok)
	}

	// Open copy mode via ctrl+a [ and render inline.
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+a"})
	a.HandleKeyForTest(keymap.Key{Name: "[", Rune: '['})
	if a.copyMode == nil || a.ui.overlay != overlayCopyMode {
		t.Fatalf("expected copy mode active, got overlay=%q", a.ui.overlay)
	}
	// Move cursor to row 2 so rows 0 and 1 are unselected and cursor doesn't cover row 0 cell 0.
	a.HandleKeyForTest(keymap.Key{Name: "g", Rune: 'g'})
	a.HandleKeyForTest(keymap.Key{Name: "g", Rune: 'g'})
	a.HandleKeyForTest(keymap.Key{Name: "j", Rune: 'j'})
	a.HandleKeyForTest(keymap.Key{Name: "j", Rune: 'j'})

	buf.Reset()
	if _, _, err := a.RenderFrame(&buf); err != nil {
		t.Fatalf("render inline copy mode frame: %v", err)
	}
	if !a.copyMode.isInline() {
		t.Fatalf("expected copy mode to render inline inside Agents pane viewport")
	}
	if gotRect := a.copyMode.renderedRect(); gotRect != wantRect {
		t.Fatalf("inline copy rect = %+v, want exact pane viewport rect %+v", gotRect, wantRect)
	}
	if a.ui.overlayRect != (render.Rect{}) {
		t.Fatalf("expected empty overlayRect for page-inline copy mode, got %+v", a.ui.overlayRect)
	}

	// Verify truecolor FG/BG/Bold preserved on row 0 inside the viewport rect.
	rx, ry, found := findTextCellInRect(a.screen, wantRect, "COLOR_RED_BOLD")
	if !found {
		t.Fatalf("expected COLOR_RED_BOLD inside inline rect %+v", wantRect)
	}
	cRed := a.screen.CellAt(rx, ry)
	if cRed.FG != vt.RGB(255, 90, 40) || cRed.BG != vt.RGB(12, 34, 56) || cRed.Attrs&vt.AttrBold == 0 {
		t.Fatalf("COLOR_RED_BOLD cell = %+v, want RGB(255,90,40) on RGB(12,34,56) Bold", cRed)
	}

	// Verify 256-color indexed FG preserved on row 1.
	gx, gy, found := findTextCellInRect(a.screen, wantRect, "GREEN_IDX")
	if !found {
		t.Fatalf("expected GREEN_IDX inside inline rect %+v", wantRect)
	}
	if cGreen := a.screen.CellAt(gx, gy); cGreen.FG != vt.Indexed(46) {
		t.Fatalf("GREEN_IDX cell FG = %v, want Indexed(46)", cGreen.FG)
	}

	// Verify 1-line inline COPY footer bar at bottom of viewport rect.
	footerRect := render.Rect{X: wantRect.X, Y: wantRect.Y + wantRect.H - 1, W: wantRect.W, H: 1}
	if _, _, hasCopy := findTextCellInRect(a.screen, footerRect, "COPY"); !hasCopy {
		t.Fatalf("expected COPY footer badge on bottom line of inline rect %+v", footerRect)
	}

	// Select characters 0..2 on row 0 (`gg`, `v`, `l`, `l`): selected cells get FocusBg while
	// preserving syntax FG, and unselected cells keep their full original VT colors.
	a.HandleKeyForTest(keymap.Key{Name: "g", Rune: 'g'})
	a.HandleKeyForTest(keymap.Key{Name: "g", Rune: 'g'})
	a.HandleKeyForTest(keymap.Key{Name: "v", Rune: 'v'})
	a.HandleKeyForTest(keymap.Key{Name: "l", Rune: 'l'})
	a.HandleKeyForTest(keymap.Key{Name: "l", Rune: 'l'})
	buf.Reset()
	if _, _, err := a.RenderFrame(&buf); err != nil {
		t.Fatalf("render visual selection frame: %v", err)
	}
	pal := a.ui.cache.palette
	selCell := a.screen.CellAt(rx, ry)
	if selCell.BG != pal.FocusBg || selCell.FG != vt.RGB(255, 90, 40) {
		t.Fatalf("selected cell = %+v, want BG=FocusBg(%v) and preserved FG=RGB(255,90,40)", selCell, pal.FocusBg)
	}
	unselCell := a.screen.CellAt(rx+5, ry)
	if unselCell.FG != vt.RGB(255, 90, 40) || unselCell.BG != vt.RGB(12, 34, 56) {
		t.Fatalf("unselected cell = %+v, want original RGB(255,90,40) on RGB(12,34,56)", unselCell)
	}

	// Yank visual selection and verify exit.
	a.HandleKeyForTest(keymap.Key{Name: "y", Rune: 'y'})
	if a.ui.overlay != overlayNone || a.ui.yankText != "COL" {
		t.Fatalf("expected clean yank of COL, got overlay=%q yank=%q", a.ui.overlay, a.ui.yankText)
	}
}

func TestCopyModeModalFallbackSettingAndNoViewportPreservesColor(t *testing.T) {
	a, st, m, info, _ := spawnColoredCopyTestApp(t)
	defer st.Close()
	defer m.StopAll()
	ctx := context.Background()

	// Part A: opt-out ui.copy_mode_inline = false falls back to modal WITH full colors preserved.
	if _, err := st.Upsert(ctx, "setting", "ui.copy_mode_inline", map[string]any{"value": false}); err != nil {
		t.Fatalf("set ui.copy_mode_inline=false: %v", err)
	}
	a.ui.page = pageAgents
	a.refreshCacheIfNeeded()

	a.openCopyMode(info.ID, false, false)
	a.HandleKeyForTest(keymap.Key{Name: "G", Rune: 'G'})
	var buf bytes.Buffer
	if _, _, err := a.RenderFrame(&buf); err != nil {
		t.Fatalf("render modal fallback frame: %v", err)
	}
	if a.copyMode.isInline() {
		t.Fatalf("expected modal fallback when ui.copy_mode_inline=false")
	}
	modalRect := a.copyMode.renderedRect()
	rx, ry, found := findTextCellInRect(a.screen, modalRect, "COLOR_RED_BOLD")
	if !found {
		t.Fatalf("expected COLOR_RED_BOLD in modal fallback rect %+v", modalRect)
	}
	if c := a.screen.CellAt(rx, ry); c.FG != vt.RGB(255, 90, 40) || c.BG != vt.RGB(12, 34, 56) {
		t.Fatalf("modal fallback lost VT colors: got %+v", c)
	}
	a.closeCopyMode()

	// Part B: ui.copy_mode_inline = true on a page with NO terminal viewport (Tasks) falls back to modal WITH colors.
	if _, err := st.Upsert(ctx, "setting", "ui.copy_mode_inline", map[string]any{"value": true}); err != nil {
		t.Fatalf("set ui.copy_mode_inline=true: %v", err)
	}
	a.ui.page = pageTasks
	a.refreshCacheIfNeeded()

	a.openCopyMode(info.ID, false, false)
	a.HandleKeyForTest(keymap.Key{Name: "G", Rune: 'G'})
	buf.Reset()
	if _, _, err := a.RenderFrame(&buf); err != nil {
		t.Fatalf("render no-viewport fallback frame: %v", err)
	}
	if a.copyMode.isInline() {
		t.Fatalf("expected modal fallback when no terminal viewport is visible on screen")
	}
	modalRect = a.copyMode.renderedRect()
	rx, ry, found = findTextCellInRect(a.screen, modalRect, "GREEN_IDX")
	if !found {
		t.Fatalf("expected GREEN_IDX in no-viewport modal fallback")
	}
	if c := a.screen.CellAt(rx, ry); c.FG != vt.Indexed(46) {
		t.Fatalf("no-viewport modal fallback lost indexed color: got %+v", c)
	}
}

func TestCopyModeInlineInCardModalPTY(t *testing.T) {
	a, st, m, info, rec := spawnColoredCopyTestApp(t)
	defer st.Close()
	defer m.StopAll()

	a.ui.page = pageFeed
	a.refreshCacheIfNeeded()
	a.openCardModal(rec)
	// Switch card modal to PTY view (view 2).
	a.tellModal(overlayCard, feed.CycleView())
	a.tellModal(overlayCard, feed.CycleView())

	var buf bytes.Buffer
	if _, _, err := a.RenderFrame(&buf); err != nil {
		t.Fatalf("render card modal PTY frame: %v", err)
	}
	cardPTYRect, ok := a.terms.lastRect(info.ID)
	if !ok {
		t.Fatalf("expected Card modal PTY viewport registered")
	}

	// Enter copy mode from inside Card modal.
	a.openCopyMode(info.ID, false, true)
	a.HandleKeyForTest(keymap.Key{Name: "G", Rune: 'G'})
	buf.Reset()
	if _, _, err := a.RenderFrame(&buf); err != nil {
		t.Fatalf("render card modal inline copy mode: %v", err)
	}
	if !a.copyMode.isInline() {
		t.Fatalf("expected inline copy mode inside Card modal PTY")
	}
	if got := a.copyMode.renderedRect(); got != cardPTYRect {
		t.Fatalf("card modal inline copy rect = %+v, want %+v", got, cardPTYRect)
	}
	rx, ry, found := findTextCellInRect(a.screen, cardPTYRect, "COLOR_RED_BOLD")
	if !found {
		t.Fatalf("expected COLOR_RED_BOLD inside card modal PTY rect %+v", cardPTYRect)
	}
	if c := a.screen.CellAt(rx, ry); c.FG != vt.RGB(255, 90, 40) {
		t.Fatalf("card modal inline copy lost RGB color: got %+v", c)
	}

	// Exiting copy mode with q returns cleanly to overlayCard.
	a.HandleKeyForTest(keymap.Key{Name: "q", Rune: 'q'})
	if a.ui.overlay != overlayCard {
		t.Fatalf("expected q to return to overlayCard, got %q", a.ui.overlay)
	}
}

type styledOnlyFakeMux struct {
	mux.Backend
	rows [][]vt.Cell
}

func (f *styledOnlyFakeMux) SnapshotStyledLines(id string) ([][]vt.Cell, error) {
	return f.rows, nil
}

func TestCopyModeStyledSnapshotterOptionalInterface(t *testing.T) {
	fg := vt.RGB(10, 220, 140)
	fake := &styledOnlyFakeMux{
		rows: [][]vt.Cell{
			{
				{Rune: 'O', FG: fg, Width: 1},
				{Rune: 'K', FG: fg, Width: 1},
			},
		},
	}
	hist, ok := mux.SnapshotCopyHistory(fake, "pane-1")
	if !ok || len(hist.Lines) != 1 || hist.Lines[0] != "OK" {
		t.Fatalf("unexpected SnapshotCopyHistory result: ok=%v hist=%+v", ok, hist)
	}
	if len(hist.Styled) != 1 || hist.Styled[0][0].FG != fg {
		t.Fatalf("expected styled cells preserved via optional styledSnapshotter, got %+v", hist.Styled)
	}
}

func TestCopyModeOEditMotionsVisualFindSearchAndReadOnly(t *testing.T) {
	lines := []string{
		"alpha foo-bar baz qux",
		"second line with target_one and target_two",
		"third line with target_three",
	}
	press := func(cm *copyModeState, name string, r rune) (bool, string, bool, string) {
		return cm.handleKey(keymap.Key{Name: name, Rune: r})
	}

	// 1. WORD motion (W), char find (f + q must find 'q' instead of quitting!), and visual yank.
	cm := newCopyModeState("p1", "test", lines, nil, 0, 0, 0, 10, false, false)
	if closeNow, _, _, _ := press(cm, "f", 'f'); closeNow {
		t.Fatal("f should wait for char, not close")
	}
	if closeNow, _, _, _ := press(cm, "q", 'q'); closeNow {
		t.Fatal("fq should find 'q' on the line, not quit copy mode")
	}
	press(cm, "v", 'v')
	press(cm, "e", 'e')
	closeNow, yanked, hasYank, _ := press(cm, "y", 'y')
	if !closeNow || !hasYank || yanked != "qux" {
		t.Fatalf("fq + vey = (close=%v, hasYank=%v, yanked=%q), want qux", closeNow, hasYank, yanked)
	}

	// 2. Counted motion + space visual toggle + o anchor swap + esc leaves visual without closing.
	cm = newCopyModeState("p1", "test", lines, nil, 0, 0, 0, 10, false, false)
	press(cm, "2", '2')
	press(cm, "W", 'W') // skips "alpha " and "foo-bar " -> lands on "baz"
	press(cm, "space", ' ')
	press(cm, "e", 'e')
	press(cm, "o", 'o') // swap anchor/cursor
	if closeNow, _, _, _ := press(cm, "esc", 0); closeNow {
		t.Fatal("first esc in visual mode should cancel selection, not close")
	}
	if closeNow, _, _, _ := press(cm, "esc", 0); !closeNow {
		t.Fatal("second esc in normal mode should close copy mode")
	}

	// 3. Read-only invariant: mutating Vim keys (i, d, x, c, p, r) never alter buffer text.
	cm = newCopyModeState("p1", "test", lines, nil, 0, 0, 0, 10, false, false)
	for _, k := range []string{"i", "x", "d", "d", "c", "c", "p"} {
		press(cm, k, rune(k[0]))
	}
	if cm.currentLine() != lines[0] {
		t.Fatalf("read-only copy mode mutated line: got %q, want %q", cm.currentLine(), lines[0])
	}

	// 4. Forward search `/` with `n` and `N`, plus `Y` line yank.
	press(cm, "/", '/')
	for _, r := range "target_" {
		press(cm, string(r), r)
	}
	press(cm, "enter", 0)
	if cm.cursorRow() != 1 {
		t.Fatalf("forward search landed on row %d, want 1", cm.cursorRow())
	}
	press(cm, "n", 'n') // target_two on row 1
	press(cm, "n", 'n') // target_three on row 2
	if cm.cursorRow() != 2 {
		t.Fatalf("n advanced to row %d, want 2", cm.cursorRow())
	}
	press(cm, "N", 'N') // back to row 1
	if cm.cursorRow() != 1 {
		t.Fatalf("N stepped back to row %d, want 1", cm.cursorRow())
	}
	closeNow, yanked, hasYank, _ = press(cm, "Y", 'Y')
	if !closeNow || !hasYank || yanked != lines[1] {
		t.Fatalf("Y = (close=%v, hasYank=%v, yanked=%q), want %q", closeNow, hasYank, yanked, lines[1])
	}
}
