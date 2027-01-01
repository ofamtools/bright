package store

import (
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// fillSideTables writes one row into each of the twelve, each by its own action. It returns the
// ID that the row has as a record.
func fillSideTables(t *testing.T, s *Store) map[string]string {
	t.Helper()
	ctx, now := t.Context(), time.Now()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.BackfillRefRelations(ctx)) // signals that anything can be another
	must(s.OkayMessage(ctx, "m1", MessageOkay{Text: "go on", PaneID: "p1", Urgent: true}))
	must(s.SaveCheck(ctx, MessageCheck{MessageID: "m1", TextSum: "abc", Kind: "secret", Reason: "looks like a key", Held: true, At: now}))
	_, err := s.BeginAICall(ctx, domain.AICall{Kind: domain.AITopics, About: "a turn", Refs: []domain.Ref{{Kind: "turn", ID: "t1"}}, StartedAt: now, Deadline: now, TextState: "kept", Question: "why?"})
	must(err)
	must(s.SaveSummaryCall(ctx, SummaryCall{TurnID: "t1", Result: SummaryFailed, Tags: []string{"zip"}, At: now}))
	must(s.SaveTopicSort(ctx, "t1", TopicSortFailed, "no answer", now))
	must(s.SaveTopicCall(ctx, 3, 0.5, "", now))
	must(s.PutSourceDetail(ctx, "github", domain.SourceDetail{Key: "o/r#1", At: now, Body: []byte(`{"files":2}`)}))
	must(s.RememberSteps(ctx, domain.HistorySteps{Rule: "old", Entries: 7}, now))
	must(s.AskForSummary(ctx, SummaryAsk{TurnID: "t1", By: "you", At: now}))
	must(s.AddSourceRead(ctx, domain.SourceRead{Source: "github", At: now, Items: 4}))
	must(s.RecordActionHistory(ctx, domain.ActionHistoryEntry{ID: "a1", ActionID: "task.create", ArgsJSON: `{"title":"x"}`, RanAt: now}))
	return map[string]string{
		"record_signal": "*:*", "message_okay": "m1", "message_check": "m1", "ai_call": "1", "summary_call": "1", "topic_sort": "t1", "topic_call": "1",
		"source_detail": "github:o/r#1", "history_run": "1", "summary_ask": "t1", "source_read": "1", "action_history": "a1",
	}
}

