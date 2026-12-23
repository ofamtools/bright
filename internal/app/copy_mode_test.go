package app

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"bright/internal/catalog"
	"bright/internal/dispatch"
	"bright/internal/keymap"
	"bright/internal/mux"
	"bright/internal/pipeline"
	"bright/internal/store"
)

func TestTerminalCopyModeLiveAndDetachedWithCtrlABracket(t *testing.T) {
	t.Setenv("BRIGHT_NO_EXEC", "1")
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
	a.ui.agentIdx = 0
	a.ui.agentContextFocus = false
	a.refreshCacheIfNeeded()

	// 1. Detached pane on Agents -> `ctrl+a [` enters copy mode!
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+a"})
	a.HandleKeyForTest(keymap.Key{Name: "[", Rune: '['})
	if a.ui.overlay != overlayCopyMode || a.ui.copyMode == nil {
		t.Fatalf("expected ctrl+a [ from detached pane to open copy mode, got overlay=%q status=%q", a.ui.overlay, a.ui.statusMsg)
	}
	if a.ui.copyMode.isReturnToLive() {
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
	if !strings.Contains(a.ui.copyMode.currentLine(), "LINE_12") {
		t.Fatalf("expected backward search to land on LINE_12, got %q", a.ui.copyMode.currentLine())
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
	if a.ui.overlay != overlayCopyMode || a.ui.copyMode == nil || !a.ui.copyMode.isReturnToLive() {
		t.Fatalf("expected ctrl+a [ from live PTY to enter copy mode with returnToLive=true, got overlay=%q cm=%+v", a.ui.overlay, a.ui.copyMode)
	}

	// Jump to top (`gg`), line-visual select 2 lines (`V`, `j`), yank (`y`) -> returns straight to LIVE PTY!
	a.HandleKeyForTest(keymap.Key{Name: "g", Rune: 'g'})
	a.HandleKeyForTest(keymap.Key{Name: "g", Rune: 'g'})
	if a.ui.copyMode.cursorRow() != 0 {
		t.Fatalf("expected gg to move to row 0, got %d", a.ui.copyMode.cursorRow())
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
