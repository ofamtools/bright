package app

import (
	"context"
	"path/filepath"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
)

func TestTrackLiveTerminalTurnInputIgnoresVimExitZZ(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	a := newTestAppWithStore(t, st)

	// 1. User opens vim from inside an agent pane (ChildFront=true, AltEpoch=1),
	// presses Esc, types ZZ to save & quit, then vim exits (ChildFront=false, AltEpoch=2),
	// and user hits Enter in the agent. No "ZZ" turn may be created.
	vimPane := mux.PaneInfo{ID: "pane-vim", Harness: "antigravity", ChildFront: true, AltEpoch: 1}
	a.trackLiveTerminalTurnInput(vimPane, keymap.Key{Name: "esc"})
	a.trackLiveTerminalTurnInput(vimPane, keymap.Key{Name: "Z", Rune: 'Z', Raw: []byte("Z")})
	a.trackLiveTerminalTurnInput(vimPane, keymap.Key{Name: "Z", Rune: 'Z', Raw: []byte("Z")})

	agentPane := mux.PaneInfo{ID: "pane-vim", Harness: "antigravity", ChildFront: false, AltEpoch: 2}
	a.trackLiveTerminalTurnInput(agentPane, keymap.Key{Name: "enter", Raw: []byte("\r")})

	turns, err := st.List(context.Background(), domain.Query{Kind: "turn", Filters: map[string]string{"paneId": "pane-vim"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 0 {
		t.Fatalf("expected 0 turns from vim ZZ exit, got %d: %+v", len(turns), turns)
	}

	// 2. Even if ZZ arrived before ChildFront flipped, an AltEpoch change on alt-screen
	// exit clears buffered keystrokes before Enter.
	a.trackLiveTerminalTurnInput(agentPane, keymap.Key{Name: "Z", Rune: 'Z', Raw: []byte("Z")})
	a.trackLiveTerminalTurnInput(agentPane, keymap.Key{Name: "Z", Rune: 'Z', Raw: []byte("Z")})
	afterAlt := agentPane
	afterAlt.AltEpoch = 3
	a.trackLiveTerminalTurnInput(afterAlt, keymap.Key{Name: "enter", Raw: []byte("\r")})
	turns, _ = st.List(context.Background(), domain.Query{Kind: "turn", Filters: map[string]string{"paneId": "pane-vim"}})
	if len(turns) != 0 {
		t.Fatalf("expected AltEpoch change to clear buffered ZZ, got %d turns", len(turns))
	}

	// 3. Normal prompt typed directly into the agent still creates a turn on Enter.
	for _, r := range "hello world" {
		a.trackLiveTerminalTurnInput(afterAlt, keymap.Key{Name: string(r), Rune: r, Raw: []byte(string(r))})
	}
	a.trackLiveTerminalTurnInput(afterAlt, keymap.Key{Name: "enter", Raw: []byte("\r")})
	turns, _ = st.List(context.Background(), domain.Query{Kind: "turn", Filters: map[string]string{"paneId": "pane-vim"}})
	if len(turns) != 1 || turns[0].StringProp("prompt") != "hello world" {
		t.Fatalf("expected normal prompt turn 'hello world', got %+v", turns)
	}
}
