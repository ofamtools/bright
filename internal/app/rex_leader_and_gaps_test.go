package app

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
)

func TestMuxLeaderSettingDrivesLivePTYAndBindings(t *testing.T) {
	mb := &spyMuxBackend{
		panes: map[string]mux.PaneInfo{
			"pane-1": {ID: "pane-1", Title: "Shell", Status: "running", Alive: true},
		},
	}
	a, _ := newClipboardTestApp(t, mb)

	setLeader := func(leader string) {
		t.Helper()
		if _, err := a.store.Upsert(context.Background(), "setting", domain.MuxLeaderSetting, map[string]any{"value": leader}); err != nil {
			t.Fatalf("set mux.leader=%q: %v", leader, err)
		}
		a.refreshCacheIfNeeded()
	}

	for _, tc := range []struct {
		leader  string
		literal []byte
	}{
		{"ctrl+g", []byte{0x07}},
		{"ctrl+space", []byte{0x00}},
		{"ctrl+b", []byte{0x02}},
	} {
		t.Run(tc.leader, func(t *testing.T) {
			setLeader(tc.leader)
			a.ui.page = pageAgents
			a.ui.majorMode = "terminal"
			a.ui.activeTermPaneID = "pane-1"
			mb.writes = nil

			// 1. ctrl+a passes straight through to PTY when leader != ctrl+a!
			a.HandleKeyForTest(keymap.Key{Name: "ctrl+a", Raw: []byte{0x01}})
			if a.ui.leaderPending {
				t.Fatalf("ctrl+a must not arm leader when mux.leader=%q", tc.leader)
			}
			if got := mb.writes["pane-1"]; len(got) != 1 || !bytes.Equal(got[0], []byte{0x01}) {
				t.Fatalf("expected literal ctrl+a forwarded to PTY, got %x", got)
			}

			// 2. <leader> <leader> forwards literal leader bytes to PTY!
			mb.writes = nil
			a.HandleKeyForTest(keymap.Key{Name: tc.leader, Raw: tc.literal})
			if !a.ui.leaderPending {
				t.Fatalf("expected leaderPending after %q", tc.leader)
			}
			a.HandleKeyForTest(keymap.Key{Name: tc.leader, Raw: tc.literal})
			if a.ui.leaderPending || a.ui.majorMode != "terminal" {
				t.Fatalf("double-tap leader must stay attached; pending=%v mode=%q", a.ui.leaderPending, a.ui.majorMode)
			}
			if got := mb.writes["pane-1"]; len(got) != 1 || !bytes.Equal(got[0], tc.literal) {
				t.Fatalf("double-tap %q PTY write = %x, want %x", tc.leader, got, tc.literal)
			}

			// 3. <leader> z zooms without detaching!
			wasZoomed := a.agentsZoomed()
			a.HandleKeyForTest(keymap.Key{Name: tc.leader, Raw: tc.literal})
			a.HandleKeyForTest(keymap.Key{Name: "z", Rune: 'z', Raw: []byte("z")})
			if a.ui.majorMode != "terminal" || a.agentsZoomed() == wasZoomed {
				t.Fatalf("%s z must toggle zoom while attached: mode=%q zoomed=%v", tc.leader, a.ui.majorMode, a.agentsZoomed())
			}

			// 4. <leader> d detaches cleanly!
			a.HandleKeyForTest(keymap.Key{Name: tc.leader, Raw: tc.literal})
			a.HandleKeyForTest(keymap.Key{Name: "d", Rune: 'd', Raw: []byte("d")})
			if a.ui.majorMode != "normal" {
				t.Fatalf("%s d must detach, got mode=%q", tc.leader, a.ui.majorMode)
			}

			// The leader reaches the actions that send text to the pane, too.
			for key, overlay := range map[string]overlayKind{"'": overlayDictation, "p": overlayPicker} {
				a.ui.attachTerminal("pane-1")
				a.HandleKeyForTest(keymap.Key{Name: tc.leader, Raw: tc.literal})
				a.HandleKeyForTest(keymap.Key{Name: key, Rune: rune(key[0]), Raw: []byte(key)})
				if a.ui.overlay != overlay {
					t.Fatalf("%s %s opened %q, want %q", tc.leader, key, a.ui.overlay, overlay)
				}
				pressKeys(a, "esc", "esc")
			}

			// 5. <leader> ctrl+[ (decoded from Kitty CSI-u \x1b[91;5u) detaches cleanly!
			a.ui.majorMode = "terminal"
			a.ui.activeTermPaneID = "pane-1"
			a.HandleKeyForTest(keymap.Key{Name: tc.leader, Raw: tc.literal})
			ctrlBracket := keymap.DecodeKeys([]byte("\x1b[91;5u"))[0]
			a.HandleKeyForTest(ctrlBracket)
			if a.ui.majorMode != "normal" {
				t.Fatalf("%s ctrl+[ must detach, got mode=%q", tc.leader, a.ui.majorMode)
			}
		})
	}

	// Verify mux.leader="ctrl+b" does NOT hijack normal-mode ctrl+b page-up motion.
	setLeader("ctrl+b")
	a.ui.majorMode = "normal"
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+b", Raw: []byte{0x02}})
	if a.keymap.Pending() != "" {
		t.Fatalf("ctrl+b in normal mode must not become a pending chord when mux.leader=ctrl+b, pending=%q", a.keymap.Pending())
	}
}

