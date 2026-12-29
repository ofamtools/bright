package mux

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestBeforeStartHearsWhatRuns(t *testing.T) {
	m := New(nil)
	defer m.StopAll()
	var heard []domain.ProgramStart
	m.SetBeforeStart(func(start domain.ProgramStart, cwd string, env []string) {
		if cwd == "" || len(env) == 0 {
			t.Errorf("no folder or no environment: %q", cwd)
		}
		heard = append(heard, start)
	})
	agent := HarnessSpec{ID: "claude", Title: "Made up", Binary: "true"}
	for _, opts := range []SpawnOptions{
		{Harness: "claude", HarnessSpec: &agent, Cwd: t.TempDir(), InitialPrompt: "ask codex"},
		{Harness: "claude", HarnessSpec: &agent, Cwd: t.TempDir(), Command: "true"},
	} {
		if _, err := m.Spawn(opts); err != nil {
			t.Fatal(err)
		}
	}
	if len(heard) != 2 || heard[0].Harness != "claude" || heard[0].Text != "" || heard[1].Harness != "" || heard[1].Text != "true" || len(heard[1].Args) == 0 {
		t.Fatalf("heard %+v", heard)
	}
}
