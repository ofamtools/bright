package entrydiag

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

func TestPrioritizeBatchRun(t *testing.T) {
	ready := domain.Record{ID: "e1", Props: map[string]any{
		"state": domain.EntryWaitsForYou, "readyAt": "2026-12-28T10:00:00Z", "readyRunId": "prep-1", "runId": "batch-1",
	}}
	if !PrioritizeBatchRun(ready) || RunProps(ready)[0] != "runId" {
		t.Fatalf("expected batch run first for stranded ready entry: %v", RunProps(ready))
	}
	prep := domain.Record{ID: "e2", Props: map[string]any{
		"state": domain.EntryGettingReady, "readyRunId": "prep-1", "runId": "batch-old",
	}}
	if PrioritizeBatchRun(prep) || RunProps(prep)[0] != "readyRunId" {
		t.Fatalf("expected prep run first while getting ready: %v", RunProps(prep))
	}
}

func TestWaitHowStaleAndFailClass(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	plain := domain.Record{ID: "e1", Props: map[string]any{"state": domain.EntryWaitsForYou, "reason": "is it blue?"}}
	how, ink := WaitHow(plain, "is it blue?", now.Add(-2*time.Hour), now)
	if how != "is it blue?" || ink != "orange" {
		t.Fatalf("plain question = (%q, %q)", how, ink)
	}

	staleDisk := domain.Record{ID: "e2", Props: map[string]any{
		"state": domain.EntryWaitsForYou, "failClass": "disk", "reason": "no space left on device",
	}}
	how, ink = WaitHow(staleDisk, "no space left on device", now.Add(-72*time.Hour), now)
	if !strings.HasPrefix(how, "[disk] ") || !strings.HasSuffix(how, " · stale") || ink != "amber" {
		t.Fatalf("stale disk = (%q, %q)", how, ink)
	}
	note := WaitNote([]domain.Record{plain, staleDisk}, func(r domain.Record) time.Time {
		if r.ID == "e2" {
			return now.Add(-72 * time.Hour)
		}
		return now.Add(-time.Hour)
	}, now)
	if !strings.Contains(note, "1 fresh, 1 stale (>2d)") {
		t.Fatalf("WaitNote = %q", note)
	}
}
