package pipelines

import (
	"iter"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// Only the snapshot passed to the held callback may read the source lists.
type heldProjection struct {
	world
	version int64
	jobs    []func(page.Snapshot)
}

func (h *heldProjection) BackgroundEnabled() bool     { return true }
func (h *heldProjection) ProjectionRevision() string  { return "" }
func (h *heldProjection) NounVersion(...string) int64 { return h.version }
func (h *heldProjection) BackgroundProjection(read func(page.Snapshot)) bool {
	h.jobs = append(h.jobs, read)
	return true
}
func (h *heldProjection) Records(kind string) iter.Seq[domain.Record] {
	panic("window scanned " + kind)
}

func TestProjectionKeepsPaintedRunsUntilSettle(t *testing.T) {
	s := &heldProjection{}
	p := Spec().New()
	settle := page.Settle{W: 120, H: 32}
	p.Do(settle, s)
	p.Do(page.Reveal{Record: records("run", 2)[1]}, s)
	s.version++
	p.Do(settle, s)
	if len(s.jobs) != 1 {
		t.Fatalf("started %d jobs for an occupied worker", len(s.jobs))
	}
	s.jobs[0](world{runs: 2})
	if f := p.Facts(s); f.HasFocused {
		t.Fatal("facts picked up unpublished rows")
	}
	p.Do(settle, s)
	if f := p.Facts(s); f.Extra["run"] != "run-01" || len(s.jobs) != 2 {
		t.Fatalf("lost reveal or missed update: %+v, jobs=%d", f, len(s.jobs))
	}
	s.jobs[1](world{runs: 3})
	p.Do(settle, s)
	p.Do(settle, s)
	if f := p.Facts(s); f.Cursor.Size != 3 || len(s.jobs) != 2 {
		t.Fatalf("wrong rows or duplicate read: %+v, jobs=%d", f, len(s.jobs))
	}
}
