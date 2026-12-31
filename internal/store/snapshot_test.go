package store

import (
	"fmt"
	"path/filepath"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

// A write moves the version of its own noun only, and nobody's snapshot changes under them.
func TestAWriteMovesOnlyTheVersionOfItsNoun(t *testing.T) {
	s := openStore(t, filepath.Join(t.TempDir(), "bright.db"))
	ctx, task, turn := ByUser(t.Context()), domain.Ref{Kind: "task", ID: "t1"}, domain.Ref{Kind: "turn", ID: "u1"}
	save(t, s, task, map[string]any{"title": "old"})
	save(t, s, turn, map[string]any{"title": "old"})
	if _, err := s.NewWindow().Refresh(ctx); err != nil { // from now on there are snapshots
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		write func() error
		moves string
	}{
		{"a turn", func() error { _, err := s.Patch(ctx, turn, map[string]any{"title": "new"}); return err }, "turn"},
		{"a setting", func() error { _, err := s.Upsert(ctx, "setting", "ui.other", map[string]any{"value": "x"}); return err }, "setting"},
		{"a link from a task", func() error {
			_, err := s.Relate(ctx, task, "references", domain.Ref{Kind: "document", ID: "d"}, nil)
			return err
		}, "task"},
		{"an undo, which takes the setting back", func() error { _, err := s.Undo(ctx); return err }, "setting"},
	} {
		before := s.Latest()
		was, _ := before.Record(turn)
		if err := tc.write(); err != nil {
			t.Fatal(tc.name, err)
		}
		after := s.Latest()
		if !after.has(s.Epoch()) {
			t.Errorf("%s: who wrote does not find it in the newest snapshot", tc.name)
		}
		for _, kind := range []string{"task", "turn", "setting", "document"} {
			if moved := after.Version(kind) != before.Version(kind); moved != (kind == tc.moves) {
				t.Errorf("%s: the version of %s moved: %v", tc.name, kind, moved)
			}
		}
		if now, _ := before.Record(turn); now.Title() != was.Title() {
			t.Errorf("%s changed a snapshot that somebody has", tc.name)
		}
	}
}

// What is written while the Refresher reads becomes one snapshot, however many writes it is.
func TestABurstBecomesOneSnapshot(t *testing.T) {
	s := openStore(t, filepath.Join(t.TempDir(), "bright.db"))
	save(t, s, domain.Ref{Kind: "document", ID: "d"}, map[string]any{"title": "x"}) // something to read first
	reading, goOn := make(chan struct{}), make(chan struct{})
	var out []*Snapshot
	r := startRefresher(s, func(n *Snapshot) {
		if out = append(out, n); len(out) == 1 {
			close(reading)
			<-goOn
		}
	})
	defer r.stop()
	r.nudge()
	<-reading
	for i := range 5 {
		save(t, s, domain.Ref{Kind: "task", ID: fmt.Sprint("t", i)}, map[string]any{"title": "x"})
		r.nudge()
	}
	close(goOn)
	if err := r.ask(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 || len(out[1].List(domain.Query{Kind: "task"})) != 5 {
		t.Errorf("five writes became %d snapshots", len(out)-1)
	}
}
