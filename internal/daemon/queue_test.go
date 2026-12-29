package daemon

import (
	"path/filepath"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// TestTheDaemonLooksAfterQueues sees that the keeper runs in it, hears of changes, and ends.
func TestTheDaemonLooksAfterQueues(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := NewServer(st, filepath.Join(t.TempDir(), "sock"))
	ready := make(chan struct{}, 9)
	defer st.Subscribe(func(ev domain.Event) {
		if ev.Ref.Kind != "queue_entry" {
			return
		}
		if e, _ := st.Get(t.Context(), ev.Ref); e.StringProp("state") == domain.EntryReady {
			ready <- struct{}{}
		}
	})()
	s.startQueues()
	if _, err := st.Create(t.Context(), "queue", "basket", map[string]any{"title": "Basket"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(t.Context(), "queue_entry", "sock", map[string]any{"title": "Sock", "queueId": "basket", "state": domain.EntryGettingReady}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ready:
	case <-time.After(10 * time.Second):
		t.Fatal("nobody looks after the queue")
	}
	if !s.stopQueues(10 * time.Second) {
		t.Fatal("it does not end")
	}
}
