package pipeline

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// When a step fails and routes via answers.failed (go: "on") to a recovery step that loops back,
// attempt 1 must NOT be misreported as "passed" and every attempt's timing must be preserved in History.
func TestFailedAttemptNotMisreportedAsPassedAndHistoryPreserved(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(t.Context(), st); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	flagFile := filepath.Join(dir, "fixed")
	steps := []any{
		map[string]any{
			"id": "out-test", "name": "The full test", "kind": "shell",
			"command": "if [ -f " + flagFile + " ]; then echo 'waited 2s  ran 5s'; exit 0; else echo 'FAIL: boom'; exit 1; fi",
			"answers": map[string]any{"failed": map[string]any{"go": "on", "to": "out-fix"}},
		},
		map[string]any{
			"id": "out-done", "name": "Done", "kind": "shell", "command": "echo done",
			"answers": map[string]any{"passed": map[string]any{"go": "on", "to": "out-end"}},
		},
		map[string]any{
			"id": "out-fix", "name": "Fix", "kind": "shell", "onlyWhenSent": true,
			"command": "touch " + flagFile + " && echo fixed",
			"answers": map[string]any{"passed": map[string]any{"go": "back", "to": "out-test", "times": 2, "then": "end"}},
		},
		map[string]any{
			"id": "out-end", "name": "End", "kind": "shell", "onlyWhenSent": true, "command": "echo ok",
		},
	}
	if _, err := st.Create(t.Context(), "pipeline", "rel", map[string]any{"title": "Rel", "cwd": dir, "steps": steps}); err != nil {
		t.Fatal(err)
	}

	eng := NewEngine(st, nil, nil)
	run, err := eng.Start(t.Context(), RunRequest{PipelineID: "rel"})
	if err != nil {
		t.Fatal(err)
	}
	if run.StringProp("status") != "passed" {
		t.Fatalf("run status = %q, summary = %q", run.StringProp("status"), run.StringProp("summary"))
	}

	logs := ParseStepLogs(run)
	if len(logs) < 1 {
		t.Fatalf("expected step logs, got %+v", logs)
	}
	testStep := logs[0]
	if testStep.Attempts != 2 {
		t.Fatalf("out-test attempts = %d, want 2", testStep.Attempts)
	}
	for _, line := range testStep.AttemptLog {
		if line == "attempt 1: passed" {
			t.Fatalf("attempt 1 was misreported as passed: %v", testStep.AttemptLog)
		}
	}
	if len(testStep.AttemptLog) < 2 || !strings.Contains(testStep.AttemptLog[0], "attempt 1: failed") || testStep.AttemptLog[1] != "attempt 2: passed" {
		t.Fatalf("unexpected AttemptLog: %v", testStep.AttemptLog)
	}
	if len(testStep.History) != 2 {
		t.Fatalf("expected 2 history entries, got %+v", testStep.History)
	}
	first, second := testStep.History[0], testStep.History[1]
	if first.Attempt != 1 || first.Status != "failed" || first.StartedAt.IsZero() || first.EndedAt.IsZero() || first.Error == "" {
		t.Fatalf("attempt 1 history wrong: %+v", first)
	}
	if second.Attempt != 2 || second.Status != "passed" || second.StartedAt.IsZero() || second.EndedAt.IsZero() {
		t.Fatalf("attempt 2 history wrong: %+v", second)
	}
	if second.WaitMs != 2000 || second.WorkMs != 5000 {
		t.Fatalf("parsed heavy timing = wait:%d work:%d, want 2000/5000", second.WaitMs, second.WorkMs)
	}
	if second.StartedAt.Before(first.EndedAt) {
		t.Fatalf("attempt 2 started (%v) before attempt 1 ended (%v)", second.StartedAt, first.EndedAt)
	}
	if _, err := os.Stat(flagFile); err != nil {
		t.Fatalf("fix step did not run: %v", err)
	}
}

func TestStepTimingParsingAndHeavyWait(t *testing.T) {
	if w, r := parseStepTiming("2026-12-29 10:00:00  waited    12s  ran    45s  exit   0", 57*time.Second, 0); w != 12000 || r != 45000 {
		t.Errorf("heavy log format: got %d/%d", w, r)
	}
	if w, r := parseStepTiming("waitMs=3500 workMs=1500", 5*time.Second, 0); w != 3500 || r != 1500 {
		t.Errorf("waitMs/workMs markers: got %d/%d", w, r)
	}
	if w, r := parseStepTiming("plain output", 10*time.Second, 3*time.Second); w != 3000 || r != 7000 {
		t.Errorf("observed wait fallback: got %d/%d", w, r)
	}

	out := newLiveOutput(nil)
	_, _ = out.Write([]byte("waiting for the heavy-check lock (held by: other), place 1 in the queue\n"))
	time.Sleep(25 * time.Millisecond)
	_, _ = out.Write([]byte("fmt []\n"))
	_ = out.finish()
	if waited := out.waited(); waited < 15*time.Millisecond {
		t.Errorf("expected heavy lock wait >= 15ms, got %v", waited)
	}
}

func TestStepResultBackwardCompatibility(t *testing.T) {
	legacyJSON := `[{"id":"s1","name":"Build","kind":"shell","status":"passed","durationMs":1500,"attempts":1,"attemptLog":["attempt 1: passed"]}]`
	var raw []any
	if err := json.Unmarshal([]byte(legacyJSON), &raw); err != nil {
		t.Fatal(err)
	}
	rec := domain.Record{Kind: "run", ID: "r-old", Props: map[string]any{"stepLogs": raw}}
	logs := ParseStepLogs(rec)
	if len(logs) != 1 || logs[0].DurationMs != 1500 || len(logs[0].History) != 0 {
		t.Fatalf("legacy parse failed: %+v", logs)
	}
	if got := logs[0].TotalTook(time.Now()); got != 1500*time.Millisecond {
		t.Fatalf("legacy TotalTook = %v, want 1.5s", got)
	}
	_ = context.Background()
}
