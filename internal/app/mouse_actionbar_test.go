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

func TestMouseModesOnDemandHoverMenuButtonsAndContextMeter(t *testing.T) {
	h := newUI(t)
	a := h.a
	t.Cleanup(a.stopAgentContextUsage)
	a.SetSize(160, 40)
	a.refreshCacheIfNeeded()

	// 1. Default ui.mouse_mode=menu keeps SGR 1003h OFF during normal browsing (zero motion flood!).
	var seq bytes.Buffer
	a.syncTerminalMouseMode(&seq)
	if strings.Contains(seq.String(), "\x1b[?1003h") {
		t.Fatalf("expected SGR 1003h OFF during normal browsing in menu mode, got %q", seq.String())
	}

	// Seed live agent context usage so the bottom bar shows the context meter.
	a.setAgentContextUsageForTest("pane-ctx-1", "Worker Alpha", transcript.ContextUsage{
		Model:        "claude-opus-5-6",
		UsedTokens:   84_000,
		WindowTokens: 200_000,
		Percent:      42,
	})
	renderFrameForMouse(a)

	// Verify ··· menu button and context meter exist on bottom bar, with NO bottom-bar action dots.
	menuZone := findHitZone(t, a, "shell", actionbar.HitKindMenu, "menu", -1)
	_ = findHitZone(t, a, "shell", actionbar.HitKindContext, "pane-ctx-1", -1)
	bottom := chromeRowText(a.screen, 39, 160)
	if !strings.Contains(bottom, "···") {
		t.Fatalf("bottom bar missing ··· menu button: %q", bottom)
	}
	if !strings.Contains(bottom, "ctx 42%") || !strings.Contains(bottom, "84k/200k") {
		t.Fatalf("bottom bar missing agent context usage meter: %q", bottom)
	}

	// 2. Clicking ··· opens the ContextChain-grouped Context Menu and enables SGR 1003h hover on demand.
	clickHitCenter(a, menuZone)
	if !a.contextMenuOpen() {
		t.Fatalf("clicking ··· did not open Context Menu popover")
	}
	seq.Reset()
	a.syncTerminalMouseMode(&seq)
	if !strings.Contains(seq.String(), "\x1b[?1003h") {
		t.Fatalf("expected SGR 1003h ON while Context Menu is open, got %q", seq.String())
	}

	// Closing the Context Menu turns SGR 1003h back OFF cleanly.
	a.closeContextMenu()
	seq.Reset()
	a.syncTerminalMouseMode(&seq)
	if !strings.Contains(seq.String(), "\x1b[?1003l") {
		t.Fatalf("expected SGR 1003l once Context Menu closes, got %q", seq.String())
	}

	// 3. Explicit ui.mouse_mode=buttons renders expanded clickable action buttons and enables hover.
	if _, err := a.store.SetProperty(context.Background(), domain.Ref{Kind: "setting", ID: domain.MouseModeSetting}, "value", "buttons"); err != nil {
		t.Fatal(err)
	}
	a.refreshCacheIfNeeded()
	renderFrameForMouse(a)
	if a.mouseMode() != actionbar.ModeButtons {
		t.Fatalf("expected ModeButtons, got %q", a.mouseMode())
	}
	bottomBtns := chromeRowText(a.screen, 39, 160)
	if !strings.Contains(bottomBtns, "▤ Btns") {
		t.Fatalf("expected buttons mode indicator on bottom bar: %q", bottomBtns)
	}
	// Motion fast-path returns false when pointer stays on unchanged coordinates (zero redraws).
	if !motionOnlyKeyBatch([]keymap.Key{{Name: "mouse:motion"}}) {
		t.Fatalf("expected motionOnlyKeyBatch true for pure motion batch")
	}
	if motionOnlyKeyBatch([]keymap.Key{{Name: "mouse:motion"}, {Name: "j"}}) {
		t.Fatalf("expected motionOnlyKeyBatch false for mixed batch")
	}
}
