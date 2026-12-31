package dispatch

import (
	"context"
	"errors"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/store"
)

// TestLinksThatAreGone uses panes, lanes and tasks that were closed or deleted, while panes can run.
func TestLinksThatAreGone(t *testing.T) {
	ctx := context.Background()
	t.Setenv("MABUCHII_PANE_ID", "pane-0a0b0c0d")
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, r := range [][3]string{
		{"queue", "basket", "Basket"},
		{"pane", "pane-0a0b0c0d", "Whoever hands it in"},
		{"pane", "pane-6a156a78", "echo pane-cee5aaa9"},
		{"pane", "pane-7b156a78", "echi pane-cee5aaa9"},
		{"pane", "pane-8c156a78", "Closed"},
	} {
		if _, err := st.Create(ctx, r[0], r[1], map[string]any{"title": r[2], "laneId": "lane-11111111"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.Archive(ctx, domain.Ref{Kind: "pane", ID: "pane-8c156a78"}); err != nil {
		t.Fatal(err)
	}
	m := mux.New(nil)
	defer m.StopAll()
	d := New(st, catalog.NewDefault(), m, nil)

	add := func(title, pane string) (domain.Record, string) {
		t.Helper()
		res, err := d.Execute(ctx, "queue.add", map[string]any{"queueId": "basket", "title": title, "paneId": pane, "laneId": "lane-22222222"})
		if err != nil {
			t.Fatal(err)
		}
		e, err := st.Get(ctx, domain.Ref{Kind: "queue_entry", ID: res.Data.(map[string]any)["entryId"].(string)})
		if err != nil {
			t.Fatal(err)
		}
		return e, res.Message
	}
	e, said := add("Sock", "pane-cee5aaa9")
	if e.StringProp("paneId") != "" || e.StringProp("laneId") != "" {
		t.Errorf("another one took the place of what is gone: %v", e.Props)
	}
	if !strings.Contains(said, "the pane pane-cee5aaa9") || !strings.Contains(said, "the lane lane-22222222") {
		t.Errorf("it says %q", said)
	}
	if e, said = add("Shirt", "pane-8c156a78"); e.StringProp("paneId") != "pane-8c156a78" || strings.Contains(said, "pane-8c156a78") {
		t.Errorf("a closed pane has its record still: %v, %q", e.Props, said)
	}

	// Where the pane is needed, it is an error.
	if _, err := d.Execute(ctx, "pane.assign_task", map[string]any{"id": "pane-cee5aaa9"}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a pane that is gone gives %v", err)
	}
}
