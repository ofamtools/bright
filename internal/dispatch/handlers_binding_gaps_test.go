package dispatch

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/store"
)

func TestDispatchBindingGaps(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	disp := New(st, catalog.NewDefault(), nil, nil)
	res, err := disp.Execute(context.Background(), "binding.gaps", nil)
	if err != nil {
		t.Fatalf("binding.gaps failed: %v", err)
	}
	report, ok := res.Data.(keymap.GapReport)
	if !ok {
		t.Fatalf("expected keymap.GapReport data, got %T", res.Data)
	}
	if len(report.OpenLower)+len(report.MinorOnlyLower) == 0 || len(report.OpenCtrl) == 0 || len(report.OpenFunction) == 0 || len(report.PrefixBudgets) == 0 {
		t.Fatalf("expected non-empty open key budget, got %+v", report)
	}
	if !strings.Contains(res.Message, "Open normal-mode keys") {
		t.Fatalf("unexpected message: %q", res.Message)
	}
}
