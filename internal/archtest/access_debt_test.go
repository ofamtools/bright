package archtest

import "testing"

// State must not escape the gate by having no methods, whether it is registered or
// held by a registered struct. Plain data in the same package stays free to read.
func TestGateCoversStateWithoutMethods(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{"desk/desk.go": `package desk

type App struct{ ui *state }

type state struct {
	page   int
	dialog *dialog
	rows   []row
}

type dialog struct{ title string }

type row struct{ label string }

func (a *App) Draw(r row) string {
	a.ui.page++
	return a.ui.dialog.title + r.label
}
`})
	registry := map[string][]string{"desk/desk.go": {"state"}}
	found, err := CheckPrivateAccess(root, registry)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, v := range found {
		got[v.Struct]++
	}
	if len(got) != 2 || got["desk.state"] != 2 || got["desk.dialog"] != 1 {
		t.Fatalf("got %v, want 2 uses of desk.state and 1 of desk.dialog", got)
	}
}

// The recorded debt is exact: one more use fails, and one fewer must lower the limit.
func TestAccessDebtOnlyShrinks(t *testing.T) {
	uses := func(n int) (out []EncapsulationViolation) {
		for range n {
			out = append(out, EncapsulationViolation{Struct: "desk.state"})
		}
		return out
	}
	debt := map[string]int{"desk.state": 2}
	for _, tc := range []struct{ uses, kept, stale int }{{2, 0, 0}, {4, 1, 0}, {1, 0, 1}, {0, 0, 1}} {
		kept, stale := ApplyAccessDebt(uses(tc.uses), debt)
		if len(kept) != tc.kept || len(stale) != tc.stale {
			t.Errorf("%d uses: kept %d, stale %d; want %d and %d", tc.uses, len(kept), len(stale), tc.kept, tc.stale)
		}
	}
	if kept, _ := ApplyAccessDebt([]EncapsulationViolation{{Struct: "desk.other"}}, debt); len(kept) != 1 {
		t.Error("a struct with no recorded debt must allow no outside access")
	}
}
