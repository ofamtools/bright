package dispatch

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// Nothing leaves the history before the owner said yes to exactly this rule.
func TestStepsStayUntilTheOwnerSaysYes(t *testing.T) {
	file := filepath.Join(t.TempDir(), "bright.db")
	st, err := store.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(t.Context(), st); err != nil {
		t.Fatal(err)
	}
	d := New(st, catalog.NewDefault(), nil, nil)
	turn := domain.Ref{Kind: "turn", ID: "turn-1"}
	write := func() {
		t.Helper()
		for i := range 6 {
			if _, err := st.Upsert(t.Context(), turn.Kind, turn.ID, map[string]any{"response": fmt.Sprintf("Reading\nLooking\nWorking %d", i)}); err != nil {
				t.Fatal(err)
			}
		}
	}
	write()
	raw, err := sql.Open("sqlite", file) // the driver that the store uses
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.Exec(`UPDATE events SET ts=strftime('%Y-%m-%dT%H:%M:%SZ', ts, '-5 days')`); err != nil {
		t.Fatal(err)
	}
	left := func(want int) {
		t.Helper()
		if err := d.TidyHistory(t.Context()); err != nil {
			t.Fatal(err)
		}
		var n int
		if err := raw.QueryRow(`SELECT COUNT(*) FROM events WHERE ref_kind='turn'`).Scan(&n); err != nil || n != want {
			t.Fatalf("%d entries left, want %d, %v", n, want, err)
		}
	}
	row := func(verb, reason string) {
		t.Helper()
		if r, err := d.stepsRow(t.Context()); err != nil || !r.Offers(verb) || !strings.Contains(r.Reason, reason) {
			t.Fatalf("the row is %+v, %v", r, err)
		}
	}
	answer := func(verb string) {
		t.Helper()
		plan, err := d.PlanSystem(t.Context(), domain.SystemAsk{Verb: verb, Row: domain.HistoryStepsRow})
		if err != nil {
			t.Fatal(err)
		}
		if verb == domain.SystemAllow && !strings.Contains(plan.Text, "4 entries") {
			t.Fatalf("the question does not say what goes: %s", plan.Text)
		}
		if _, err := d.DoSystem(t.Context(), plan); err != nil {
			t.Fatal(err)
		}
	}
	if res, err := d.Execute(t.Context(), "system.history_steps", nil); err != nil || !strings.HasPrefix(res.Message, "4 old steps could go") {
		t.Fatalf("%q, %v", res.Message, err)
	}
	left(6)
	row(domain.SystemAllow, "4 entries can go")

	answer(domain.SystemAllow)
	if _, err := st.Upsert(t.Context(), "setting", domain.HistoryStepDaysSetting, map[string]any{"value": 2}); err != nil {
		t.Fatal(err)
	}
	left(6) // the yes was for four days
	row(domain.SystemAllow, "changed since your yes")
	if _, err := st.Upsert(t.Context(), "setting", domain.HistoryStepDaysSetting, map[string]any{"value": 4}); err != nil {
		t.Fatal(err)
	}
	answer(domain.SystemRevoke)
	left(6)
	answer(domain.SystemAllow)
	left(2)
	row(domain.SystemRevoke, "removed 4 entries")
}

// A yes to a gentler rule ends the run of the rule before it.
func TestStepsRunEndsWhenTheRuleChanges(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(t.Context(), st); err != nil {
		t.Fatal(err)
	}
	d := New(st, catalog.NewDefault(), nil, nil)
	yes := func() store.StepRule {
		t.Helper()
		rule, err := st.StepRule(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		consent := stepsConsent(rule)
		if err := d.system.say(domain.HistoryStepsRow, &consent); err != nil {
			t.Fatal(err)
		}
		return rule
	}
	started := yes().Name()
	if err := d.stepsMay(t.Context(), started); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Upsert(t.Context(), "setting", domain.HistoryStepDaysSetting, map[string]any{"value": 30}); err != nil {
		t.Fatal(err)
	}
	yes()
	if err := d.stepsMay(t.Context(), started); !errors.Is(err, errStepsNotAllowed) {
		t.Errorf("the run for %q goes on: %v", started, err)
	}
}
