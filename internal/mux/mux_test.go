package mux

import (
	"os"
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
