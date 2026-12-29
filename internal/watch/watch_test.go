package watch

import (
	"context"
	"errors"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

type fakeSource struct {
	items []Item
	err   error
	reads int
	open  []string
}

func (f *fakeSource) Name() string                               { return domain.PullsSource }
func (f *fakeSource) Accounts(context.Context) ([]string, error) { return []string{"jo-work"}, nil }
func (f *fakeSource) Read(_ context.Context, _ string, open []string) (Result, error) {
	f.reads, f.open = f.reads+1, open
	return Result{Items: f.items, Used: 1, Left: 4000, Max: 5000}, f.err
}

func pullItem(title string) Item {
	return Item{Kind: "pr", KeyProp: "url", Key: "https://example.test/acme/shop/pull/7", Props: map[string]any{
		"title": title, "repo": "acme/shop", "number": 7, "mine": true, "status": "open", "checksFailed": 0,
	}}
}

// history is the counter that every write of a record moves.
func history(_ *testing.T, st *store.Store) int { return int(st.Epoch()) }

func TestAReadWritesOnlyWhatChanged(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	// A record that pr.create made is found again by its address: no second record.
	if _, err := st.Create(t.Context(), "pr", "made-here", map[string]any{"title": "old title", "url": "https://example.test/acme/shop/pull/7", "status": "open"}); err != nil {
		t.Fatal(err)
	}
	src := &fakeSource{items: []Item{pullItem("Print view")}}
	now := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	w := New(st, src, func(context.Context) Options { return Options{On: true, Every: 5 * time.Minute} })
	w.now = func() time.Time { return now }
	if err := w.Step(t.Context()); err != nil {
		t.Fatal(err)
	}
	recs, _ := st.List(t.Context(), domain.Query{Kind: "pr"})
	if len(recs) != 1 || recs[0].ID != "made-here" || recs[0].Title() != "Print view" || recs[0].StringProp("account") != "jo-work" {
		t.Fatalf("records after the first read: %+v", recs)
	}
	steps := history(t, st)

	// Too early: nothing is read. In time, with nothing new: read, written down, no step.
	now = now.Add(time.Minute)
	_ = w.Step(t.Context())
	if src.reads != 1 {
		t.Fatalf("read %d times before it was time", src.reads)
	}
	now = now.Add(5 * time.Minute)
	if err := w.Step(t.Context()); err != nil {
		t.Fatal(err)
	}
	if src.reads != 2 || history(t, st) != steps {
		t.Fatalf("a read with nothing new wrote to the history: reads %d, steps %d then %d", src.reads, steps, history(t, st))
	}
	if len(src.open) != 1 {
		t.Fatalf("the source must hear which were open, got %v", src.open)
	}
	reads, _ := st.SourceReads(t.Context(), domain.PullsSource, 10)
	if len(reads) != 2 || reads[0].Changed != 0 || reads[1].Changed != 1 || reads[0].Items != 1 || reads[0].Left != 4000 {
		t.Fatalf("list of reads: %+v", reads)
	}

	// Asked for: read at once. An error is written down, and the record stays.
	src.err = errors.New("GitHub could not be reached: no network, or it is down")
	if err := st.AskSourceRead(t.Context(), domain.PullsSource, now, false); err != nil {
		t.Fatal(err)
	}
	if err := w.Step(t.Context()); err != nil {
		t.Fatal(err)
	}
	reads, _ = st.SourceReads(t.Context(), domain.PullsSource, 10)
	if src.reads != 3 || len(reads) != 3 || reads[0].Error == "" || reads[0].Asked {
		t.Fatalf("after asking: reads %d, list %+v", src.reads, reads)
	}

	// Merged: the record says so and stays.
	src.err, src.items = nil, []Item{{Kind: "pr", KeyProp: "url", Key: "https://example.test/acme/shop/pull/7", Gone: true, Props: map[string]any{"status": "merged"}}}
	now = now.Add(10 * time.Minute)
	_ = w.Step(t.Context())
	if rec, _ := st.Get(t.Context(), domain.Ref{Kind: "pr", ID: "made-here"}); rec.StringProp("status") != "merged" {
		t.Fatalf("status = %q", rec.StringProp("status"))
	}

	// Off: nothing at all.
	w.options = func(context.Context) Options { return Options{} }
	now = now.Add(time.Hour)
	_ = w.Step(t.Context())
	if src.reads != 4 {
		t.Fatalf("read while the setting is off")
	}
}

func TestARefusedLoginIsLeftAloneForAnHour(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	src := &fakeSource{err: Refusal("GitHub does not take this login any more (gh auth login)")}
	now := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	w := New(st, src, func(context.Context) Options { return Options{On: true, Every: 5 * time.Minute} })
	w.now = func() time.Time { return now }
	step := func(after time.Duration, byHand, ask bool) int {
		now = now.Add(after)
		if ask {
			_ = st.AskSourceRead(t.Context(), domain.PullsSource, now, byHand)
		}
		if err := w.Step(t.Context()); err != nil {
			t.Fatal(err)
		}
		return src.reads
	}
	if step(0, false, false) != 1 || step(10*time.Minute, false, false) != 1 || step(time.Minute, false, true) != 1 {
		t.Fatalf("a refused login was asked again by itself: %d reads", src.reads)
	}
	if step(time.Minute, true, true) != 2 { // R
		t.Fatalf("R must ask a refused login again: %d reads", src.reads)
	}
	if step(30*time.Minute, false, false) != 2 || step(31*time.Minute, false, false) != 3 {
		t.Fatalf("after an hour it is asked again, not before: %d reads", src.reads)
	}
	reads, _ := st.SourceReads(t.Context(), domain.PullsSource, 10)
	if len(reads) != 3 || reads[0].Note == "" {
		t.Fatalf("the list of reads says when it is asked again: %+v", reads)
	}
}

func (f *fakeSource) Detail(_ context.Context, account, key string) ([]byte, Result, error) {
	return []byte(`{"url":"` + key + `","as":"` + account + `"}`), Result{Used: 2}, f.err
}

// A page asks for one pull request; the reader reads it as the account of its record, and an
// error leaves the last good copy.
func TestOneThingIsReadWhenAskedFor(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	const key = "https://example.test/acme/shop/pull/7"
	if _, err := st.Create(t.Context(), "pr", "p7", map[string]any{"url": key, "account": "jo-home", "status": "open"}); err != nil {
		t.Fatal(err)
	}
	src := &fakeSource{}
	w := New(st, src, func(context.Context) Options { return Options{On: true} })
	steps := history(t, st)
	if err := st.AskSourceDetail(t.Context(), domain.PullsSource, key); err != nil {
		t.Fatal(err)
	}
	if d, ok, _ := st.SourceDetail(t.Context(), domain.PullsSource, key); !ok || !d.Asked {
		t.Fatalf("the page sees that it was asked for: %+v", d)
	}
	if err := w.Step(t.Context()); err != nil {
		t.Fatal(err)
	}
	d, ok, _ := st.SourceDetail(t.Context(), domain.PullsSource, key)
	if !ok || d.Asked || string(d.Body) != `{"url":"`+key+`","as":"jo-home"}` || d.Error != "" || src.reads != 0 {
		t.Fatalf("read as the account of the record, and no read of the lists: %+v, %d", d, src.reads)
	}
	src.err = errors.New("GitHub could not be reached")
	_ = st.AskSourceDetail(t.Context(), domain.PullsSource, key)
	_ = w.Step(t.Context())
	d, _, _ = st.SourceDetail(t.Context(), domain.PullsSource, key)
	reads, _ := st.SourceReads(t.Context(), domain.PullsSource, 10)
	if d.Error == "" || len(d.Body) == 0 || len(reads) != 2 || reads[0].Error == "" || reads[1].Note != domain.PullOneNote {
		t.Fatalf("after an error the last good copy stays, and both reads are written down: %+v %+v", d, reads)
	}
	if history(t, st) != steps {
		t.Fatal("reading one pull request writes no record")
	}
}

type failingAccountsSource struct{ fakeSource }

func (f *failingAccountsSource) Accounts(context.Context) ([]string, error) {
	return nil, errors.New("no hosts.yml")
}

func TestExplicitAccountsSkipHostsFileDiscovery(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	src := &failingAccountsSource{fakeSource: fakeSource{items: []Item{pullItem("Configured login")}}}
	w := New(st, src, func(context.Context) Options {
		return Options{On: true, Every: 5 * time.Minute, Accounts: []string{"explicit-user"}}
	})
	if err := w.Step(t.Context()); err != nil {
		t.Fatal(err)
	}
	if src.reads != 1 {
		t.Fatalf("expected 1 read for explicit account, got %d", src.reads)
	}
	recs, _ := st.List(t.Context(), domain.Query{Kind: "pr"})
	if len(recs) != 1 || recs[0].StringProp("account") != "explicit-user" {
		t.Fatalf("records = %+v", recs)
	}
}
