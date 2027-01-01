package store

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestAnOlderDatabaseLearnsWhichProgramsKeepTyping(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for id, props := range map[string]map[string]any{"claude": {}, "codex": {domain.KeepsTyping: false}, "own": {}} {
		if _, err := s.Create(ctx, "harness", id, props); err != nil {
			t.Fatal(err)
		}
	}
	if err := SeedDefaults(ctx, s); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]bool{"claude": true, "codex": false, "own": false, "antigravity": true, "omp": true, "shell": false} {
		if rec, err := s.Get(ctx, domain.Ref{Kind: "harness", ID: id}); err != nil || rec.BoolProp(domain.KeepsTyping) != want {
			t.Errorf("%s: %v %v, want %v", id, rec.Props[domain.KeepsTyping], err, want)
		}
	}
}
