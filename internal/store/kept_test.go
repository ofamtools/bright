package store

import (
	"fmt"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

// TestWhatIsKeptIsWhatIsThere after each kind of change.
func TestWhatIsKeptIsWhatIsThere(t *testing.T) {
	ctx := t.Context()
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	kept := st.Keep("sock")
	same := func(after string) {
		t.Helper()
		all, err := st.List(ctx, domain.Query{Kind: "sock", IncludeArchived: true})
		if err != nil {
			t.Fatal(err)
		}
		has, err := kept.All(ctx)
		if err != nil || len(has) != len(all) {
			t.Fatalf("after %s: %d of %d, %v", after, len(has), len(all), err)
		}
		by := map[string]string{}
		for _, r := range has {
			by[r.ID] = fmt.Sprint(r.Props)
		}
		for _, r := range all {
			if by[r.ID] != fmt.Sprint(r.Props) {
				t.Fatalf("after %s: %s is %s, not %v", after, r.ID, by[r.ID], r.Props)
			}
		}
	}
	same("nothing")
	for i := range 150 {
		if _, err := st.Create(ctx, "sock", fmt.Sprint("s", i), map[string]any{"title": "Sock"}); err != nil {
			t.Fatal(err)
		}
	}
	_, _ = st.Create(ctx, "shirt", "s1", map[string]any{"title": "Not one of them"})
	same("many new ones")
	for i := range 5 { // as fast as it goes
		if _, err := st.Patch(ctx, domain.Ref{Kind: "sock", ID: "s7"}, map[string]any{"washed": i}); err != nil {
			t.Fatal(err)
		}
		same("a change")
	}
	if err := st.Delete(ctx, domain.Ref{Kind: "sock", ID: "s149"}); err != nil {
		t.Fatal(err)
	}
	same("a deletion")
	_, _ = st.Create(ctx, "sock", "other", map[string]any{"title": "In the same place"})
	same("one in its place")
}