func TestVirtualNounsShowEverySideTable(t *testing.T) {
	s := openStore(t, filepath.Join(t.TempDir(), "bright.db"))
	ids := fillSideTables(t, s)
	kinds, err := s.ListKinds(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	schemas, err := s.NounSchemas(t.Context())
	if err != nil || len(ids) != 12 {
		t.Fatal(len(ids), err)
	}
	for kind, id := range ids {
		if !slices.Contains(kinds, kind) || !slices.ContainsFunc(schemas, func(n domain.NounSchema) bool { return n.Kind == kind }) {
			t.Errorf("%s is not among the nouns", kind)
		}
		rec, err := s.Get(t.Context(), domain.Ref{Kind: kind, ID: id})
		if err != nil || rec.Title() == "" {
			t.Errorf("get %s:%s: %+v, %v", kind, id, rec, err)
		}
		if list, err := s.List(t.Context(), domain.Query{Kind: kind, Filters: map[string]string{"title": rec.Title()}, Limit: 5}); err != nil || !slices.ContainsFunc(list, func(r domain.Record) bool { return r.ID == id }) {
			t.Errorf("list %s: %v, %v", kind, list, err)
		}
		if none, err := s.List(t.Context(), domain.Query{Kind: kind, Conditions: []domain.QueryCondition{{Field: "title", Op: domain.QueryOpEq, Value: "no such"}}}); err != nil || len(none) != 0 {
			t.Errorf("a condition on %s gave %v, %v", kind, none, err)
		}
		if _, err := s.Get(t.Context(), domain.Ref{Kind: kind, ID: "none"}); !errors.Is(err, ErrNotFound) {
			t.Errorf("a missing %s: %v", kind, err)
		}
		noun, err := s.Get(t.Context(), domain.Ref{Kind: "noun", ID: kind})
		if err != nil {
			t.Errorf("noun:%s: %v", kind, err)
			continue
		}
		schema := noun.NounSchema()
		for _, p := range schema.Properties {
			if p.Label == "" {
				t.Errorf("%s.%s has no name for people", kind, p.Name)
			}
		}
		for name := range rec.Props {
			if _, ok := schema.PropertySpec(name); !ok && name != "actor" {
				t.Errorf("%s has %s, and its noun does not say so", kind, name)
			}
		}
	}
	okay, _ := s.Get(t.Context(), domain.Ref{Kind: "message_okay", ID: "m1"})
	if okay.StringProp("text") != "go on" || !okay.BoolProp("urgent") || okay.BoolProp("force") || okay.CreatedAt.IsZero() {
		t.Errorf("%+v", okay)
	}
	if detail, _ := s.Get(t.Context(), domain.Ref{Kind: "source_detail", ID: "github:o/r#1"}); detail.Props["body"].(map[string]any)["files"] != 2.0 {
		t.Errorf("%+v", detail)
	}
	// Saving the noun, as a seed or the owner does, still works.
	if noun, err := s.Upsert(t.Context(), "noun", "ai_call", map[string]any{"plural": "Mine"}); err != nil || noun.StringProp("plural") != "Mine" {
		t.Errorf("%+v, %v", noun, err)
	}
	// It keeps what was not changed, also when it is changed again.
	for _, change := range []map[string]any{{"plural": "Mine"}, {"color": nil}} {
		if _, err := s.Upsert(t.Context(), "noun", "topic_call", change); err != nil {
			t.Fatal(err)
		}
	}
	virtual, _ := virtualNoun("topic_call")
	want := virtual.schema()
	want.Plural, want.Color = "Mine", ""
	noun, err := s.Get(t.Context(), domain.Ref{Kind: "noun", ID: "topic_call"})
	if got := noun.NounSchema(); err != nil || noun.Kind != "noun" || noun.Props["kind"] != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%+v, %v\nwant %+v", got, err, want)
	}
}

