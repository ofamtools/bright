package app

import (
	"iter"
	"slices"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

type badgeSnapshot struct {
	page.Snapshot
	runs []domain.Record
}

func (s badgeSnapshot) Records(kind string) iter.Seq[domain.Record] {
	if kind != "run" {
		panic(kind)
	}
	return slices.Values(s.runs)
}
func (badgeSnapshot) Run(domain.Record) page.RunInfo { return page.RunInfo{} }
func (badgeSnapshot) Flag(string, bool) bool         { return false }
func (badgeSnapshot) Now() time.Time                 { return time.Unix(1, 0) }

func TestRunsBadgeCoalescesWhileShowingLastCount(t *testing.T) {
	h := &runsHost{}
	var jobs []func(page.Snapshot)
	start := func(read func(page.Snapshot)) bool { jobs = append(jobs, read); return true }
	count := func(version int64) int { return h.badge(runCountKey{records: version}, nil, start) }
	if count(1) != 0 || count(2) != 0 || len(jobs) != 1 {
		t.Fatal("expected one pending count")
	}
	jobs[0](badgeSnapshot{runs: []domain.Record{{Kind: "run", ID: "failed", Props: map[string]any{"pipelineId": "pipe", "status": "failed"}}}})
	if count(3) != 1 || count(3) != 1 || len(jobs) != 2 {
		t.Fatal("expected last count and one refresh")
	}
	jobs[1](badgeSnapshot{})
	if count(3) != 0 || len(jobs) != 2 {
		t.Fatal("unchanged snapshot was scanned again")
	}
}
