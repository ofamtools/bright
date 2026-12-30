package store

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// These benchmarks compare the telemetry tables with the same rows as records. Row counts and
// sizes are those of a store in daily use (v0.3.171): 23,500 records of 1.2 kB, 970 of them tasks.

// Two of the tables are folded since; here "side" still writes them as before.

// telemetryLoad is one table: how many rows it has, how long their texts are, and how it writes one.
type telemetryLoad struct {
	kind  string
	rows  int
	text  int
	write func(ctx context.Context, s *Store, n int, text string) error
}

func telemetryLoads() []telemetryLoad {
	at := func(n int) time.Time { return time.Unix(1_800_000_000+int64(n), 0) }
	return []telemetryLoad{
		{"ai_call", 1150, 14_000, func(ctx context.Context, s *Store, n int, text string) error {
			_, err := s.BeginAICall(ctx, domain.AICall{Kind: domain.AITopics, About: "a turn", StartedAt: at(n), Deadline: at(n + 60), TextState: "kept", Question: text})
			return err
		}},
		{"summary_call", 1376, 210, func(ctx context.Context, s *Store, n int, text string) error {
			_, err := s.execMessage(ctx, `INSERT INTO summary_calls(called_at, turn_id, result, summary) VALUES(?,?,'made',?)`, at(n).UTC().Format(checkTime), fmt.Sprint("turn-", n), text)
			return err
		}},
		{"summary_ask", 10, 40, func(ctx context.Context, s *Store, n int, text string) error {
			_, err := s.execMessage(ctx, `INSERT OR IGNORE INTO summary_asks(turn_id, asked_at, asked_by) VALUES(?,?,?)`, fmt.Sprint("turn-", n), at(n).UTC().Format(checkTime), text)
			return err
		}},
		{"topic_sort", 1072, 40, func(ctx context.Context, s *Store, n int, text string) error {
			return s.SaveTopicSort(ctx, fmt.Sprint("turn-", n), TopicSortDone, text, at(n))
		}},
		{"topic_call", 384, 40, func(ctx context.Context, s *Store, n int, text string) error {
			return s.SaveTopicCall(ctx, 3, 0.01, text, at(n))
		}},
		{"history_run", 10, 800, func(ctx context.Context, s *Store, n int, text string) error {
			_, err := s.execMessage(ctx, `INSERT INTO history_runs(rule, removes, started_at) VALUES(?,0,?)`, text, at(n).UTC().Format(checkTime))
			return err
		}},
		{"source_read", 200, 60, func(ctx context.Context, s *Store, n int, text string) error {
			return s.AddSourceRead(ctx, domain.SourceRead{Source: "github", At: at(n), Note: text})
		}},
		{"source_detail", 100, 20_000, func(ctx context.Context, s *Store, n int, text string) error {
			return s.PutSourceDetail(ctx, "github", domain.SourceDetail{Key: fmt.Sprint(n), At: at(n), Body: []byte(text)})
		}},
	}
}

func (l telemetryLoad) body() string { return strings.Repeat("telemetry ", l.text/10+1)[:l.text] }