// A side table can stand at the end of a relation, and be asked for its own.
func TestVirtualNounsInTheGraph(t *testing.T) {
	s := openStore(t, filepath.Join(t.TempDir(), "bright.db"))
	ctx, okay := t.Context(), domain.Ref{Kind: "message_okay", ID: fillSideTables(t, s)["message_okay"]}
	task, err := s.Create(ctx, "task", "free", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, to := range []domain.Ref{okay, {Kind: "message_check", ID: "gone"}} {
		if _, err := s.Relate(ctx, task.Ref(), "about", to, nil); err != nil {
			t.Fatal(err)
		}
	}
	for _, ref := range []domain.Ref{task.Ref(), okay} {
		if g, err := s.ConnectedGraph(ctx, ref, 2); err != nil || g.Root.Ref() != ref || len(g.Direct) != 1 {
			t.Errorf("%s: %+v, %v", ref, g, err)
		}
		if _, err := s.ResolveDots(ctx, ref, nil); err != nil {
			t.Errorf("%s: %v", ref, err)
		}
	}
}

// The line is made of records that anybody can edit, and one strange record does not stop it.
func TestSummaryAsksWithEditedTimes(t *testing.T) {
	s := openStore(t, filepath.Join(t.TempDir(), "bright.db"))
	ctx, now := t.Context(), time.Now()
	asked := map[string]any{"none": nil, "words": "soon", "zoned": now.Add(-time.Minute).In(time.FixedZone("", 7200)).Format(time.RFC3339)}
	for id, at := range asked {
		if _, err := s.Create(ctx, "turn", id, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Create(ctx, summaryAskKind, id, map[string]any{"askedAt": at}); err != nil {
			t.Fatal(err)
		}
	}
	asks, err := s.SummaryAsks(ctx)
	if err != nil || len(asks) != 3 || asks[2].TurnID != "zoned" || asks[2].At.Unix() != now.Add(-time.Minute).Unix() || !asks[0].At.IsZero() {
		t.Fatalf("%+v, %v", asks, err)
	}
	for try := range summaryTries {
		for id := range asked {
			if err := s.SaveSummaryCall(ctx, SummaryCall{TurnID: id, Result: SummaryFailed, At: now}); err != nil {
				t.Fatal(err)
			}
		}
		if asks, err := s.SummaryAsksToTry(ctx, now); err != nil || len(asks) != 0 {
			t.Errorf("after try %d: %+v, %v", try+1, asks, err)
		}
	}
	if asks, err := s.SummaryAsks(ctx); err != nil || len(asks) != 0 {
		t.Errorf("after the last try: %+v, %v", asks, err)
	}
}

// Reading is free, and only the action itself writes (deci-a279497e).
func TestVirtualNounWritesAreGated(t *testing.T) {
	s := openStore(t, filepath.Join(t.TempDir(), "bright.db"))
	ids := fillSideTables(t, s)
	if _, err := s.Create(t.Context(), "task", "free", nil); err != nil {
		t.Fatal(err)
	}
	task := domain.Ref{Kind: "task", ID: "free"}
	for _, kind := range []string{"record_signal", "message_okay", "message_check"} {
		t.Run(kind, func(t *testing.T) {
			ctx, ref := t.Context(), domain.Ref{Kind: kind, ID: ids[kind]}
			s.GuardWrites(kind, nil) // nobody can take the gate off
			before, err := s.Get(ctx, ref)
			if err != nil {
				t.Fatal(err)
			}
			patch := map[string]any{"text": "something else", "held": false}
			for name, write := range map[string]func() error{
				"create":      func() error { _, err := s.Create(ctx, kind, "forged", patch); return err },
				"patch":       func() error { _, err := s.Patch(ctx, ref, patch); return err },
				"upsert":      func() error { _, err := s.Upsert(ctx, kind, "forged", patch); return err },
				"delete":      func() error { return s.Delete(ctx, ref) },
				"archive":     func() error { _, err := s.ArchiveBatch(ctx, []domain.Ref{ref}); return err },
				"rename":      func() error { _, err := s.Relink(ctx, ref, domain.Ref{Kind: kind, ID: "other"}); return err },
				"rename to":   func() error { _, err := s.Relink(ctx, task, domain.Ref{Kind: kind, ID: "forged"}); return err },
				"change to":   func() error { _, err := s.Patch(ctx, task, map[string]any{"kind": kind}); return err },
				"padded":      func() error { _, err := s.Patch(ctx, task, map[string]any{"kind": " " + kind + "\n"}); return err },
				"change from": func() error { _, err := s.Patch(ctx, ref, map[string]any{"kind": "task"}); return err },
				"missing":     func() error { _, err := s.Patch(ctx, domain.Ref{Kind: kind, ID: "missing"}, patch); return err },
				"padded new":  func() error { _, err := s.Create(ctx, " "+kind+" ", "forged", patch); return err },
			} {
				if err := write(); !errors.Is(err, ErrWriteGated) {
					t.Errorf("%s: %v", name, err)
				}
			}
			after, err := s.Get(ctx, ref)
			if err != nil || after.StringProp("text") != before.StringProp("text") || after.BoolProp("held") != before.BoolProp("held") {
				t.Errorf("it is %+v after, %v", after, err)
			}
			if n := number(t, s, `SELECT COUNT(*) FROM records WHERE kind='`+kind+`'`); n != 0 {
				t.Errorf("%d records pass for a %s", n, kind)
			}
		})
	}
	if ok, err := s.ClaimMessage(t.Context(), "forged", "something else", ""); ok || err != nil {
		t.Errorf("a forged okay sent a message (%v)", err)
	}
	if err := s.TakeBackOkay(t.Context(), "m1"); err != nil {
		t.Errorf("the action itself: %v", err)
	}
}

// What an older Mabuchii saved in the two folded tables is there afterwards, once, and what it
// still writes while it runs is taken over at the next start.
func TestTelemetryFoldKeepsTheRowsOfAnOlderDatabase(t *testing.T) {
	file := filepath.Join(t.TempDir(), "bright.db")
	s := openStore(t, file)
	ctx := t.Context()
	if _, err := s.Create(ctx, "turn", "t1", nil); err != nil {
		t.Fatal(err)
	}
	old := func(steps ...string) {
		t.Helper()
		for _, step := range steps {
			if _, err := s.execMessage(ctx, step); err != nil {
				t.Fatal(err)
			}
		}
		_ = s.Close()
		s = openStore(t, file)
	}
	old(`INSERT INTO history_runs(rule, removes, started_at, ended_at, done_to, entries, bytes, found_json) VALUES('r',1,'2026-12-26T06:00:00.000Z','2026-12-26T06:01:00.000Z',99,43865,5000000000,'{"rule":"r","entries":43865}'),('r',1,'2026-12-27T06:00:00.000Z','',0,1,1,'')`,
		`INSERT INTO summary_asks(turn_id, asked_at, asked_by, pane_id) VALUES('t1','2026-12-27T10:00:00.000Z','you','p1')`)
	for range 2 { // the second start changes nothing
		runs, err := s.StepRuns(ctx, true, 10)
		if err != nil || len(runs) != 2 || !runs[0].Ended.IsZero() || runs[1].Entries != 43865 || runs[1].Bytes != 5_000_000_000 || runs[1].Found.Rule != "r" {
			t.Fatalf("%+v, %v", runs, err)
		}
		if asks, err := s.SummaryAsks(ctx); err != nil || len(asks) != 1 || asks[0].By != "you" || asks[0].PaneID != "p1" || asks[0].At.IsZero() {
			t.Fatalf("%+v, %v", asks, err)
		}
		old()
	}
	old(`INSERT INTO history_runs(rule, removes, started_at, entries) VALUES('late',1,'2026-12-27T07:00:00.000Z',5)`)
	if runs, _ := s.StepRuns(ctx, true, 10); len(runs) != 3 || runs[0].Rule != "late" {
		t.Errorf("%+v", runs)
	}
	if entries, _, err := s.StepsRemoved(ctx); entries != 43871 || err != nil {
		t.Errorf("%d removed, %v", entries, err)
	}
	if n := number(t, s, `SELECT (SELECT COUNT(*) FROM history_runs)+(SELECT COUNT(*) FROM summary_asks)`); n != 0 {
		t.Errorf("%d rows are still in the old tables", n)
	}
}

// The folded kinds stay few, leave no history, and a window sees them as the store does.
func TestTelemetryRecordsArePrunedAndSeen(t *testing.T) {
	t.Parallel()
	mine, other, m := openMirrored(t)
	ctx, now := t.Context(), time.Now()
	events := number(t, mine, `SELECT COUNT(*) FROM events`)
	kept, err := other.addTelemetry(ctx, historyRunKind, now, map[string]any{"title": "r", "removes": true, "entries": 3})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 105 {
		if err := other.RememberSteps(ctx, domain.HistorySteps{Rule: "r", Entries: i}, now); err != nil {
			t.Fatal(err)
		}
	}
	looks, err := mine.StepRuns(ctx, false, 1000)
	if err != nil || len(looks) != 100 || looks[0].Entries != 104 {
		t.Fatalf("%d looks, %v", len(looks), err)
	}
	if _, err := mine.Get(ctx, domain.Ref{Kind: historyRunKind, ID: kept}); err != nil {
		t.Errorf("a run that removed something went: %v", err)
	}
	if got := number(t, mine, `SELECT COUNT(*) FROM events`); got != events {
		t.Errorf("%d steps in the history", got-events)
	}
	if fresh, err := mine.CheckOutside(ctx); err != nil || !fresh {
		t.Fatal(fresh, err)
	}
	if _, err := m.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	sameAsStore(t, mine, m)
	epoch := other.Epoch()
	if err := other.DropSummaryAsk(ctx, "nobody asked"); err != nil || other.Epoch() != epoch {
		t.Errorf("a write that changed nothing moved the epoch (%v)", err)
	}
}
