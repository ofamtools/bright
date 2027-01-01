package store

import (
	"path/filepath"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

func TestAICallsAreQuiet(t *testing.T) {
	t.Parallel()
	st, err := Open(filepath.Join(t.TempDir(), "b.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	if err := SeedDefaults(t.Context(), st); err != nil {
		t.Fatal(err)
	}
	epoch, events := st.Epoch(), 0
	st.Subscribe(func(domain.Event) { events++ })
	now, price := time.Now(), 0.25
	call := domain.AICall{Kind: domain.AITopics, About: "2 turns", Refs: []domain.Ref{{Kind: "turn", ID: "t1"}}, StartedAt: now.AddDate(0, 0, -31),
		Deadline: now, TextState: domain.AITextKept, Rules: "r", Question: "q"}
	if call.ID, err = st.BeginAICall(t.Context(), call); err != nil {
		t.Fatal(err)
	}
	if st.AICallShouldStop(t.Context(), call.ID) {
		t.Error("nobody asked it to stop")
	}
	if ok, err := st.AskAICallToStop(t.Context(), call.ID); !ok || err != nil || !st.AICallShouldStop(t.Context(), call.ID) {
		t.Error("it hears that it should stop", ok, err)
	}
	end := call
	end.EndedAt, end.State, end.Price, end.Answer = now, domain.AIDone, &price, "a"
	end.TokensIn, end.TokensOut, end.OnPlan = 1200, 300, true
	if err := st.EndAICall(t.Context(), end); err != nil {
		t.Fatal(err)
	}
	if ok, _ := st.AskAICallToStop(t.Context(), call.ID); ok {
		t.Error("a call that ended cannot be stopped")
	}
	fresh := call
	fresh.StartedAt = now
	if fresh.ID, err = st.BeginAICall(t.Context(), fresh); err != nil {
		t.Fatal(err)
	}
	got, err := st.AICall(t.Context(), call.ID)
	if err != nil || got.Question != "q" || got.Answer != "a" || *got.Price != price || got.Tokens() != 1500 || !got.OnPlan || got.Refs[0].ID != "t1" {
		t.Fatalf("%+v %v", got, err)
	}
	if list, _ := st.AICalls(t.Context(), 1); len(list) != 1 || list[0].Question != "" || list[0].ID != fresh.ID {
		t.Fatalf("the list has the last call, without texts: %+v", list)
	}
	if err := st.ForgetAITexts(t.Context(), now.AddDate(0, 0, -30)); err != nil {
		t.Fatal(err)
	}
	if got, _ = st.AICall(t.Context(), call.ID); got.Question+got.Answer+got.Rules != "" || got.TextState != domain.AITextRemoved || *got.Price != price {
		t.Errorf("only the texts go: %+v", got)
	}
	if got, _ = st.AICall(t.Context(), fresh.ID); got.Question != "q" {
		t.Error("a fresh text stays")
	}
	if totals, _ := st.AICallTotals(t.Context(), now.Add(-time.Hour)); totals[domain.AITopics].Today != 1 || totals[domain.AITopics].Tokens != 0 {
		t.Errorf("%+v", totals)
	}
	if totals, _ := st.AICallTotals(t.Context(), time.Time{}); totals[domain.AITopics].Tokens != 1500 {
		t.Errorf("%+v", totals)
	}
	if err := st.EndLostAICalls(t.Context(), now.Add(time.Minute), "lost"); err != nil {
		t.Fatal(err)
	}
	if got, _ = st.AICall(t.Context(), fresh.ID); got.State != domain.AIUnfinished || got.Error != "lost" {
		t.Errorf("%+v", got)
	}
	if st.Epoch() != epoch || events != 0 {
		t.Errorf("%d events, epoch %d after %d: a call must not redraw windows or fill the history", events, st.Epoch(), epoch)
	}
}

// A database of the first version of this list gets the columns for the use.
func TestAICallsOfAnOlderDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "b.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, column := range []string{"price", "tokens_in", "tokens_out", "on_plan"} {
		if _, err := st.execMessage(t.Context(), "ALTER TABLE ai_calls DROP COLUMN "+column); err != nil {
			t.Fatal(err)
		}
	}
	_ = st.Close()
	if st, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	if _, err := st.AICalls(t.Context(), 1); err != nil {
		t.Error(err)
	}
}
