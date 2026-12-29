package diag

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/pipeline"
)

func TestClashPatchDoesNotChargeTimesAgain(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	if !IsBatchClash("Left out: feat/a clashes with feat/b in go.mod") {
		t.Fatal("expected clash reason to be recognized")
	}
	if IsBatchClash("The branch has a newer commit") {
		t.Fatal("newer commit must not be treated as a batch clash")
	}
	e := domain.Record{ID: "e1", Kind: "queue_entry", Props: map[string]any{"timesAgain": 2, "clashTries": 3}}
	p := ClashPatch(e, "abc123", "feat/a clashes with feat/b", now)
	if p["state"] != domain.EntryGettingReady {
		t.Fatalf("state = %v, want getting_ready", p["state"])
	}
	if _, touched := p["timesAgain"]; touched {
		t.Fatalf("clash patch must not modify timesAgain: %v", p)
	}
	if p["clashTries"] != 4 || p["failClass"] != ClassClash {
		t.Fatalf("clashTries=%v failClass=%v", p["clashTries"], p["failClass"])
	}

	e.Props["clashTries"] = ClashLimit
	p = ClashPatch(e, "abc123", "feat/a clashes with feat/b", now)
	if p["state"] != domain.EntryWaitsForYou {
		t.Fatalf("state above ClashLimit = %v, want waits_for_you", p["state"])
	}
}

func TestRetryPatchReadyVsGettingReady(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	e := domain.Record{
		ID: "e1", Kind: "queue_entry",
		Props: map[string]any{
			"state": domain.EntryWaitsForYou, "branch": "feat/x",
			"readyAt": "2026-12-28T10:00:00Z", "readyCommit": "c1", "readyRunId": "rr1",
			"runId": "r-bad", "timesAgain": 4, "clashTries": 5, "failClass": ClassDisk, "reason": "disk full",
		},
	}
	same := RetryPatch(e, "c1", now)
	if same["state"] != domain.EntryReady || same["timesAgain"] != nil || same["clashTries"] != nil || same["runId"] != nil || same["reason"] != nil {
		t.Fatalf("same commit retry patch = %v", same)
	}
	moved := RetryPatch(e, "c2", now)
	if moved["state"] != domain.EntryGettingReady || moved["commit"] != "c2" || moved["readyCommit"] != nil {
		t.Fatalf("moved commit retry patch = %v", moved)
	}
}

func TestTroubleAndFailedOnReadFullStepArtifact(t *testing.T) {
	dir := t.TempDir()
	padding := strings.Repeat("x", StoredOutputCap+200)
	fullOut := `{"output":"` + padding + `\nwrite /tmp/x: no space left on device","failsOn":{"name":"origin/main","commit":"deadbeef"}}`
	if got := pipeline.WriteStepOutput(dir, 0, "check", "Check", fullOut); got == "" {
		t.Fatal("WriteStepOutput failed")
	}
	run := domain.Record{
		ID: "run-1", Kind: "run",
		Props: map[string]any{
			"title":        "Batch",
			"status":       "failed",
			"summary":      "Check failed",
			"artifactsDir": dir,
			"stepLogs": []any{map[string]any{
				"id": "check", "name": "Check", "status": "failed", "output": fullOut[:StoredOutputCap],
			}},
		},
	}
	name, commit := FailedOn(run)
	if name != "origin/main" || commit != "deadbeef" {
		t.Fatalf("FailedOn = (%q, %q), want (origin/main, deadbeef)", name, commit)
	}
	why, class := Trouble(run, false)
	if class != ClassDisk || !IsInfra(class) {
		t.Fatalf("class = %q, want %q", class, ClassDisk)
	}
	if !strings.Contains(why, "Infra failure (disk)") || !strings.Contains(why, "no space left on device") {
		t.Fatalf("why missing infra details: %q", why)
	}
}
