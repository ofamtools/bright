package app

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// The text in the field steps is how a pipeline had its steps before there were records of them.
func TestThePageShowsNoStepsWhenAllWereTakenOut(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	pipe, err := st.Create(t.Context(), "pipeline", "p", map[string]any{"title": "Wash", "steps": []any{map[string]any{"id": "old", "name": "Old", "kind": "shell", "command": "x"}}})
	if err != nil {
		t.Fatal(err)
	}
	step, err := st.Create(t.Context(), "step", "s", map[string]any{"name": "New", "stepKind": "shell", "command": "true"})
	if err != nil {
		t.Fatal(err)
	}
	a := newTestAppWithStore(t, st)
	shows := func(want string) {
		t.Helper()
		a.refreshCacheIfNeeded()
		got := ""
		for _, s := range a.lib.pipelineSteps(pipe) {
			got += s.ID
		}
		if got != want {
			t.Errorf("the page shows %q, not %q", got, want)
		}
	}
	shows("old")
	if _, err := st.Relate(t.Context(), pipe.Ref(), "has_step", step.Ref(), nil); err != nil {
		t.Fatal(err)
	}
	shows("s")
	if err := st.Unrelate(t.Context(), pipe.Ref(), "has_step", domain.Ref{Kind: "step", ID: "s"}); err != nil {
		t.Fatal(err)
	}
	shows("")
}
