package dispatch

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/queue"
	"ofam.dev/mabuchii/internal/store"
)

func TestTheOwnerHearsOnceOfARepeatedRepair(t *testing.T) {
	ctx := t.Context()
	t.Setenv("MABUCHII_PANE_ID", "")
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for ref, props := range map[domain.Ref]map[string]any{
		{Kind: "queue", ID: "q"}: {"title": "Out"},
		{Kind: "queue_entry", ID: "before"}: {"title": "First mend", "queueId": "q", "state": domain.EntryDone,
			"releaseTag": "v1.0.1", "repairOf": "v1.0.0", "repairRoot": "v1.0.0", "repairAttempt": 1},
		{Kind: "setting", ID: queue.RepairAlertSetting}: {"value": 3},
	} {
		if _, err := st.Create(ctx, ref.Kind, ref.ID, props); err != nil {
			t.Fatal(err)
		}
	}
	d := New(st, catalog.NewDefault(), nil, nil)
	add := func() string {
		t.Helper()
		res, err := d.Execute(ctx, "queue.add", map[string]any{"queueId": "q", "title": "Second mend", "repairOf": "v1.0.1"})
		if err != nil {
			t.Fatal(err)
		}
		data, _ := res.Data.(map[string]any)
		id, _ := data["repairAlertId"].(string)
		return id
	}
	if id := add(); id != "" {
		t.Errorf("attempt 2 asked the owner with %s, the setting says 3", id)
	}
	if _, err := st.Patch(ctx, domain.Ref{Kind: "setting", ID: queue.RepairAlertSetting}, map[string]any{"value": 2}); err != nil {
		t.Fatal(err)
	}
	asked, err := st.Get(ctx, domain.Ref{Kind: "decision", ID: add()})
	if err != nil {
		t.Fatal(err)
	}
	if details := asked.StringProp("details"); !strings.Contains(details, "went out in v1.0.1: First mend") {
		t.Errorf("the chain is missing in %q", details)
	}
}
