package daemon

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-term/vt"
)

func TestDeltaDirtyPreservesSnapsAndPrunesOnPanesEvent(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "mbd-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "d.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	pushCh := make(chan pushEvent, 16)
	var snapCalls atomic.Int32
	var snapEpoch atomic.Uint64
	snapEpoch.Store(1)

	initialPanes := []mux.PaneInfo{
		{ID: "pane-a", Title: "Alpha", Alive: true, Cols: 2, Rows: 1, Epoch: 1},
		{ID: "pane-b", Title: "Beta", Alive: true, Cols: 2, Rows: 1, Epoch: 1},
	}

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func(c net.Conn) {
				defer wg.Done()
				defer c.Close()
				rdr := bufio.NewReader(c)
				enc := json.NewEncoder(c)
				for {
					line, err := rdr.ReadBytes('\n')
					if err != nil {
						return
					}
					var req rpcReq
					if err := json.Unmarshal(line, &req); err != nil {
						return
					}
					if req.Method == "subscribe" {
						_ = enc.Encode(pushEvent{Event: "panes", Panes: initialPanes})
						for ev := range pushCh {
							if err := enc.Encode(ev); err != nil {
								return
							}
						}
						return
					}
					var data any
					switch req.Method {
					case "daemon.ping":
						data = map[string]any{"pong": true}
					case "mux.list":
						data = initialPanes
					case "mux.subagents":
						data = []any{}
					case "mux.snapshot_cells":
						snapCalls.Add(1)
						cells := []vt.Cell{{Rune: 'A', Width: 1}, {Rune: 'B', Width: 1}}
						data = snapshotWire{
							Cols:     2,
							Rows:     1,
							Epoch:    snapEpoch.Load(),
							CellsB64: EncodeCells(cells),
						}
					default:
						data = map[string]any{}
					}
					raw, _ := json.Marshal(data)
					if err := enc.Encode(rpcResp{ID: req.ID, Data: raw}); err != nil {
						return
					}
				}
			}(conn)
		}
	}()

	client, err := Dial(sock)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer func() {
		close(pushCh)
		_ = client.Detach()
		_ = ln.Close()
		wg.Wait()
	}()

	dirtySeen := make(chan string, 16)
	client.SetDirtyCallback(func(paneID string) {
		select {
		case dirtySeen <- paneID:
		default:
		}
	})

	// Prime snapshot cache for both panes.
	if _, err := client.SnapshotCells("pane-a", nil); err != nil {
		t.Fatalf("SnapshotCells pane-a: %v", err)
	}
	if _, err := client.SnapshotCells("pane-b", nil); err != nil {
		t.Fatalf("SnapshotCells pane-b: %v", err)
	}
	if got := client.SnapshotCacheLen(); got != 2 {
		t.Fatalf("initial SnapshotCacheLen = %d, want 2", got)
	}
	if got := len(client.List()); got != 2 {
		t.Fatalf("initial List len = %d, want 2", got)
	}
	beforeCalls := snapCalls.Load()

	// Send lightweight delta "dirty" event (no Panes slice).
	snapEpoch.Store(2)
	pushCh <- pushEvent{Event: "dirty", PaneID: "pane-a"}
	deadline := time.Now().Add(2 * time.Second)
	for {
		select {
		case got := <-dirtySeen:
			if got == "pane-a" {
				goto gotDirty
			}
		case <-time.After(time.Until(deadline)):
			t.Fatal("timed out waiting for delta dirty callback for pane-a")
		}
	}