// asRecord writes the same row as a record that leaves no history. It has to signal: a mirror and
// the other processes show what List gives. Every hundredth write prunes to the rows that stay.
func (l telemetryLoad) asRecord(ctx context.Context, s *Store, n int, text string) error {
	raw, err := json.Marshal(map[string]any{"actor": "telemetry", "title": "call", "startedAt": n, "text": text})
	if err != nil {
		return err
	}
	ref := domain.Ref{Kind: l.kind, ID: fmt.Sprint(n)}
	at := time.Unix(1_800_000_000+int64(n), 0).UTC().Format(time.RFC3339Nano)
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	epoch := s.moveEpochLocked(wrote(ref))
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO records(kind, id, props_json, created_at, updated_at, epoch) VALUES(?,?,?,?,?,?)`, ref.Kind, ref.ID, string(raw), at, at, epoch); err != nil {
		return err
	}
	if n%100 == 0 {
		if _, err := tx.ExecContext(ctx, `DELETE FROM records WHERE kind=?1 AND updated_at < (SELECT updated_at FROM records WHERE kind=?1 ORDER BY updated_at DESC LIMIT 1 OFFSET ?2)`, l.kind, l.rows); err != nil {
			return err
		}
	}
	if err := s.signalTx(ctx, tx, ref); err != nil {
		return err
	}
	return s.commitLocked(tx)
}

func (l telemetryLoad) writer(folded bool) func(context.Context, *Store, int, string) error {
	if folded {
		return l.asRecord
	}
	return l.write
}

// telemetryStore has the records of a store in daily use, and the rows of these tables.
func telemetryStore(b *testing.B, folded bool, loads ...telemetryLoad) *Store {
	b.Helper()
	s, err := Open(filepath.Join(b.TempDir(), "bright.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = s.Close() })
	tx, err := s.db.Begin()
	if err != nil {
		b.Fatal(err)
	}
	for i := range 23_500 {
		kind, body := "turn", 1200
		if i < 970 {
			kind, body = "task", 500
		}
		if _, err := tx.Exec(`INSERT INTO records(kind, id, props_json, created_at, updated_at) VALUES(?,?,json_object('title','A record','body',?),?,?)`,
			kind, fmt.Sprint(kind, "-", i), strings.Repeat("x", body), "2026-12-27T10:00:00Z", fmt.Sprintf("2026-12-27T10:00:00.%06dZ", i)); err != nil {
			b.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
	for _, l := range loads {
		write, text := l.writer(folded), l.body()
		for n := range l.rows {
			if err := write(b.Context(), s, n, text); err != nil {
				b.Fatal(err)
			}
		}
	}
	return s
}

func eachLayout(b *testing.B, run func(b *testing.B, folded bool)) {
	b.Run("side", func(b *testing.B) { run(b, false) })
	b.Run("folded", func(b *testing.B) { run(b, true) })
}

// One write.
func BenchmarkTelemetryWrite(b *testing.B) {
	for _, l := range telemetryLoads() {
		b.Run(l.kind, func(b *testing.B) {
			eachLayout(b, func(b *testing.B, folded bool) {
				s := telemetryStore(b, folded, l)
				write, text, n := l.writer(folded), l.body(), l.rows
				for b.Loop() {
					if n++; write(b.Context(), s, n, text) != nil {
						b.Fatal("the write failed")
					}
				}
			})
		})
	}
}

// List("task") while all eight tables get 1,000 writes.
func BenchmarkTelemetryListTasksDuringWrites(b *testing.B) {
	eachLayout(b, func(b *testing.B, folded bool) {
		s := telemetryStore(b, folded, telemetryLoads()...)
		for round := 0; b.Loop(); round++ {
			var busy sync.WaitGroup
			busy.Go(func() {
				for n := range 1000 {
					l := telemetryLoads()[n%8]
					if err := l.writer(folded)(b.Context(), s, 5000+round*1000+n, l.body()); err != nil {
						b.Error(err)
						return
					}
				}
			})
			for range 20 {
				if recs, err := s.List(b.Context(), domain.Query{Kind: "task"}); err != nil || len(recs) != 970 {
					b.Fatal(len(recs), err)
				}
			}
			busy.Wait()
		}
	})
}

// List("task") alone.
func BenchmarkTelemetryListTasks(b *testing.B) {
	eachLayout(b, func(b *testing.B, folded bool) {
		s := telemetryStore(b, folded, telemetryLoads()...)
		for b.Loop() {
			if _, err := s.List(b.Context(), domain.Query{Kind: "task"}); err != nil {
				b.Fatal(err)
			}
		}
	})
}

// What reads all records: the first reading of a window, the tag counts, the kind counts. One
// table at a time, so that each has its own number. The first line has no table.
func BenchmarkTelemetryListEverything(b *testing.B) {
	run := func(name string, loads ...telemetryLoad) {
		b.Run(name, func(b *testing.B) {
			s := telemetryStore(b, true, loads...)
			for b.Loop() {
				if _, err := s.List(b.Context(), domain.Query{}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
	run("side")
	for _, l := range telemetryLoads() {
		run("folded_"+l.kind, l)
	}
	run("folded_all", telemetryLoads()...)
}

// What an open window does after one telemetry write. In a side table that is nothing.
func BenchmarkTelemetryWindowAfterWrite(b *testing.B) {
	eachLayout(b, func(b *testing.B, folded bool) {
		l := telemetryLoads()[0]
		s := telemetryStore(b, folded, l)
		m := newMirror(s)
		if _, err := m.Refresh(b.Context()); err != nil {
			b.Fatal(err)
		}
		redraws, n := 0, l.rows
		for b.Loop() {
			b.StopTimer()
			if n++; l.writer(folded)(b.Context(), s, n, l.body()) != nil {
				b.Fatal("the write failed")
			}
			b.StartTimer()
			if m.shown().Epoch() == s.Epoch() {
				continue
			}
			redraws++
			if _, err := m.Refresh(b.Context()); err != nil {
				b.Fatal(err)
			}
		}
		b.ReportMetric(float64(redraws)/float64(b.N), "redraws/write")
	})
}
