package mux

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const codexAsks = `  Hooks need review
  5 hooks are new or changed.
  Hooks can run outside the sandbox after you trust them.
› 1. Review hooks
  2. Trust all and continue
  3. Continue without trusting (hooks won't run)
  enter confirm · esc skip
`

const antigravityAsks = `  Do you trust the contents of this project?
  Antigravity CLI requires permission to read, edit, and execute files here.
> Yes, I trust this folder
No, exit
↑/↓ Navigate · enter Confirm
`

// A quiet agent whose program shows a menu waits for a person, until the menu is gone.
func TestAnAgentAtAMenuNeedsInput(t *testing.T) {
	rule := strings.Repeat("─", 40) + "\n"
	m := newMux(t)
	for _, tc := range []struct{ id, screen, want string }{
		{"codex", codexAsks, "needs_input"},
		{"antigravity", antigravityAsks, "needs_input"},
		{"finished", "> a quote\nPress ↑/↓ and enter there.\n" + rule + "❯ \n" + rule, "idle"},
		{"antigravity bg task status bar", "⣷ Running command...\n" + rule + ">\n" + rule + "  ● [14:14:46] echo hi ... running\n" + rule + "-- INSERT -- esc to cancel  auto · 1 task(s) · /tasks\n", "idle"},
		{"vim insert status bar without box", "All is done.\n-- INSERT -- esc to cancel  auto · Gemini Neon\n", "idle"},
		{"no menu", "> a quote\nAll is done.\n", "idle"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "screen")
			if err := os.WriteFile(file, []byte(tc.screen), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := m.Spawn(SpawnOptions{ID: tc.id, Harness: "claude", Command: "cat '" + file + `'; read -r x; printf '\033[H\033[2Jat work\n'; sleep 60`}); err != nil {
				t.Fatal(err)
			}
			status := func() string { info, _ := m.Get(tc.id); return info.Status }
			eventually(t, "quiet", func() bool { return status() != "running" })
			if got := status(); got != tc.want || m.Asking(tc.id) != (tc.want == "needs_input") {
				t.Fatalf("status %s, asking %v", got, m.Asking(tc.id))
			}
			if err := m.Write(tc.id, []byte("\r")); err != nil {
				t.Fatal(err)
			}
			waitText(t, m, tc.id, "at work")
			if got := status(); got != "running" {
				t.Errorf("after the answer: %s", got)
			}
		})
	}
}
