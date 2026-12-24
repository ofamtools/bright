package mux

import (
	"context"
	"strings"
	"sync"
	"testing"
)

func TestNewPaneIDsAreUnique(t *testing.T) {
	m := New(nil)
	defer m.StopAll()
	const workers, each = 8, 1000
	var wg sync.WaitGroup
	var mu sync.Mutex
	seen := make(map[string]bool)
	for range workers {
		wg.Go(func() {
			for range each {
				id, err := m.claimPaneID("")
				mu.Lock()
				if err != nil || !strings.HasPrefix(id, "pane-") || seen[id] {
					t.Errorf("claimPaneID = %q, %v (repeated: %v)", id, err, seen[id])
				}
				seen[id] = true
				mu.Unlock()
			}
		})
	}
	wg.Wait()
}

func TestSpawnSkipsIDsOfItsOwnPanes(t *testing.T) {
	m := New(nil)
	defer m.StopAll()
	offers := []string{"pane-live", "pane-closed", "pane-free"}
	m.SetPaneIDSource(func(context.Context) (string, error) {
		id := offers[0]
		offers = offers[1:]
		return id, nil
	})
	spawn := func(id string) string {
		t.Helper()
		info, err := m.Spawn(SpawnOptions{ID: id, Command: "sleep 30", Cwd: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		return info.ID
	}
	spawn("pane-live")
	spawn("pane-closed")
	if err := m.Close("pane-closed"); err != nil {
		t.Fatal(err)
	}
	if got := spawn(""); got != "pane-free" {
		t.Fatalf("new pane got %q, want pane-free", got)
	}
	if got := spawn("pane-closed"); got != "pane-closed" {
		t.Fatalf("reattached pane got %q, want pane-closed", got)
	}
}