func TestCustomLivePaneChordBindingRunsAtRuntime(t *testing.T) {
	mb := &spyMuxBackend{
		panes: map[string]mux.PaneInfo{
			"pane-1": {ID: "pane-1", Title: "Shell", Status: "running", Alive: true},
		},
	}
	a, _ := newClipboardTestApp(t, mb)
	if _, err := a.store.Upsert(context.Background(), "binding", "bind.custom.live_help", map[string]any{
		"key":     "ctrl+a ?",
		"mode":    "minor.pane.live",
		"action":  "ui.help.open",
		"label":   "live help",
		"when":    "liveAttach",
		"builtin": false,
		"enabled": true,
	}); err != nil {
		t.Fatal(err)
	}
	a.refreshCacheIfNeeded()
	a.ui.majorMode = "terminal"
	a.ui.activeTermPaneID = "pane-1"

	a.HandleKeyForTest(keymap.Key{Name: "ctrl+a", Raw: []byte{0x01}})
	a.HandleKeyForTest(keymap.Key{Name: "?", Rune: '?', Raw: []byte("?")})
	if a.ui.overlay != overlayHelp {
		t.Fatalf("custom minor.pane.live chord ctrl+a ? expected overlayHelp, got %q", a.ui.overlay)
	}
}

func TestCustomNormalBindingBeatsPageLocalKey(t *testing.T) {
	a, _ := newClipboardTestApp(t, nil)
	if _, err := a.store.Upsert(context.Background(), "binding", "bind.custom.y_help", map[string]any{
		"key":     "Y",
		"mode":    "normal",
		"action":  "ui.help.open",
		"label":   "custom help",
		"builtin": false,
		"enabled": true,
	}); err != nil {
		t.Fatal(err)
	}
	a.refreshCacheIfNeeded()
	a.ui.page = pageTasks
	a.ui.majorMode = "normal"

	a.HandleKeyForTest(keymap.Key{Name: "Y", Rune: 'Y', Raw: []byte("Y")})
	if a.ui.overlay != overlayHelp {
		t.Fatalf("custom normal binding on Y must beat pageTasks Today toggle; got overlay=%q", a.ui.overlay)
	}
}

func TestFocusedDotMinorKeyRunsBeforePageKey(t *testing.T) {
	a, _ := newClipboardTestApp(t, nil)
	ctx := context.Background()
	taskRec, err := a.store.Create(ctx, "task", "task-dot-1", map[string]any{"title": "Ship fix", "status": "todo"})
	if err != nil {
		t.Fatal(err)
	}
	docRec, err := a.store.Create(ctx, "document", "doc-dot-1", map[string]any{"title": "Spec", "body": "Details"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.store.Relate(ctx, taskRec.Ref(), "has_artifact", docRec.Ref(), nil); err != nil {
		t.Fatal(err)
	}
	a.refreshCacheIfNeeded()
	a.ui.page = pageTasks
	a.ui.majorMode = "normal"
	a.syncFocusedDots()

	beforeTasks := len(a.ui.cache.tasks)
	// Step into the linked document dot and press `o` (minor.document -> document.open, NOT tasks new blank task).
	a.HandleKeyForTest(keymap.Key{Name: ".", Rune: '.', Raw: []byte(".")})
	if !a.dots.HasFocus() {
		t.Fatalf("expected dot focus after '.'")
	}
	a.HandleKeyForTest(keymap.Key{Name: "o", Rune: 'o', Raw: []byte("o")})
	a.refreshCacheIfNeeded()
	if got := len(a.ui.cache.tasks); got != beforeTasks {
		t.Fatalf("pressing 'o' on focused document dot created a task (%d -> %d)", beforeTasks, got)
	}
}

func TestCtrlINavigatesForward(t *testing.T) {
	a, _ := newClipboardTestApp(t, nil)
	a.ui.page = pageFocus
	a.pushNavHistory()
	a.ui.page = pageTasks
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+o", Raw: []byte{0x0f}})
	if a.ui.page != pageFocus {
		t.Fatalf("ctrl+o expected pageFocus, got %q", a.ui.page)
	}
	ctrlI := keymap.DecodeKeys([]byte("\x1b[105;5u"))[0]
	a.HandleKeyForTest(ctrlI)
	if a.ui.page != pageTasks {
		t.Fatalf("ctrl+i expected pageTasks, got %q", a.ui.page)
	}
}

func TestFailedChordCancelsCleanlyOnTasks(t *testing.T) {
	a, _ := newClipboardTestApp(t, nil)
	ctx := context.Background()
	if _, err := a.store.Create(ctx, "task", "task-chord-1", map[string]any{"title": "Keep me", "status": "todo"}); err != nil {
		t.Fatal(err)
	}
	a.refreshCacheIfNeeded()
	a.ui.page = pageTasks
	a.ui.majorMode = "normal"

	a.HandleKeyForTest(keymap.Key{Name: "z", Rune: 'z', Raw: []byte("z")})
	a.HandleKeyForTest(keymap.Key{Name: "d", Rune: 'd', Raw: []byte("d")})

	rec, err := a.store.Get(ctx, domain.Ref{Kind: "task", ID: "task-chord-1"})
	if err != nil {
		t.Fatal(err)
	}
	if rec.BoolProp("archived") {
		t.Fatalf("failed chord z d archived the task")
	}
	if !strings.Contains(a.ui.statusMsg, "z d") {
		t.Fatalf("expected failed chord status mentioning 'z d', got %q", a.ui.statusMsg)
	}
}
