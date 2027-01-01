package app

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/o-agentkit/transcript"
	"ofam.dev/o-tui/actionbar"
)

func init() {
	appContextUsage.SetAutoStart(false)
}

func TestMouseModesHoverDotsButtonsMenuAndContextMeter(t *testing.T) {
	h := newUI(t)
	a := h.a
	t.Cleanup(a.stopAgentContextUsage)
	a.SetSize(160, 40)
	a.refreshCacheIfNeeded()

	// 1. Default ui.mouse_mode=dots enables SGR 1003h hover tracking when syncing terminal mode.
	var seq bytes.Buffer
	a.syncTerminalMouseMode(&seq)
	if !strings.Contains(seq.String(), "\x1b[?1003h") {
		t.Fatalf("expected SGR 1003h hover tracking in dots mode, got %q", seq.String())
	}

	// Seed live agent context usage so the bottom bar shows the context meter.
	a.setAgentContextUsageForTest("pane-ctx-1", "Worker Alpha", transcript.ContextUsage{
		Model:        "claude-opus-5-6",
		UsedTokens:   84_000,
		WindowTokens: 200_000,
		Percent:      42,
	})
	renderFrameForMouse(a)

	// Verify ··· menu button, mode toggle, action dots, and context meter hit zones exist.
	menuZone := findHitZone(t, a, "shell", actionbar.HitKindMenu, "menu", -1)
	modeZone := findHitZone(t, a, "shell", actionbar.HitKindModeToggle, "", -1)
	ctxZone := findHitZone(t, a, "shell", actionbar.HitKindContext, "pane-ctx-1", -1)
	dotZone := findHitZone(t, a, "shell", actionbar.HitKindAction, "", 0)

	// 2. Hovering an action dot updates the designated hover readout area on the bottom bar.
	a.HandleKeyForTest(keymap.Key{
		Name: "mouse:motion",
		Mouse: keymap.MouseEvent{
			Kind: keymap.MouseRelease,
			X:    dotZone.Rect.X,
			Y:    dotZone.Rect.Y,
		},
	})
	renderFrameForMouse(a)
	bottom := chromeRowText(a.screen, 39, 160)
	if !strings.Contains(bottom, "···") {
		t.Fatalf("bottom bar missing ··· menu button: %q", bottom)
	}
	if !strings.Contains(bottom, "ctx 42%") || !strings.Contains(bottom, "84k/200k") {
		t.Fatalf("bottom bar missing agent context usage meter: %q", bottom)
	}
	if !strings.Contains(bottom, "│") {
		t.Fatalf("bottom bar missing designated hover readout separator: %q", bottom)
	}

	// Hovering context meter reveals pane title & token breakdown in readout.
	a.HandleKeyForTest(keymap.Key{
		Name: "mouse:motion",
		Mouse: keymap.MouseEvent{
			Kind: keymap.MouseRelease,
			X:    ctxZone.Rect.X,
			Y:    ctxZone.Rect.Y,
		},
	})
	renderFrameForMouse(a)
	bottomCtxHover := chromeRowText(a.screen, 39, 160)
	if !strings.Contains(bottomCtxHover, "Worker Alpha") {
		t.Fatalf("hovering context meter did not show pane title in readout: %q", bottomCtxHover)
	}

	// 3. Clicking the mode toggle chip flips dots -> buttons mode.
	clickHitCenter(a, modeZone)
	renderFrameForMouse(a)
	if a.mouseMode() != actionbar.ModeButtons {
		t.Fatalf("expected ModeButtons after clicking mode toggle, got %q", a.mouseMode())
	}
	bottomBtns := chromeRowText(a.screen, 39, 160)
	if !strings.Contains(bottomBtns, "▤ Btns") {
		t.Fatalf("expected buttons mode indicator on bottom bar: %q", bottomBtns)
	}

	// 4. Clicking ··· opens the rich multi-column Context Menu with live hover Inspector.
	// Re-query the hit zone after step 3's status toast shifted the bottom bar right.
	menuZone = findHitZone(t, a, "shell", actionbar.HitKindMenu, "menu", -1)
	clickHitCenter(a, menuZone)
	if !a.contextMenuOpen() {
		t.Fatalf("clicking ··· did not open Context Menu popover")
	}

	// 5. Opt-out ui.mouse_mode=off disables SGR 1003h hover tracking cleanly once menu closes.
	a.closeContextMenu()
	if _, err := a.store.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: domain.MouseModeSetting}, "value", "off"); err != nil {
		t.Fatal(err)
	}
	a.refreshCacheIfNeeded()
	seq.Reset()
	a.syncTerminalMouseMode(&seq)
	if !strings.Contains(seq.String(), "\x1b[?1003l") {
		t.Fatalf("expected SGR 1003l when ui.mouse_mode=off, got %q", seq.String())
	}
}