gotDirty:

	// Delta dirty MUST preserve Client.List() and Client.snaps intact!
	if got := len(client.List()); got != 2 {
		t.Fatalf("List len after delta dirty = %d, want 2", got)
	}
	if got := client.SnapshotCacheLen(); got != 2 {
		t.Fatalf("SnapshotCacheLen after delta dirty = %d, want 2", got)
	}

	// pane-b must still hit the zero-network snapshot cache; pane-a must refetch once and then hit cache.
	if _, err := client.SnapshotCells("pane-b", nil); err != nil {
		t.Fatalf("SnapshotCells pane-b cached: %v", err)
	}
	if got := snapCalls.Load(); got != beforeCalls {
		t.Fatalf("pane-b missed cache after pane-a delta dirty (calls %d -> %d)", beforeCalls, got)
	}
	if snap, err := client.SnapshotCells("pane-a", nil); err != nil || snap.Epoch != 2 {
		t.Fatalf("SnapshotCells pane-a after dirty: epoch=%d err=%v, want epoch=2", snap.Epoch, err)
	}
	afterRefetch := snapCalls.Load()
	if afterRefetch != beforeCalls+1 {
		t.Fatalf("pane-a refetch calls = %d, want %d", afterRefetch, beforeCalls+1)
	}
	if _, err := client.SnapshotCells("pane-a", nil); err != nil {
		t.Fatalf("SnapshotCells pane-a steady: %v", err)
	}
	if got := snapCalls.Load(); got != afterRefetch {
		t.Fatalf("pane-a steady frame missed cache after epoch alignment (calls %d -> %d)", afterRefetch, got)
	}

	// Full "panes" broadcast removing pane-b MUST prune pane-b from both List() and snaps.
	pushCh <- pushEvent{
		Event: "panes",
		Panes: []mux.PaneInfo{{ID: "pane-a", Title: "Alpha", Alive: true, Cols: 2, Rows: 1, Epoch: 2}},
	}
	pruneDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(pruneDeadline) {
		if len(client.List()) == 1 && client.SnapshotCacheLen() == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := len(client.List()); got != 1 {
		t.Fatalf("List len after panes prune = %d, want 1", got)
	}
	if got := client.SnapshotCacheLen(); got != 1 {
		t.Fatalf("SnapshotCacheLen after panes prune = %d, want 1", got)
	}
}

func TestStoreBroadcastCoalesce(t *testing.T) {
	t.Run("coalescer_leading_and_trailing", func(t *testing.T) {
		var count atomic.Int32
		c := newStoreCoalescer(25*time.Millisecond, func() {
			count.Add(1)
		})
		defer c.stop()

		for range 100 {
			c.trigger()
		}
		// Leading broadcast fires immediately.
		if got := count.Load(); got != 1 {
			t.Fatalf("leading broadcasts = %d, want 1", got)
		}
		// Wait for trailing edge flush.
		time.Sleep(70 * time.Millisecond)
		if got := count.Load(); got < 2 || got > 10 {
			t.Fatalf("coalesced broadcasts for 100 rapid triggers = %d, want 2..10", got)
		}
	})

	t.Run("coalescer_zero_disables", func(t *testing.T) {
		var count atomic.Int32
		c := newStoreCoalescer(0, func() {
			count.Add(1)
		})
		defer c.stop()

		for range 20 {
			c.trigger()
		}
		if got := count.Load(); got != 20 {
			t.Fatalf("uncapped broadcasts with window=0 = %d, want 20", got)
		}
	})

	t.Run("server_store_burst_coalesced", func(t *testing.T) {
		tmp := t.TempDir()
		st, err := store.Open(filepath.Join(tmp, "test.db"))
		if err != nil {
			t.Fatalf("store.Open: %v", err)
		}
		defer st.Close()

		srv := NewServer(st, filepath.Join(tmp, "d.sock"))
		defer srv.Stop()

		subCh := make(chan pushEvent, 128)
		srv.mu.Lock()
		srv.subs[subCh] = struct{}{}
		srv.mu.Unlock()
		defer func() {
			srv.mu.Lock()
			delete(srv.subs, subCh)
			srv.mu.Unlock()
		}()

		for range 100 {
			srv.broadcastStore()
		}
		time.Sleep(80 * time.Millisecond)

		storeEvents := 0
		for {
			select {
			case ev := <-subCh:
				if ev.Event == "store" {
					storeEvents++
				}
			default:
				goto done
			}
		}
	done:
		if storeEvents < 1 || storeEvents > 10 {
			t.Fatalf("100 rapid store notifications emitted %d broadcasts, want 1..10", storeEvents)
		}
	})
}
