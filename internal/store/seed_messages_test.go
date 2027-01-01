package store

import (
	"path/filepath"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestMessagesDefaultMovesOnlyIfUntouched(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		touched bool
		want    string
	}{{"untouched", false, domain.QueueAway}, {"the user's choice", true, domain.QueueAsk}} {
		t.Run(tc.name, func(t *testing.T) {
			st, err := Open(filepath.Join(t.TempDir(), "b.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			// As v0.3.82 made it.
			ref := domain.Ref{Kind: "setting", ID: domain.MessageQueueSetting}
			old := messageSettings()[ref.ID]
			old["value"] = domain.QueueAsk
			if _, err := st.Create(t.Context(), ref.Kind, ref.ID, old); err != nil {
				t.Fatal(err)
			}
			if tc.touched {
				for _, mode := range []string{domain.QueueOff, domain.QueueAsk} {
					if _, err := st.SetProperty(t.Context(), ref, "value", mode); err != nil {
						t.Fatal(err)
					}
				}
			}
			value := func() string {
				if err := SeedDefaults(t.Context(), st); err != nil {
					t.Fatal(err)
				}
				rec, _ := st.Get(t.Context(), ref)
				return rec.StringProp("value")
			}
			if got := value(); got != tc.want {
				t.Fatalf("%q, want %q", got, tc.want)
			}
			if _, err := st.SetProperty(t.Context(), ref, "value", domain.QueueAsk); err != nil {
				t.Fatal(err)
			}
			if got := value(); got != domain.QueueAsk {
				t.Fatalf("a later choice became %q", got)
			}
		})
	}
}
