package mux

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMultiplexerRealPTYAndSnapshot(t *testing.T) {
	dirty := make(chan string, 16)
	m := New(func(paneID string) {
		select {
		case dirty <- paneID:
		default:
		}
	})
	defer m.StopAll()

	info, err := m.Spawn(SpawnOptions{
		ID:      "test-pane",
		Harness: "shell",
		Command: "echo BRIGHT_PTY_OK; sleep 0.2",
		Cols:    80,
		Rows:    20,
	})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	if info.ID != "test-pane" {
		t.Fatalf("unexpected info: %+v", info)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		txt, _ := m.SnapshotText("test-pane")
		if strings.Contains(txt, "BRIGHT_PTY_OK") {
			if err := m.Close("test-pane"); err != nil {
				t.Fatalf("close: %v", err)
			}
			if len(m.List()) != 0 {
				t.Fatalf("expected pane removed after Close, still have %d", len(m.List()))
			}
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	txt, _ := m.SnapshotText("test-pane")
	t.Fatalf("did not observe PTY output, got %q", txt)
}

func TestShellHarnessSubmitsInitialPromptAndStaysInteractive(t *testing.T) {
	m := New(nil)
	defer m.StopAll()

	spec := HarnessSpec{
		ID:              "shell",
		Title:           "Interactive Shell",
		Binary:          "sh",
		InteractiveArgs: "",
	}
	info, err := m.Spawn(SpawnOptions{
		ID:            "shell-init-cmd",
		Harness:       "shell",
		HarnessSpec:   &spec,
		InitialPrompt: "echo INITIAL_SHELL_CMD_OK",
		Cols:          80,
		Rows:          20,
	})
	if err != nil {
		t.Fatalf("spawn interactive shell with InitialPrompt: %v", err)
	}

	waitContains := func(needle string) {
		t.Helper()
		deadline := time.Now().Add(4 * time.Second)
		var last string
		for time.Now().Before(deadline) {
			txt, _ := m.SnapshotText(info.ID)
			last = txt
			if strings.Contains(txt, needle) {
				return
			}
			time.Sleep(30 * time.Millisecond)
		}
		t.Fatalf("shell pane %s did not contain %q; last snapshot:\n%s", info.ID, needle, last)
	}

	waitContains("INITIAL_SHELL_CMD_OK")

	// Prove the shell stayed alive and interactive after running the initial command!
	cur, ok := m.Get(info.ID)
	if !ok || !cur.Alive {
		t.Fatalf("expected interactive shell pane to remain alive after running initial command, got %+v", cur)
	}
	if err := m.SendLine(info.ID, "echo FOLLOWUP_INTERACTIVE_OK", true); err != nil {
		t.Fatalf("send followup command: %v", err)
	}
	waitContains("FOLLOWUP_INTERACTIVE_OK")
}

func TestZshShellHarnessExecutesInitialCommandWithSlowZshrcAndStaysInteractive(t *testing.T) {
	if _, err := exec.LookPath("zsh"); err != nil {
		t.Skip("zsh not installed")
	}
	userZdot := t.TempDir()
	// Simulate a noisy, slow .zshrc (prints a line, pauses 500ms, enables nounset, defines alias)
	// that would defeat PTY prompt-scraping/quiet heuristics.
	zshrc := `setopt nounset
echo USER_ZSHRC_LOADED
sleep 0.5
alias bright_test_alias='echo ALIAS_EXPANSION_OK'
PROMPT='custom-prompt> '
`
	if err := os.WriteFile(filepath.Join(userZdot, ".zshrc"), []byte(zshrc), 0o600); err != nil {
		t.Fatalf("write user .zshrc: %v", err)
	}

	m := New(nil)
	defer m.StopAll()

	spec := HarnessSpec{
		ID:              "shell",
		Title:           "Interactive Shell",
		Binary:          "zsh",
		InteractiveArgs: "-l",
	}
	info, err := m.Spawn(SpawnOptions{
		ID:            "zsh-slow-init",
		Harness:       "shell",
		HarnessSpec:   &spec,
		InitialPrompt: "export BRIGHT_PERSIST=ok42 && bright_test_alias && echo ZSH_NATIVE_OK",
		Env:           []string{"ZDOTDIR=" + userZdot},
		Cols:          100,
		Rows:          24,
	})
	if err != nil {
		t.Fatalf("spawn zsh with InitialPrompt: %v", err)
	}

	waitContains := func(needle string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		var last string
		for time.Now().Before(deadline) {
			txt, _ := m.SnapshotText(info.ID)
			last = txt
			if strings.Contains(txt, needle) {
				return
			}
			time.Sleep(30 * time.Millisecond)
		}
		t.Fatalf("zsh pane %s did not contain %q; last snapshot:\n%s", info.ID, needle, last)
	}

	waitContains("USER_ZSHRC_LOADED")
	waitContains("ALIAS_EXPANSION_OK")
	waitContains("ZSH_NATIVE_OK")

	if err := m.SendLine(info.ID, `[[ "$ZDOTDIR" == "`+userZdot+`" ]] && echo "PERSIST=$BRIGHT_PERSIST ZDOT_RESTORED_OK"`, true); err != nil {
		t.Fatalf("send followup to zsh: %v", err)
	}
	waitContains("PERSIST=ok42 ZDOT_RESTORED_OK")
}

func TestBashShellHarnessExecutesInitialCommandAndStaysInteractive(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not installed")
	}
	homeDir := t.TempDir()
	m := New(nil)
	t.Cleanup(m.StopAll)

	spec := HarnessSpec{
		ID:              "shell",
		Title:           "Interactive Shell",
		Binary:          "bash",
		InteractiveArgs: "-l",
	}
	info, err := m.Spawn(SpawnOptions{
		ID:            "bash-init",
		Harness:       "shell",
		HarnessSpec:   &spec,
		InitialPrompt: "export BASH_PERSIST=yes99 && echo BASH_NATIVE_OK",
		Env:           []string{"HOME=" + homeDir, "HISTFILE=/dev/null"},
		Cols:          100,
		Rows:          24,
	})
	if err != nil {
		t.Fatalf("spawn bash with InitialPrompt: %v", err)
	}

	waitContains := func(needle string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		var last string
		for time.Now().Before(deadline) {
			txt, _ := m.SnapshotText(info.ID)
			last = txt
			if strings.Contains(txt, needle) {
				return
			}
			time.Sleep(30 * time.Millisecond)
		}
		t.Fatalf("bash pane %s did not contain %q; last snapshot:\n%s", info.ID, needle, last)
	}

	waitContains("BASH_NATIVE_OK")
	if err := m.SendLine(info.ID, `echo "BASH_P=$BASH_PERSIST"`, true); err != nil {
		t.Fatalf("send followup to bash: %v", err)
	}
	waitContains("BASH_P=yes99")
}

func TestLiveAgentHarnessesPTY(t *testing.T) {
	if os.Getenv("BRIGHT_LIVE_AGENTS") != "1" {
		t.Skip("set BRIGHT_LIVE_AGENTS=1 to verify real installed agent CLIs")
	}
	m := New(nil)
	defer m.StopAll()

	for _, harness := range []string{"claude", "codex", "antigravity", "omp"} {
		info, err := m.Spawn(SpawnOptions{
			ID:      "live-" + harness,
			Harness: harness,
			Cols:    100,
			Rows:    30,
		})
		if err != nil {
			t.Errorf("spawn %s failed: %v", harness, err)
			continue
		}
		deadline := time.Now().Add(4 * time.Second)
		var snap string
		for time.Now().Before(deadline) {
			snap, _ = m.SnapshotText(info.ID)
			if strings.TrimSpace(snap) != "" {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		cur, _ := m.Get(info.ID)
		t.Logf("[%s] alive=%v exit=%d outputLen=%d", harness, cur.Alive, cur.ExitCode, len(snap))
		if strings.TrimSpace(snap) == "" && !cur.Alive {
			t.Errorf("[%s] exited immediately with no output (exit=%d)", harness, cur.ExitCode)
		}
		_ = m.Stop(info.ID)
	}
}
